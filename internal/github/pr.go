package github

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// PR-only workflow escalation, file inspection, and Repo Readiness checks
// (FN13, OD-59). Direct pushes to the default branch are refused by design.

type PullRequest struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"url"`
	Branch  string `json:"branch"`
	Title   string `json:"title"`
}

func escapeGitHubFilePath(filePath string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(filePath), "/"), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// GetFileContent reads a single repository file and its git blob SHA on ref.
func (c *Client) GetFileContent(account, owner, repo, filePath, ref string) (content string, sha string, found bool, err error) {
	apiPath := repoPath(owner, repo) + "/contents/" + escapeGitHubFilePath(filePath)
	if ref != "" {
		apiPath += "?ref=" + url.QueryEscape(ref)
	}
	body, err := c.GetFresh(account, apiPath, 2*time.Second)
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) && ge.Status == http.StatusNotFound {
			return "", "", false, nil
		}
		return "", "", false, err
	}
	var raw struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		SHA      string `json:"sha"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", "", false, fmt.Errorf("read file metadata: %w", err)
	}
	if raw.Type != "" && raw.Type != "file" {
		return "", "", false, nil
	}
	if raw.Encoding == "base64" {
		decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(raw.Content, "\n", ""))
		if err != nil {
			return "", "", false, fmt.Errorf("decode file content: %w", err)
		}
		return string(decoded), raw.SHA, true, nil
	}
	return raw.Content, raw.SHA, true, nil
}

// ListWorkflowFiles lists .yml/.yaml filenames in .github/workflows/ on ref.
func (c *Client) ListWorkflowFiles(account, owner, repo, ref string) ([]string, error) {
	apiPath := repoPath(owner, repo) + "/contents/.github/workflows"
	if ref != "" {
		apiPath += "?ref=" + url.QueryEscape(ref)
	}
	body, err := c.GetFresh(account, apiPath, 2*time.Second)
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) && ge.Status == http.StatusNotFound {
			return []string{}, nil
		}
		return nil, err
	}
	var items []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, fmt.Errorf("read .github/workflows listing: %w", err)
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it.Type == "file" && (strings.HasSuffix(it.Name, ".yml") || strings.HasSuffix(it.Name, ".yaml")) {
			out = append(out, it.Name)
		}
	}
	return out, nil
}

// ReadinessProbe inspects Branch Protection / Rulesets and .github/CODEOWNERS.
func (c *Client) ReadinessProbe(account, owner, repo, defaultBranch string) (protected bool, reviewers int, codeowners string, codeownersFound bool, err error) {
	protPath := repoPath(owner, repo) + "/branches/" + url.PathEscape(defaultBranch) + "/protection"
	body, err := c.Get(account, protPath)
	if err == nil {
		protected = true
		var parsed struct {
			RequiredPullRequestReviews *struct {
				RequiredApprovingReviewCount int `json:"required_approving_review_count"`
			} `json:"required_pull_request_reviews"`
		}
		if json.Unmarshal(body, &parsed) == nil && parsed.RequiredPullRequestReviews != nil {
			reviewers = parsed.RequiredPullRequestReviews.RequiredApprovingReviewCount
			if reviewers == 0 {
				reviewers = 1
			}
		}
	} else {
		var ge *Error
		if !errors.As(err, &ge) || (ge.Status != http.StatusNotFound && ge.Status != http.StatusForbidden) || ge.RateLimited {
			return false, 0, "", false, err
		}
		// Fallback check on Repository Rulesets (supports GitHub Free public or ruleset-protected repos).
		rulesPath := repoPath(owner, repo) + "/rules/branches/" + url.PathEscape(defaultBranch)
		if rbody, rerr := c.Get(account, rulesPath); rerr == nil {
			var rules []struct {
				Type       string `json:"type"`
				Parameters struct {
					RequiredApprovingReviewCount int `json:"required_approving_review_count"`
				} `json:"parameters"`
			}
			if json.Unmarshal(rbody, &rules) == nil {
				for _, rule := range rules {
					if rule.Type == "pull_request" {
						protected = true
						if rule.Parameters.RequiredApprovingReviewCount > reviewers {
							reviewers = rule.Parameters.RequiredApprovingReviewCount
						}
					}
				}
			}
		}
	}

	co, _, coFound, coErr := c.GetFileContent(account, owner, repo, ".github/CODEOWNERS", defaultBranch)
	if coErr != nil {
		return protected, reviewers, "", false, coErr
	}
	return protected, reviewers, co, coFound, nil
}

func (c *Client) createBranch(account, owner, repo, baseBranch, newBranch string) error {
	if !strings.HasPrefix(newBranch, "workflow-node/") || newBranch == baseBranch {
		return &Error{Message: "Refusing unsafe branch name; PR branches must use workflow-node/ prefix."}
	}
	refBody, err := c.GetFresh(account, repoPath(owner, repo)+"/git/ref/heads/"+url.PathEscape(baseBranch), 0)
	if err != nil {
		return err
	}
	var refParsed struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.Unmarshal(refBody, &refParsed); err != nil || refParsed.Object.SHA == "" {
		return fmt.Errorf("read base branch SHA")
	}

	return c.Post(account, repoPath(owner, repo)+"/git/refs", map[string]string{
		"ref": "refs/heads/" + newBranch,
		"sha": refParsed.Object.SHA,
	}, http.StatusCreated)
}

func (c *Client) commitFileOnBranch(account, owner, repo, branch, filePath, message string, content []byte) error {
	if !strings.HasPrefix(branch, "workflow-node/") {
		return &Error{Message: "Direct commits to non-PR branches are forbidden."}
	}
	_, existingSHA, found, err := c.GetFileContent(account, owner, repo, filePath, branch)
	if err != nil {
		return err
	}
	payload := map[string]string{
		"message": message,
		"content": base64.StdEncoding.EncodeToString(content),
		"branch":  branch,
	}
	if found && existingSHA != "" {
		payload["sha"] = existingSHA
	}
	_, err = c.PutJSON(account, repoPath(owner, repo)+"/contents/"+escapeGitHubFilePath(filePath),
		payload, http.StatusOK, http.StatusCreated)
	return err
}

func (c *Client) openPR(account, owner, repo, headBranch, baseBranch, title, body string) (PullRequest, error) {
	raw, err := c.PostJSON(account, repoPath(owner, repo)+"/pulls", map[string]string{
		"title": title,
		"head":  headBranch,
		"base":  baseBranch,
		"body":  body,
	}, http.StatusCreated)
	if err != nil {
		return PullRequest{}, err
	}
	var parsed struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
		Title   string `json:"title"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return PullRequest{}, fmt.Errorf("read opened PR response: %w", err)
	}
	link := ""
	if strings.HasPrefix(parsed.HTMLURL, "https://github.com/") {
		link = parsed.HTMLURL
	}
	c.InvalidateRepo(owner, repo)
	return PullRequest{
		Number:  parsed.Number,
		HTMLURL: link,
		Branch:  headBranch,
		Title:   parsed.Title,
	}, nil
}

// CreateWorkflowPR creates an isolated workflow-node/... branch from baseBranch,
// commits .github/workflows/<file> and .workflow-node/<file>.ir.json, and
// opens a Pull Request. Direct commits to baseBranch are never permitted.
func (c *Client) CreateWorkflowPR(account, owner, repo, baseBranch, branchName, workflowFile string, yamlBytes, irBytes []byte, title, body string) (PullRequest, error) {
	baseName := path.Base(workflowFile)
	if err := c.createBranch(account, owner, repo, baseBranch, branchName); err != nil {
		return PullRequest{}, err
	}
	if err := c.commitFileOnBranch(account, owner, repo, branchName, ".github/workflows/"+baseName,
		"chore(workflows): update .github/workflows/"+baseName, yamlBytes); err != nil {
		return PullRequest{}, err
	}
	if len(irBytes) > 0 {
		if err := c.commitFileOnBranch(account, owner, repo, branchName, ".workflow-node/"+baseName+".ir.json",
			"chore(workflows): update .workflow-node/"+baseName+".ir.json", irBytes); err != nil {
			return PullRequest{}, err
		}
	}
	return c.openPR(account, owner, repo, branchName, baseBranch, title, body)
}

// CreateGuardrailsPR opens a PR adding .github/CODEOWNERS to protect workflow paths.
func (c *Client) CreateGuardrailsPR(account, owner, repo, baseBranch, branchName, codeownersContent string) (PullRequest, error) {
	if err := c.createBranch(account, owner, repo, baseBranch, branchName); err != nil {
		return PullRequest{}, err
	}
	if err := c.commitFileOnBranch(account, owner, repo, branchName, ".github/CODEOWNERS",
		"chore(security): add CODEOWNERS for workflows", []byte(codeownersContent)); err != nil {
		return PullRequest{}, err
	}
	return c.openPR(account, owner, repo, branchName, baseBranch,
		"chore(security): add .github/CODEOWNERS for workflows",
		"Adds `.github/CODEOWNERS` requiring review on `/.github/workflows/` and `/.workflow-node/` changes.\n\nGenerated by `workflow-node`.")
}
