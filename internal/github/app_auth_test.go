package github

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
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

func generateTestRSAPEM(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs1 := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	der8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8 := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: der8,
	})
	return key, string(pkcs1), string(pkcs8)
}

func TestParseAppPrivateKeyAndSavePermissions(t *testing.T) {
	t.Parallel()
	_, pkcs1, pkcs8 := generateTestRSAPEM(t)
	if _, err := ParseAppPrivateKey([]byte(pkcs1)); err != nil {
		t.Fatalf("PKCS#1 key rejected: %v", err)
	}
	if _, err := ParseAppPrivateKey([]byte(pkcs8)); err != nil {
		t.Fatalf("PKCS#8 key rejected: %v", err)
	}
	if _, err := ParseAppPrivateKey([]byte("not a key")); err == nil {
		t.Fatal("garbage text was accepted as an RSA private key")
	}

	dir := t.TempDir()
	c := NewClient(dir)
	if err := c.SaveAppKey("Sancaaa", pkcs1); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveWebhookSecret("Sancaaa", "whsec-canary-secret-12345"); err != nil {
		t.Fatal(err)
	}

	gotSecret, err := c.LoadWebhookSecret("sancaaa")
	if err != nil || gotSecret != "whsec-canary-secret-12345" {
		t.Fatalf("LoadWebhookSecret = (%q, %v)", gotSecret, err)
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{"github-app-sancaaa.pem", "github-webhook-sancaaa.secret"} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("%s mode = %04o, want 0600", name, info.Mode().Perm())
			}
		}
	}
}

func TestAppJWTVerifiableWithPublicKey(t *testing.T) {
	t.Parallel()
	key, _, _ := generateTestRSAPEM(t)
	now := time.Unix(1700000000, 0)
	tok, err := AppJWT(98765, key, now)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts, want 3", len(parts))
	}
	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims struct {
		IAT int64  `json:"iat"`
		EXP int64  `json:"exp"`
		ISS string `json:"iss"`
	}
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.ISS != "98765" || claims.IAT != now.Add(-60*time.Second).Unix() || claims.EXP != now.Add(9*time.Minute).Unix() {
		t.Fatalf("unexpected JWT claims: %+v", claims)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("RS256 signature verification failed: %v", err)
	}
}

func TestClientGitHubAppTokenExchangeCachingAndPATFallback(t *testing.T) {
	t.Parallel()
	pubKey, pkcs1, _ := generateTestRSAPEM(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	var exchanges atomic.Int32
	var apiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/444/access_tokens":
			auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			parts := strings.Split(auth, ".")
			if len(parts) != 3 {
				t.Errorf("expected JWT on exchange, got %q", auth)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
			digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			if err := rsa.VerifyPKCS1v15(&pubKey.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
				t.Errorf("invalid App JWT signature: %v", err)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			n := exchanges.Add(1)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"token":      "ghs_install_token_" + string(rune('0'+n)),
				"expires_at": now.Add(time.Hour).Format(time.RFC3339),
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/sancaaa/api":
			apiCalls.Add(1)
			got := r.Header.Get("Authorization")
			if !strings.HasPrefix(got, "Bearer ghs_install_token_") {
				t.Errorf("expected installation bearer token, got %q", got)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/legacy/app":
			if got := r.Header.Get("Authorization"); got != "Bearer ghp_legacy_pat_token" {
				t.Errorf("expected PAT bearer token, got %q", got)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(t.TempDir())
	c.BaseURL = srv.URL
	c.Now = func() time.Time { return now }
	c.LookupApp = func(account string) (AppConfig, bool) {
		if strings.EqualFold(account, "sancaaa") {
			return AppConfig{AppID: 111, InstallationID: 444}, true
		}
		return AppConfig{}, false
	}

	if err := c.SaveAppKey("sancaaa", pkcs1); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveToken("legacy", "ghp_legacy_pat_token"); err != nil {
		t.Fatal(err)
	}

	// App account exchanges JWT for installation token once across cached calls.
	if _, err := c.Get("sancaaa", "/repos/sancaaa/api"); err != nil {
		t.Fatal(err)
	}
	c.InvalidateRepo("Sancaaa", "api")
	if _, err := c.Get("sancaaa", "/repos/sancaaa/api"); err != nil {
		t.Fatal(err)
	}
	if exchanges.Load() != 1 {
		t.Errorf("exchanges = %d, want 1 (token should be cached)", exchanges.Load())
	}
	if apiCalls.Load() != 2 {
		t.Errorf("apiCalls = %d, want 2 after InvalidateRepo purged cache", apiCalls.Load())
	}

	// Advancing within 5 minutes of expiry triggers automatic refresh.
	now = now.Add(56 * time.Minute)
	c.InvalidateRepo("sancaaa", "api")
	if _, err := c.Get("sancaaa", "/repos/sancaaa/api"); err != nil {
		t.Fatal(err)
	}
	if exchanges.Load() != 2 {
		t.Errorf("exchanges after expiry margin = %d, want 2", exchanges.Load())
	}

	// Legacy PAT account still works without LookupApp match.
	if _, err := c.Get("legacy", "/repos/legacy/app"); err != nil {
		t.Fatal(err)
	}
}
