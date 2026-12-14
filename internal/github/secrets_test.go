package github

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/nacl/box"
)

func TestRepoSecretsReadsNamesAndDatesAndNothingElse(t *testing.T) {
	t.Parallel()
	// A "value" field never comes from GitHub, but if it did, it must not get anywhere.
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"total_count":2,"secrets":[
			{"name":"DEPLOY_KEY","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-06-01T12:30:00Z","value":"TOPSECRET"},
			{"name":"` + strings.Repeat("N", maxShortText+5) + `","updated_at":"2026-12-01T00:00:00+02:00"}
		]}`))
	})
	c, _ := newTestClient(t, f)

	secrets, total, err := c.RepoSecrets("octo", "octo", "shop")
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(secrets) != 2 {
		t.Fatalf("total %d, %d secrets", total, len(secrets))
	}
	if secrets[0].Name != "DEPLOY_KEY" || !secrets[0].UpdatedAt.Equal(time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC)) {
		t.Errorf("first secret: %+v", secrets[0])
	}
	if got := []rune(secrets[1].Name); len(got) != maxShortText+1 || got[len(got)-1] != '…' {
		t.Errorf("a long name was not cut: %d characters", len(got))
	}
	if strings.Contains(strings.Join([]string{secrets[0].Name, secrets[1].Name}, " "), "TOPSECRET") {
		t.Error("a value reached a Secret")
	}

	// Only a GET of the list is ever made.
	for _, r := range f.requests {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/octo/shop/actions/secrets" || r.URL.RawQuery != "per_page=100" {
			t.Errorf("unexpected call: %s %s", r.Method, r.URL)
		}
	}
	if len(f.requests) != 1 {
		t.Errorf("%d requests, want 1", len(f.requests))
	}
}

func TestRepoSecretsPassesTheTotalThroughWhenThereAreMoreThanAreShown(t *testing.T) {
	t.Parallel()
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"total_count":250,"secrets":[{"name":"A","updated_at":"2026-06-01T00:00:00Z"}]}`))
	})
	c, _ := newTestClient(t, f)

	secrets, total, err := c.RepoSecrets("octo", "octo", "shop")
	if err != nil || total != 250 || len(secrets) != 1 {
		t.Fatalf("total %d, %d secrets, %v", total, len(secrets), err)
	}
}

func TestRepoSecretsTurnsA403IntoTheHintAndKeepsOtherFailures(t *testing.T) {
	t.Parallel()
	status := http.StatusForbidden
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"message":"Resource not accessible by personal access token"}`))
	})
	c, _ := newTestClient(t, f)

	_, _, err := c.RepoSecrets("octo", "octo", "shop")
	var ge *Error
	if !errors.As(err, &ge) || ge.Status != http.StatusForbidden ||
		ge.Message != "The token of octo cannot read secret names: add Secrets: read-only to it on GitHub." {
		t.Fatalf("a 403: %v", err)
	}

	// Another failure keeps the general sentence.
	status = http.StatusInternalServerError
	c.ClearAccount("octo")
	_, _, err = c.RepoSecrets("octo", "octo", "shop")
	if !errors.As(err, &ge) || ge.Status != http.StatusInternalServerError || strings.Contains(ge.Message, "Secrets") {
		t.Errorf("a 500: %v", err)
	}
}

func TestRepoSecretsRefusesABadDateWithoutPanicking(t *testing.T) {
	t.Parallel()
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"total_count":1,"secrets":[{"name":"A","updated_at":"yesterday"}]}`))
	})
	c, _ := newTestClient(t, f)

	if _, _, err := c.RepoSecrets("octo", "octo", "shop"); err == nil {
		t.Error("a bad updated_at was accepted")
	}
}

func TestPutSecretsDependabotAndVariablesWithNaClBox(t *testing.T) {
	t.Parallel()
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub[:])

	var mu sync.Mutex
	actionsSecrets := map[string]string{}
	dependabotSecrets := map[string]string{}
	variables := map[string]string{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/repos/o/r/actions/secrets/public-key" || r.URL.Path == "/repos/o/r/dependabot/secrets/public-key"):
			_ = json.NewEncoder(w).Encode(map[string]string{"key_id": "key-42", "key": pubB64})
		case r.Method == http.MethodPut && r.URL.Path == "/repos/o/r/actions/secrets/MY_SECRET":
			var body struct {
				EncryptedValue string `json:"encrypted_value"`
				KeyID          string `json:"key_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.KeyID != "key-42" {
				t.Errorf("wrong key_id %q", body.KeyID)
			}
			actionsSecrets["MY_SECRET"] = body.EncryptedValue
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete && r.URL.Path == "/repos/o/r/actions/secrets/MY_SECRET":
			delete(actionsSecrets, "MY_SECRET")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPut && r.URL.Path == "/repos/o/r/dependabot/secrets/DEP_SECRET":
			var body struct {
				EncryptedValue string `json:"encrypted_value"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			dependabotSecrets["DEP_SECRET"] = body.EncryptedValue
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/o/r/actions/variables/APP_ENV":
			if _, ok := variables["APP_ENV"]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var body struct {
				Value string `json:"value"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			variables["APP_ENV"] = body.Value
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/actions/variables":
			var body struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			variables[body.Name] = body.Value
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/actions/variables":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": 1,
				"variables":   []map[string]string{{"name": "APP_ENV", "updated_at": "2026-12-13T10:00:00Z"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(t.TempDir())
	c.BaseURL = srv.URL
	if err := c.SaveToken("o", "ghp_test_token"); err != nil {
		t.Fatal(err)
	}

	if err := c.PutSecret("o", "o", "r", "MY_SECRET", []byte("secret-value-1")); err != nil {
		t.Fatal(err)
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(actionsSecrets["MY_SECRET"])
	if err != nil {
		t.Fatal(err)
	}
	plain, ok := box.OpenAnonymous(nil, cipherBytes, pub, priv)
	if !ok || string(plain) != "secret-value-1" {
		t.Fatalf("sealed secret decrypt failed: ok=%v plain=%q", ok, string(plain))
	}

	if err := c.DeleteSecret("o", "o", "r", "MY_SECRET"); err != nil {
		t.Fatal(err)
	}
	if _, exists := actionsSecrets["MY_SECRET"]; exists {
		t.Fatal("DeleteSecret did not remove secret")
	}

	if err := c.PutDependabotSecret("o", "o", "r", "DEP_SECRET", []byte("dep-secret")); err != nil {
		t.Fatal(err)
	}
	if dependabotSecrets["DEP_SECRET"] == "" {
		t.Fatal("PutDependabotSecret did not write encrypted secret")
	}

	if err := c.PutVariable("o", "o", "r", "APP_ENV", "staging"); err != nil {
		t.Fatal(err)
	}
	if err := c.PutVariable("o", "o", "r", "APP_ENV", "production"); err != nil {
		t.Fatal(err)
	}
	vars, total, err := c.RepoVariables("o", "o", "r")
	if err != nil || total != 1 || len(vars) != 1 || vars[0].Name != "APP_ENV" {
		t.Fatalf("RepoVariables = (%+v, %d, %v)", vars, total, err)
	}
	if variables["APP_ENV"] != "production" {
		t.Errorf("variable = %q, want production", variables["APP_ENV"])
	}
}
