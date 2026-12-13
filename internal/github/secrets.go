package github

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/nacl/box"
)

// Secret & Variable inventory and one-way OpenBao push endpoints (FN6, FN12, OD-58).
// Secret values are sealed in memory with the repository's NaCl public key and
// never written to SQLite, logs, or API responses.

const secretsShown = 100

var secretNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)

// ValidEnvName validates a GitHub Actions/Dependabot secret or variable name.
func ValidEnvName(name string) bool {
	return secretNameRe.MatchString(name) && !strings.HasPrefix(strings.ToUpper(name), "GITHUB_")
}

// Secret is one secret or variable name and the time it was last updated.
type Secret struct {
	Name      string
	UpdatedAt time.Time
}

func (c *Client) listEnvItems(account, owner, repo, subpath, permHint string, isVar bool) ([]Secret, int, error) {
	body, err := c.Get(account, fmt.Sprintf("%s%s?per_page=%d", repoPath(owner, repo), subpath, secretsShown))
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) && ge.Status == http.StatusForbidden && !ge.RateLimited {
			return nil, 0, &Error{
				Status:  ge.Status,
				Message: "The token of " + account + " cannot read " + permHint + ": add the required read permission on GitHub.",
			}
		}
		return nil, 0, err
	}

	type rawItem struct {
		Name      string `json:"name"`
		UpdatedAt string `json:"updated_at"`
	}
	var raw struct {
		TotalCount int       `json:"total_count"`
		Secrets    []rawItem `json:"secrets"`
		Variables  []rawItem `json:"variables"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, 0, fmt.Errorf("read GitHub's list: %w", err)
	}
	items := raw.Secrets
	if isVar {
		items = raw.Variables
	}
	out := make([]Secret, 0, len(items))
	for _, item := range items {
		updated, err := time.Parse(time.RFC3339, item.UpdatedAt)
		if err != nil {
			return nil, 0, fmt.Errorf("read the date of an entry: %w", err)
		}
		out = append(out, Secret{Name: cutText(item.Name, maxShortText), UpdatedAt: updated})
	}
	return out, raw.TotalCount, nil
}

// RepoSecrets lists the first 100 Actions secrets of a repository.
func (c *Client) RepoSecrets(account, owner, repo string) ([]Secret, int, error) {
	secrets, total, err := c.listEnvItems(account, owner, repo, "/actions/secrets", "secret names", false)
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) && ge.Status == http.StatusForbidden && !ge.RateLimited {
			return nil, 0, &Error{
				Status:  ge.Status,
				Message: "The token of " + account + " cannot read secret names: add Secrets: read-only to it on GitHub.",
			}
		}
		return nil, 0, err
	}
	return secrets, total, nil
}

// DependabotSecrets lists the first 100 Dependabot secrets of a repository.
func (c *Client) DependabotSecrets(account, owner, repo string) ([]Secret, int, error) {
	return c.listEnvItems(account, owner, repo, "/dependabot/secrets", "Dependabot secrets (Dependabot secrets: read-only)", false)
}

// RepoVariables lists the first 100 Actions variables of a repository.
func (c *Client) RepoVariables(account, owner, repo string) ([]Secret, int, error) {
	return c.listEnvItems(account, owner, repo, "/actions/variables", "Actions variables (Variables: read-only)", true)
}

func (c *Client) publicKey(account, owner, repo, endpointSuffix string) (keyID string, pubKey [32]byte, err error) {
	body, err := c.Get(account, repoPath(owner, repo)+endpointSuffix)
	if err != nil {
		return "", pubKey, err
	}
	var raw struct {
		KeyID string `json:"key_id"`
		Key   string `json:"key"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.KeyID == "" || raw.Key == "" {
		return "", pubKey, fmt.Errorf("read repository public key")
	}
	decoded, err := base64.StdEncoding.DecodeString(raw.Key)
	if err != nil || len(decoded) != 32 {
		return "", pubKey, fmt.Errorf("decode repository public key: expected 32 bytes")
	}
	copy(pubKey[:], decoded)
	return raw.KeyID, pubKey, nil
}

// RepoPublicKey fetches the Actions secrets LibSodium public key.
func (c *Client) RepoPublicKey(account, owner, repo string) (keyID string, pubKey [32]byte, err error) {
	return c.publicKey(account, owner, repo, "/actions/secrets/public-key")
}

// DependabotPublicKey fetches the Dependabot secrets LibSodium public key.
func (c *Client) DependabotPublicKey(account, owner, repo string) (keyID string, pubKey [32]byte, err error) {
	return c.publicKey(account, owner, repo, "/dependabot/secrets/public-key")
}

// SealSecret encrypts secret bytes with a 32-byte Curve25519 public key using
// NaCl sealed box (golang.org/x/crypto/nacl/box.SealAnonymous) and returns base64.
func SealSecret(pubKey [32]byte, secret []byte) (string, error) {
	encrypted, err := box.SealAnonymous(nil, secret, &pubKey, rand.Reader)
	if err != nil {
		return "", fmt.Errorf("encrypt secret for GitHub: %w", err)
	}
	return base64.StdEncoding.EncodeToString(encrypted), nil
}

func (c *Client) putEncryptedSecret(account, owner, repo, basePath, keySuffix, name string, secret []byte) error {
	if !ValidEnvName(name) {
		return &Error{Message: "Invalid secret name: must match ^[A-Za-z_][A-Za-z0-9_]*$ and not start with GITHUB_."}
	}
	keyID, pubKey, err := c.publicKey(account, owner, repo, keySuffix)
	if err != nil {
		return err
	}
	sealed, err := SealSecret(pubKey, secret)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s%s/%s", repoPath(owner, repo), basePath, url.PathEscape(name))
	if err := c.Put(account, path, map[string]string{
		"encrypted_value": sealed,
		"key_id":          keyID,
	}, http.StatusCreated, http.StatusNoContent); err != nil {
		return err
	}
	c.InvalidateRepo(owner, repo)
	return nil
}

// PutSecret encrypts and pushes a repository Actions secret.
func (c *Client) PutSecret(account, owner, repo, name string, secret []byte) error {
	return c.putEncryptedSecret(account, owner, repo, "/actions/secrets", "/actions/secrets/public-key", name, secret)
}

// DeleteSecret removes a repository Actions secret.
func (c *Client) DeleteSecret(account, owner, repo, name string) error {
	if !ValidEnvName(name) {
		return &Error{Message: "Invalid secret name."}
	}
	if err := c.Delete(account, repoPath(owner, repo)+"/actions/secrets/"+url.PathEscape(name), http.StatusNoContent); err != nil {
		return err
	}
	c.InvalidateRepo(owner, repo)
	return nil
}

// PutDependabotSecret encrypts and pushes a repository Dependabot secret.
func (c *Client) PutDependabotSecret(account, owner, repo, name string, secret []byte) error {
	return c.putEncryptedSecret(account, owner, repo, "/dependabot/secrets", "/dependabot/secrets/public-key", name, secret)
}

// DeleteDependabotSecret removes a repository Dependabot secret.
func (c *Client) DeleteDependabotSecret(account, owner, repo, name string) error {
	if !ValidEnvName(name) {
		return &Error{Message: "Invalid Dependabot secret name."}
	}
	if err := c.Delete(account, repoPath(owner, repo)+"/dependabot/secrets/"+url.PathEscape(name), http.StatusNoContent); err != nil {
		return err
	}
	c.InvalidateRepo(owner, repo)
	return nil
}

// PutVariable creates or updates a plaintext Actions repository variable.
func (c *Client) PutVariable(account, owner, repo, name, value string) error {
	if !ValidEnvName(name) {
		return &Error{Message: "Invalid variable name: must match ^[A-Za-z_][A-Za-z0-9_]*$ and not start with GITHUB_."}
	}
	payload := map[string]string{"name": name, "value": value}
	err := c.Patch(account, repoPath(owner, repo)+"/actions/variables/"+url.PathEscape(name), payload, http.StatusNoContent)
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) && ge.Status == http.StatusNotFound {
			err = c.Post(account, repoPath(owner, repo)+"/actions/variables", payload, http.StatusCreated)
		}
	}
	if err != nil {
		return err
	}
	c.InvalidateRepo(owner, repo)
	return nil
}

// DeleteVariable removes an Actions repository variable.
func (c *Client) DeleteVariable(account, owner, repo, name string) error {
	if !ValidEnvName(name) {
		return &Error{Message: "Invalid variable name."}
	}
	if err := c.Delete(account, repoPath(owner, repo)+"/actions/variables/"+url.PathEscape(name), http.StatusNoContent); err != nil {
		return err
	}
	c.InvalidateRepo(owner, repo)
	return nil
}
