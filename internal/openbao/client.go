// Package openbao provides a thin net/http client for OpenBao KV v2 secrets
// and metadata (FN12, OD-58). Secret values are read strictly on demand into
// caller-zeroed byte slices and are never written to disk, SQLite, or logs.
package openbao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultMaxBody      = 1 << 20
	tokenFileName       = "openbao.token"
	secretIDFileName    = "openbao.secret"
	appRoleExpiryMargin = 30 * time.Second
)

var (
	ErrNotConfigured      = errors.New("OpenBao address or credentials are not configured.")
	ErrInvalidAddress     = errors.New("OpenBao address must use https:// (or http:// on loopback only) with no path query or credentials.")
	ErrInvalidCred        = errors.New("OpenBao credential cannot be empty, longer than 1000 chars, or contain control characters.")
	ErrInvalidPath        = errors.New("OpenBao mount and path must be non-empty relative segments without '..'.")
	ErrSecretKeyMissing   = errors.New("That key was not found in the OpenBao secret.")
)

type Config struct {
	Address      string
	AuthMode     string // "token" or "approle"
	RoleID       string
	AppRoleMount string
	Namespace    string
}

// Error is a user-safe OpenBao failure (never contains tokens or secret data).
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

type cachedToken struct {
	token     string
	roleID    string
	mount     string
	expiresAt time.Time
}

type Client struct {
	HTTP       *http.Client
	SecretsDir string
	MaxBody    int64
	Now        func() time.Time
	// LookupConfig supplies current non-secret connection settings.
	LookupConfig func() (Config, error)

	mu     sync.Mutex
	cached *cachedToken
}

func NewClient(secretsDir string) *Client {
	return &Client{
		HTTP:       &http.Client{Timeout: 10 * time.Second},
		SecretsDir: secretsDir,
		MaxBody:    DefaultMaxBody,
		Now:        time.Now,
	}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// ValidateAddress checks that the OpenBao URL uses https (or loopback http).
func ValidateAddress(raw string) error {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ErrInvalidAddress
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return ErrInvalidAddress
	default:
		return ErrInvalidAddress
	}
}

// ValidMountOrPath prevents traversal or query injection in mount/path segments.
func ValidMountOrPath(s string) bool {
	s = strings.Trim(strings.TrimSpace(s), "/")
	if s == "" || len(s) > 300 || strings.ContainsAny(s, "?#\\ \t\r\n") {
		return false
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func CheckCredential(v string) error {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 1000 {
		return ErrInvalidCred
	}
	for _, b := range []byte(v) {
		if b < 0x20 || b == 0x7f {
			return ErrInvalidCred
		}
	}
	return nil
}

func (c *Client) writeSecret(name, value string) error {
	value = strings.TrimSpace(value)
	if err := CheckCredential(value); err != nil {
		return err
	}
	if err := os.MkdirAll(c.SecretsDir, 0o700); err != nil {
		return fmt.Errorf("create secrets folder: %w", err)
	}
	tmp, err := os.CreateTemp(c.SecretsDir, ".openbao-*")
	if err != nil {
		return fmt.Errorf("create secret file: %w", err)
	}
	tmpName := tmp.Name()
	_, werr := tmp.WriteString(value + "\n")
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write secret file: %w", errors.Join(werr, cerr))
	}
	if err := os.Rename(tmpName, filepath.Join(c.SecretsDir, name)); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("place secret file: %w", err)
	}
	c.ClearCachedToken()
	return nil
}

func (c *Client) SaveTokenCredential(token string) error {
	return c.writeSecret(tokenFileName, token)
}

func (c *Client) SaveAppRoleSecret(secretID string) error {
	return c.writeSecret(secretIDFileName, secretID)
}

func (c *Client) RemoveCredentials() error {
	c.ClearCachedToken()
	var errs []error
	for _, name := range []string{tokenFileName, secretIDFileName} {
		if err := os.Remove(filepath.Join(c.SecretsDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (c *Client) HasCredential(authMode string) bool {
	name := tokenFileName
	if authMode == "approle" {
		name = secretIDFileName
	}
	data, err := os.ReadFile(filepath.Join(c.SecretsDir, name))
	return err == nil && strings.TrimSpace(string(data)) != ""
}

func (c *Client) ClearCachedToken() {
	c.mu.Lock()
	c.cached = nil
	c.mu.Unlock()
}

func (c *Client) loadFileCred(name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(c.SecretsDir, name)) // #nosec G304 -- name is a fixed internal constant filename
	if errors.Is(err, fs.ErrNotExist) {
		return "", &Error{Message: ErrNotConfigured.Error()}
	}
	if err != nil {
		return "", fmt.Errorf("read OpenBao credential: %w", err)
	}
	val := strings.TrimSpace(string(data))
	if val == "" {
		return "", &Error{Message: ErrNotConfigured.Error()}
	}
	return val, nil
}

func (c *Client) config() (Config, error) {
	if c.LookupConfig == nil {
		return Config{}, &Error{Message: ErrNotConfigured.Error()}
	}
	cfg, err := c.LookupConfig()
	if err != nil {
		return Config{}, err
	}
	cfg.Address = strings.TrimRight(strings.TrimSpace(cfg.Address), "/")
	if cfg.Address == "" {
		return Config{}, &Error{Message: ErrNotConfigured.Error()}
	}
	if err := ValidateAddress(cfg.Address); err != nil {
		return Config{}, &Error{Message: err.Error()}
	}
	if cfg.AppRoleMount == "" {
		cfg.AppRoleMount = "approle"
	}
	return cfg, nil
}

func (c *Client) bearerToken(cfg Config) (string, bool, error) {
	if cfg.AuthMode != "approle" {
		tok, err := c.loadFileCred(tokenFileName)
		return tok, false, err
	}
	if strings.TrimSpace(cfg.RoleID) == "" {
		return "", false, &Error{Message: "OpenBao AppRole role_id is not set."}
	}

	now := c.now()
	c.mu.Lock()
	if c.cached != nil &&
		c.cached.roleID == cfg.RoleID &&
		c.cached.mount == cfg.AppRoleMount &&
		c.cached.expiresAt.Sub(now) > appRoleExpiryMargin {
		tok := c.cached.token
		c.mu.Unlock()
		return tok, true, nil
	}
	c.mu.Unlock()

	secretID, err := c.loadFileCred(secretIDFileName)
	if err != nil {
		return "", false, err
	}
	bodyBytes, err := json.Marshal(map[string]string{
		"role_id":   cfg.RoleID,
		"secret_id": secretID,
	})
	if err != nil {
		return "", false, err
	}

	endpoint := fmt.Sprintf("%s/v1/auth/%s/login", cfg.Address, url.PathEscape(strings.Trim(cfg.AppRoleMount, "/")))
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", cfg.Namespace)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", false, &Error{Message: "OpenBao could not be reached during AppRole login."}
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := c.readBounded(resp.Body)
	defer clear(raw)
	if err != nil {
		return "", false, &Error{Status: resp.StatusCode, Message: "OpenBao AppRole login response could not be read."}
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, &Error{Status: resp.StatusCode, Message: fmt.Sprintf("OpenBao rejected AppRole login (HTTP %d).", resp.StatusCode)}
	}

	var parsed struct {
		Auth struct {
			ClientToken   string `json:"client_token"`
			LeaseDuration int64  `json:"lease_duration"`
		} `json:"auth"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || strings.TrimSpace(parsed.Auth.ClientToken) == "" {
		return "", false, &Error{Status: resp.StatusCode, Message: "OpenBao returned an invalid AppRole login answer."}
	}
	lease := time.Duration(parsed.Auth.LeaseDuration) * time.Second
	if lease <= 0 {
		lease = time.Hour
	}

	c.mu.Lock()
	c.cached = &cachedToken{
		token:     parsed.Auth.ClientToken,
		roleID:    cfg.RoleID,
		mount:     cfg.AppRoleMount,
		expiresAt: now.Add(lease),
	}
	c.mu.Unlock()
	return parsed.Auth.ClientToken, false, nil
}

func (c *Client) readBounded(r io.Reader) ([]byte, error) {
	limit := c.MaxBody
	if limit <= 0 {
		limit = DefaultMaxBody
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		clear(data)
		return nil, &Error{Message: "OpenBao response exceeds size limit."}
	}
	return data, nil
}

func (c *Client) getJSON(apiPath string) ([]byte, error) {
	cfg, err := c.config()
	if err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		tok, fromCache, err := c.bearerToken(cfg)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequest(http.MethodGet, cfg.Address+apiPath, nil)
		if err != nil {
			return nil, fmt.Errorf("build OpenBao request: %w", err)
		}
		req.Header.Set("X-Vault-Token", tok)
		if cfg.Namespace != "" {
			req.Header.Set("X-Vault-Namespace", cfg.Namespace)
		}

		resp, err := c.HTTP.Do(req)
		if err != nil {
			return nil, &Error{Message: "OpenBao could not be reached."}
		}
		raw, rerr := c.readBounded(resp.Body)
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			clear(raw)
			c.ClearCachedToken()
			if fromCache && cfg.AuthMode == "approle" && attempt == 0 {
				continue
			}
			return nil, &Error{Status: resp.StatusCode, Message: fmt.Sprintf("OpenBao denied access (HTTP %d). Check policy or token.", resp.StatusCode)}
		}
		if rerr != nil {
			clear(raw)
			return nil, &Error{Status: resp.StatusCode, Message: "OpenBao response could not be read."}
		}
		if resp.StatusCode == http.StatusNotFound {
			clear(raw)
			return nil, &Error{Status: resp.StatusCode, Message: "OpenBao secret or metadata path was not found (HTTP 404)."}
		}
		if resp.StatusCode != http.StatusOK {
			clear(raw)
			return nil, &Error{Status: resp.StatusCode, Message: fmt.Sprintf("OpenBao returned HTTP %d.", resp.StatusCode)}
		}
		return raw, nil
	}
	return nil, &Error{Message: "OpenBao authentication failed."}
}

func escapePathSegments(s string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(s), "/"), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// Health verifies OpenBao connectivity and authentication using lookup-self.
func (c *Client) Health() error {
	raw, err := c.getJSON("/v1/auth/token/lookup-self")
	clear(raw)
	return err
}

// ReadMetadata fetches KV v2 version metadata without reading any secret values.
func (c *Client) ReadMetadata(mount, secretPath string) (currentVersion int64, keys []string, err error) {
	if !ValidMountOrPath(mount) || !ValidMountOrPath(secretPath) {
		return 0, nil, &Error{Message: ErrInvalidPath.Error()}
	}
	endpoint := fmt.Sprintf("/v1/%s/metadata/%s", url.PathEscape(strings.Trim(mount, "/")), escapePathSegments(secretPath))
	raw, err := c.getJSON(endpoint)
	if err != nil {
		return 0, nil, err
	}
	defer clear(raw)

	var parsed struct {
		Data struct {
			CurrentVersion int64            `json:"current_version"`
			Versions       map[string]any   `json:"versions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, nil, &Error{Message: "OpenBao returned unreadable metadata."}
	}
	return parsed.Data.CurrentVersion, nil, nil
}

// ReadSecretKey fetches one KV v2 secret key value and its version. The caller
// is responsible for clearing the returned slice as soon as sealing finishes.
func (c *Client) ReadSecretKey(mount, secretPath, key string) ([]byte, int64, error) {
	if !ValidMountOrPath(mount) || !ValidMountOrPath(secretPath) {
		return nil, 0, &Error{Message: ErrInvalidPath.Error()}
	}
	if strings.TrimSpace(key) == "" {
		return nil, 0, &Error{Message: ErrSecretKeyMissing.Error()}
	}
	endpoint := fmt.Sprintf("/v1/%s/data/%s", url.PathEscape(strings.Trim(mount, "/")), escapePathSegments(secretPath))
	raw, err := c.getJSON(endpoint)
	if err != nil {
		return nil, 0, err
	}
	defer clear(raw)

	var parsed struct {
		Data struct {
			Data     map[string]json.RawMessage `json:"data"`
			Metadata struct {
				Version int64 `json:"version"`
			} `json:"metadata"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, 0, &Error{Message: "OpenBao returned an unreadable secret payload."}
	}
	rawVal, ok := parsed.Data.Data[key]
	if !ok {
		return nil, 0, &Error{Message: ErrSecretKeyMissing.Error()}
	}
	var str string
	if err := json.Unmarshal(rawVal, &str); err == nil {
		return []byte(str), parsed.Data.Metadata.Version, nil
	}
	trimmed := bytes.TrimSpace(rawVal)
	if bytes.Equal(trimmed, []byte("null")) || len(trimmed) == 0 {
		return nil, 0, &Error{Message: ErrSecretKeyMissing.Error()}
	}
	cp := make([]byte, len(trimmed))
	copy(cp, trimmed)
	return cp, parsed.Data.Metadata.Version, nil
}
