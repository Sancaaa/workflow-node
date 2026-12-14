package openbao

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidateAddressAndPaths(t *testing.T) {
	t.Parallel()
	for _, good := range []string{"https://bao.internal:8200", "http://127.0.0.1:8200", "http://localhost:8200"} {
		if err := ValidateAddress(good); err != nil {
			t.Errorf("ValidateAddress(%q) = %v, want nil", good, err)
		}
	}
	for _, bad := range []string{"", "http://bao.example.com:8200", "ftp://bao.internal", "https://user:pass@bao.internal", "https://bao.internal?x=1"} {
		if err := ValidateAddress(bad); err == nil {
			t.Errorf("ValidateAddress(%q) = nil, want error", bad)
		}
	}
	if !ValidMountOrPath("apps/api/prod") || ValidMountOrPath("../etc/passwd") || ValidMountOrPath("apps?x=1") {
		t.Fatal("ValidMountOrPath validation mismatch")
	}
}

func TestOpenBaoAppRoleReadMetadataAndSecretKey(t *testing.T) {
	t.Parallel()
	const (
		secretID    = "approle-secret-id-canary"
		leasedToken = "hvs.approle.leased.canary"
		secretVal   = "super-secret-db-password-canary"
	)

	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/auth/approle/login":
			logins.Add(1)
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["role_id"] != "role-1" || req["secret_id"] != secretID {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"auth": map[string]any{
					"client_token":   leasedToken,
					"lease_duration": 3600,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/auth/token/lookup-self":
			if r.Header.Get("X-Vault-Token") != leasedToken || r.Header.Get("X-Vault-Namespace") != "ops" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "ok"}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/secret/metadata/apps/api":
			if r.Header.Get("X-Vault-Token") != leasedToken {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"current_version": 5},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/secret/data/apps/api":
			if r.Header.Get("X-Vault-Token") != leasedToken {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"data":     map[string]any{"DB_PASS": secretVal},
					"metadata": map[string]any{"version": 5},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	c := NewClient(dir)
	now := time.Unix(1700000000, 0)
	c.Now = func() time.Time { return now }
	c.LookupConfig = func() (Config, error) {
		return Config{
			Address:      srv.URL,
			AuthMode:     "approle",
			RoleID:       "role-1",
			AppRoleMount: "approle",
			Namespace:    "ops",
		}, nil
	}

	if err := c.SaveAppRoleSecret(secretID); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, secretIDFileName))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("openbao.secret mode mismatch: err=%v info=%v", err, info)
		}
	}

	if err := c.Health(); err != nil {
		t.Fatalf("Health failed: %v", err)
	}
	ver, _, err := c.ReadMetadata("secret", "apps/api")
	if err != nil || ver != 5 {
		t.Fatalf("ReadMetadata = (%d, %v), want 5", ver, err)
	}
	val, sver, err := c.ReadSecretKey("secret", "apps/api", "DB_PASS")
	if err != nil || sver != 5 || string(val) != secretVal {
		t.Fatalf("ReadSecretKey = (%q, %d, %v)", string(val), sver, err)
	}
	clear(val)
	if strings.Contains(string(val), "canary") {
		t.Fatal("clear(val) did not zero byte slice")
	}

	if logins.Load() != 1 {
		t.Errorf("AppRole logins = %d, want 1 (token cached)", logins.Load())
	}

	// Missing key returns user-safe error without leaking anything.
	if _, _, err := c.ReadSecretKey("secret", "apps/api", "NO_SUCH_KEY"); err == nil {
		t.Fatal("expected error for missing key")
	}
}
