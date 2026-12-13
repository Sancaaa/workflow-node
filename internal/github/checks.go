package github

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// GitHub App Check Run publishing & PR changed-file listing for PR workflow
// validation (FN14, OD-59).

const maxCheckAnnotations = 50

type PRFile struct {
	Filename string `json:"filename"`
	Status   string `json:"status"`
}

type CheckAnnotation struct {
	Path            string `json:"path"`
	StartLine       int    `json:"start_line"`
	EndLine         int    `json:"end_line"`
	AnnotationLevel string `json:"annotation_level"` // "notice", "warning", "failure"
	Title           string `json:"title,omitempty"`
	Message         string `json:"message"`
}

type CheckRunOutput struct {
	Title       string            `json:"title"`
	Summary     string            `json:"summary"`
	Annotations []CheckAnnotation `json:"annotations,omitempty"`
}

// ListPullRequestFiles lists up to 100 changed files in pull request prNumber.
func (c *Client) ListPullRequestFiles(account, owner, repo string, prNumber int64) ([]PRFile, error) {
	path := fmt.Sprintf("%s/pulls/%d/files?per_page=100", repoPath(owner, repo), prNumber)
	body, err := c.GetFresh(account, path, 0)
	if err != nil {
		return nil, err
	}
	var out []PRFile
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("read PR changed files: %w", err)
	}
	return out, nil
}

// PublishCheckRun creates a completed Check Run (e.g. "workflow-node/validate")
// on headSHA with up to 50 line annotations.
func (c *Client) PublishCheckRun(account, owner, repo, name, headSHA, status, conclusion string, output CheckRunOutput) error {
	if len(output.Annotations) > maxCheckAnnotations {
		output.Annotations = output.Annotations[:maxCheckAnnotations]
	}
	payload := map[string]any{
		"name":       name,
		"head_sha":   headSHA,
		"status":     status,
		"conclusion": conclusion,
		"output":     output,
	}
	_, err := c.PostJSON(account, repoPath(owner, repo)+"/check-runs", payload, http.StatusCreated, http.StatusOK)
	return err
}
