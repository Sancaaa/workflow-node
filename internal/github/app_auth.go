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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// GitHub App authentication & webhook secrets (FN10, OD-56).
//
// Private keys live at <data>/secrets/github-app-<login>.pem (mode 0600), and
// webhook secrets live at <data>/secrets/github-webhook-<login>.secret (mode
// 0600). Neither is ever stored in SQLite, logged, or returned over HTTP.

const (
	maxPEMSize         = 64 << 10
	minRSAKeyBits      = 2048
	appJWTLifetime     = 9 * time.Minute
	appJWTClockSkew    = 60 * time.Second
	tokenRefreshMargin = 5 * time.Minute
)

var (
	ErrNoAppKey             = errors.New("No GitHub App private key is set for that account.")
	ErrInvalidAppKey        = errors.New("That does not look like an RSA private key in PEM format.")
	ErrInvalidWebhookSecret = errors.New("That webhook secret must be 8 to 500 characters with no control characters.")
)

// AppConfig holds the non-secret GitHub App identifiers for one account.
type AppConfig struct {
	AppID          int64
	InstallationID int64
}

type cachedAppToken struct {
	token          string
	appID          int64
	installationID int64
	expiresAt      time.Time
}

func (c *Client) appKeyPath(account string) (string, error) {
	return c.secretFilePath("github-app-", account, ".pem")
}

func (c *Client) webhookSecretPath(account string) (string, error) {
	return c.secretFilePath("github-webhook-", account, ".secret")
}

// ParseAppPrivateKey validates a PKCS#1 or PKCS#8 RSA private key in PEM form.
func ParseAppPrivateKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	trimmed := strings.TrimSpace(string(pemBytes))
	if trimmed == "" || len(trimmed) > maxPEMSize {
		return nil, ErrInvalidAppKey
	}
	block, _ := pem.Decode([]byte(trimmed))
	if block == nil {
		return nil, ErrInvalidAppKey
	}

	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, ErrInvalidAppKey
		}
		key = k
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, ErrInvalidAppKey
		}
		rk, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, ErrInvalidAppKey
		}
		key = rk
	default:
		return nil, ErrInvalidAppKey
	}
	if key.N.BitLen() < minRSAKeyBits {
		return nil, ErrInvalidAppKey
	}
	return key, nil
}

// CheckWebhookSecret performs sanity validation before storing a webhook secret.
func CheckWebhookSecret(secret string) error {
	if len(secret) < 8 || len(secret) > 500 {
		return ErrInvalidWebhookSecret
	}
	for _, b := range []byte(secret) {
		if b < 0x20 || b == 0x7f {
			return ErrInvalidWebhookSecret
		}
	}
	return nil
}

// SaveAppKey validates and writes the GitHub App RSA private key (0600) and
// clears any cached responses or installation token for the account.
func (c *Client) SaveAppKey(account, pemText string) error {
	if _, err := ParseAppPrivateKey([]byte(pemText)); err != nil {
		return err
	}
	path, err := c.appKeyPath(account)
	if err != nil {
		return err
	}
	clean := strings.TrimSpace(pemText) + "\n"
	return c.writeSecretFile(path, ".appkey-*", []byte(clean), account, true)
}

// RemoveAppKey deletes any stored GitHub App private key file.
func (c *Client) RemoveAppKey(account string) error {
	path, err := c.appKeyPath(account)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the app key file: %w", err)
	}
	c.ClearAccount(account)
	return nil
}

// SaveWebhookSecret stores an account's HMAC webhook secret in <data>/secrets/.
func (c *Client) SaveWebhookSecret(account, secret string) error {
	secret = strings.TrimSpace(secret)
	if err := CheckWebhookSecret(secret); err != nil {
		return err
	}
	path, err := c.webhookSecretPath(account)
	if err != nil {
		return err
	}
	return c.writeSecretFile(path, ".whsecret-*", []byte(secret+"\n"), account, false)
}

// LoadWebhookSecret returns the stored webhook secret for account, or "" if none.
func (c *Client) LoadWebhookSecret(account string) (string, error) {
	path, err := c.webhookSecretPath(account)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path built from SecretsDir and validated login
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read webhook secret: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// RemoveWebhookSecret removes the webhook secret file for account, if present.
func (c *Client) RemoveWebhookSecret(account string) error {
	path, err := c.webhookSecretPath(account)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the webhook secret file: %w", err)
	}
	return nil
}

func (c *Client) loadAppKey(account string) (*rsa.PrivateKey, error) {
	path, err := c.appKeyPath(account)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path built from SecretsDir and validated login
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &Error{Message: ErrNoAppKey.Error()}
	}
	if err != nil {
		return nil, fmt.Errorf("read the app key file: %w", err)
	}
	key, err := ParseAppPrivateKey(data)
	if err != nil {
		return nil, &Error{Message: err.Error()}
	}
	return key, nil
}

// AppJWT signs a short-lived RS256 JSON Web Token for a GitHub App using the
// Go standard library only.
func AppJWT(appID int64, key *rsa.PrivateKey, now time.Time) (string, error) {
	if appID <= 0 || key == nil {
		return "", ErrInvalidAppKey
	}
	header, err := json.Marshal(struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}{
		Alg: "RS256",
		Typ: "JWT",
	})
	if err != nil {
		return "", fmt.Errorf("encode jwt header: %w", err)
	}
	claims, err := json.Marshal(struct {
		IAT int64  `json:"iat"`
		EXP int64  `json:"exp"`
		ISS string `json:"iss"`
	}{
		IAT: now.Add(-appJWTClockSkew).Unix(),
		EXP: now.Add(appJWTLifetime).Unix(),
		ISS: strconv.FormatInt(appID, 10),
	})
	if err != nil {
		return "", fmt.Errorf("encode jwt claims: %w", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." +
		base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign app jwt: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// bearerToken returns a Bearer credential for account: a cached/fresh GitHub App
// installation token when LookupApp marks the account as github_app, or the
// stored PAT otherwise.
func (c *Client) bearerToken(account string) (string, error) {
	if c.LookupApp != nil {
		if cfg, ok := c.LookupApp(account); ok {
			return c.installationToken(account, cfg)
		}
	}
	return c.loadToken(account)
}

func (c *Client) invalidateAppToken(account string) {
	account = strings.ToLower(account)
	c.mu.Lock()
	delete(c.appTokens, account)
	c.mu.Unlock()
}

func (c *Client) installationToken(account string, cfg AppConfig) (string, error) {
	account = strings.ToLower(account)
	if cfg.AppID <= 0 || cfg.InstallationID <= 0 {
		return "", &Error{Message: "The GitHub App ID and installation ID must both be positive numbers."}
	}

	now := c.now()
	c.mu.Lock()
	cached := c.appTokens[account]
	if cached != nil &&
		cached.appID == cfg.AppID &&
		cached.installationID == cfg.InstallationID &&
		cached.expiresAt.Sub(now) > tokenRefreshMargin {
		tok := cached.token
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	key, err := c.loadAppKey(account)
	if err != nil {
		return "", err
	}
	jwtToken, err := AppJWT(cfg.AppID, key, now)
	if err != nil {
		return "", &Error{Message: "Could not sign the GitHub App JWT."}
	}

	endpoint := fmt.Sprintf("%s/app/installations/%d/access_tokens", c.BaseURL, cfg.InstallationID)
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader("{}"))
	if err != nil {
		return "", fmt.Errorf("build installation token request: %w", err)
	}
	setHeaders(req, jwtToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", &Error{Message: "GitHub could not be reached while exchanging the App installation token."}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized {
			return "", &Error{Status: resp.StatusCode, Message: "GitHub rejected the GitHub App key or App ID (HTTP 401)."}
		}
		if resp.StatusCode == http.StatusNotFound {
			return "", &Error{Status: resp.StatusCode, Message: "GitHub App installation not found (HTTP 404). Check the installation ID."}
		}
		return "", &Error{Status: resp.StatusCode, Message: fmt.Sprintf("GitHub rejected the App token exchange (HTTP %d).", resp.StatusCode)}
	}

	limit := c.MaxBody
	if limit <= 0 {
		limit = DefaultMaxBody
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", &Error{Message: "GitHub's App token answer was cut off."}
	}
	if int64(len(body)) > limit {
		return "", &Error{Status: resp.StatusCode, Message: "GitHub's App token answer is too large."}
	}

	var parsed struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || strings.TrimSpace(parsed.Token) == "" {
		return "", &Error{Status: resp.StatusCode, Message: "GitHub returned an unreadable installation token answer."}
	}

	expiresAt := now.Add(time.Hour)
	if parsed.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, parsed.ExpiresAt); err == nil {
			expiresAt = t
		}
	}

	c.mu.Lock()
	if c.appTokens == nil {
		c.appTokens = map[string]*cachedAppToken{}
	}
	c.appTokens[account] = &cachedAppToken{
		token:          parsed.Token,
		appID:          cfg.AppID,
		installationID: cfg.InstallationID,
		expiresAt:      expiresAt,
	}
	c.mu.Unlock()
	return parsed.Token, nil
}
