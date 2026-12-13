package web

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/nacl/box"

	"workflow-node/internal/store"
)

func TestOpenBaoMultiRepoSyncDriftProtectedGuardAndZeroLeakage(t *testing.T) {
	var logBuf bytes.Buffer
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	const (
		baoTokenCanary  = "hvs.CANARY_OPENBAO_TOKEN_888"
		secretValCanary = "CANARY_DB_PASSWORD_NEVER_PERSISTED_999"
	)

	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub[:])

	var mu sync.Mutex
	baoVersion := int64(1)
	ghSecrets := map[string]map[string]string{
		"repo1": {},
		"repo2": {},
		"repo3": {},
	}

	baoMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != baoTokenCanary {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		mu.Lock()
		ver := baoVersion
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/auth/token/lookup-self":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "ok"}})
		case "/v1/secret/metadata/apps/shared":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"current_version": ver}})
		case "/v1/secret/data/apps/shared":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"data":     map[string]any{"DB_PASS": secretValCanary},
					"metadata": map[string]any{"version": ver},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer baoMock.Close()

	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/repos/Sancaaa/"), "/")
		repo := parts[0]
		sub := strings.Join(parts[1:], "/")

		switch {
		case r.Method == http.MethodGet && sub == "actions/secrets/public-key":
			_ = json.NewEncoder(w).Encode(map[string]string{"key_id": "k1", "key": pubB64})
		case r.Method == http.MethodPut && strings.HasPrefix(sub, "actions/secrets/"):
			name := strings.TrimPrefix(sub, "actions/secrets/")
			var body struct {
				EncryptedValue string `json:"encrypted_value"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			cipherBytes, err := base64.StdEncoding.DecodeString(body.EncryptedValue)
			if err != nil {
				t.Fatalf("bad base64 ciphertext: %v", err)
			}
			plain, ok := box.OpenAnonymous(nil, cipherBytes, pub, priv)
			if !ok || string(plain) != secretValCanary {
				t.Fatalf("ciphertext did not decrypt to expected canary on %s: ok=%v", repo, ok)
			}
			ghSecrets[repo][name] = "2026-12-13T10:00:00Z"
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && sub == "actions/secrets":
			var items []map[string]string
			for k, ts := range ghSecrets[repo] {
				items = append(items, map[string]string{"name": k, "updated_at": ts})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": len(items),
				"secrets":     items,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghMock.Close()

	a := newTestApp(t)
	a.s.gh.BaseURL = ghMock.URL
	_, admin := a.user("ada", store.RoleAdmin)
	_, operator := a.user("otto", store.RoleOperator)

	if _, err := store.CreateAccount(a.db, "Sancaaa"); err != nil {
		t.Fatal(err)
	}
	if err := a.s.gh.SaveToken("Sancaaa", "ghp_test_token"); err != nil {
		t.Fatal(err)
	}
	app1, _ := store.CreateApp(a.db, "Repo1", "Sancaaa", "repo1", 1)
	app2, _ := store.CreateApp(a.db, "Repo2", "Sancaaa", "repo2", 2)
	app3, _ := store.CreateApp(a.db, "Repo3", "Sancaaa", "repo3", 3)

	// Operator gets 403 on OpenBao config & mappings.
	want(t, a.do("GET", "/api/openbao/config", operator, nil), http.StatusForbidden)
	want(t, a.do("GET", "/api/openbao/mappings", operator, nil), http.StatusForbidden)

	// Admin saves config: wrong password refused (401); correct password saves cleanly.
	want(t, a.do("POST", "/api/openbao/config", admin, map[string]any{
		"address": baoMock.URL, "auth_mode": "token", "token": baoTokenCanary, "password": "wrong",
	}), http.StatusUnauthorized)
	want(t, a.do("POST", "/api/openbao/config", admin, map[string]any{
		"address": baoMock.URL, "auth_mode": "token", "token": baoTokenCanary, "password": testPassword,
	}), http.StatusOK)
	want(t, a.do("POST", "/api/openbao/test", admin, map[string]any{}), http.StatusOK)

	// Protected name blocked unless vault.allow_protected is enabled.
	want(t, a.do("POST", "/api/openbao/mappings", admin, map[string]any{
		"mount": "secret", "path": "apps/shared", "key": "ANDROID_KEYSTORE_PASS",
		"target_type": "actions", "target_name": "SIGNING_KEYSTORE", "app_ids": []int64{app1.ID},
	}), http.StatusForbidden)

	// Create normal mapping across 3 target repos.
	recMap := a.do("POST", "/api/openbao/mappings", admin, map[string]any{
		"mount": "secret", "path": "apps/shared", "key": "DB_PASS",
		"target_type": "actions", "target_name": "DB_PASS",
		"app_ids": []int64{app1.ID, app2.ID, app3.ID},
	})
	want(t, recMap, http.StatusCreated)
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(recMap.Body.Bytes(), &created)

	// Initially all 3 targets show "missing".
	mRec := a.do("GET", "/api/openbao/mappings", admin, nil)
	want(t, mRec, http.StatusOK)
	if strings.Count(mRec.Body.String(), `"drift":"missing"`) != 3 {
		t.Fatalf("expected 3 missing targets, got %s", mRec.Body.String())
	}

	// Sync requires valid password step-up.
	want(t, a.do("POST", "/api/openbao/mappings/"+strconv.FormatInt(created.ID, 10)+"/sync", admin, map[string]any{
		"password": "wrong password",
	}), http.StatusUnauthorized)

	syncRec := a.do("POST", "/api/openbao/mappings/"+strconv.FormatInt(created.ID, 10)+"/sync", admin, map[string]any{
		"password": testPassword,
	})
	want(t, syncRec, http.StatusOK)
	if strings.Count(syncRec.Body.String(), `"ok":true`) != 3 {
		t.Fatalf("expected 3 successful repo syncs, got %s", syncRec.Body.String())
	}

	// Now all 3 targets show "synced".
	mRec2 := a.do("GET", "/api/openbao/mappings", admin, nil)
	want(t, mRec2, http.StatusOK)
	if strings.Count(mRec2.Body.String(), `"drift":"synced"`) != 3 {
		t.Fatalf("expected 3 synced targets, got %s", mRec2.Body.String())
	}

	// Updating secret in OpenBao (v2) flags "openbao_newer".
	mu.Lock()
	baoVersion = 2
	mu.Unlock()
	mRec3 := a.do("GET", "/api/openbao/mappings", admin, nil)
	if strings.Count(mRec3.Body.String(), `"drift":"openbao_newer"`) != 3 {
		t.Fatalf("expected 3 openbao_newer targets, got %s", mRec3.Body.String())
	}

	// Editing repo2 externally on GitHub flags "changed_on_github".
	mu.Lock()
	ghSecrets["repo2"]["DB_PASS"] = "2026-12-13T11:30:00Z"
	mu.Unlock()
	a.s.gh.InvalidateRepo("Sancaaa", "repo2")
	mRec4 := a.do("GET", "/api/openbao/mappings", admin, nil)
	if !strings.Contains(mRec4.Body.String(), `"drift":"changed_on_github"`) {
		t.Fatalf("expected changed_on_github for repo2, got %s", mRec4.Body.String())
	}

	// Enabling allow_protected with admin password lets protected mapping pass.
	want(t, a.do("POST", "/api/openbao/config", admin, map[string]any{
		"address": baoMock.URL, "auth_mode": "token", "allow_protected": true, "password": testPassword,
	}), http.StatusOK)
	want(t, a.do("POST", "/api/openbao/mappings", admin, map[string]any{
		"mount": "secret", "path": "apps/shared", "key": "ANDROID_KEYSTORE_PASS",
		"target_type": "actions", "target_name": "SIGNING_KEYSTORE", "app_ids": []int64{app1.ID},
	}), http.StatusCreated)

	// Zero secret leakage across DB, History, API responses, and slog logs.
	cfgRec := a.do("GET", "/api/openbao/config", admin, nil)
	histRec := a.do("GET", "/api/history", admin, nil)
	var dbDump string
	rows, _ := a.db.Query(`SELECT key || '=' || value FROM settings`)
	if rows != nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			dbDump += s + "\n"
		}
	}
	for _, surface := range []string{
		cfgRec.Body.String(), mRec4.Body.String(), syncRec.Body.String(), histRec.Body.String(), logBuf.String(), dbDump,
	} {
		for _, canary := range []string{baoTokenCanary, secretValCanary} {
			if strings.Contains(surface, canary) {
				t.Fatalf("OpenBao secret canary %q leaked!", canary)
			}
		}
	}
}
