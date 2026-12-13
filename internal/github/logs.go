package github

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Run controls, GitHub Compare API (ETag-cached), and on-demand memory-only
// failed-step log tail retrieval (FN15, OD-61).
// Logs are streamed into bounded memory buffers and are NEVER persisted to SQLite
// or disk.

const (
	maxLogBytes    = 256 << 10 // 256 KiB cap per failed job log download
	maxTailLines   = 150       // tail lines kept per failed job
	maxFailedJobs  = 5         // max failed jobs fetched per run
	maxLogLineRune = 500
)

type LogLine struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
	Error  bool   `json:"error,omitempty"`
}

type JobLogTail struct {
	JobID      int64     `json:"job_id"`
	JobName    string    `json:"job_name"`
	Conclusion string    `json:"conclusion"`
	HTMLURL    string    `json:"html_url,omitempty"`
	Truncated  bool      `json:"truncated,omitempty"`
	Lines      []LogLine `json:"lines"`
}

// CancelRun requests cancellation of an in-progress or queued workflow run.
func (c *Client) CancelRun(account, owner, repo string, runID int64) error {
	path := fmt.Sprintf("%s/actions/runs/%d/cancel", repoPath(owner, repo), runID)
	_, err := c.doJSONResponse(http.MethodPost, account, path, nil, http.StatusAccepted, http.StatusOK)
	return err
}

// RerunFailedJobs re-triggers only the failed jobs of a completed workflow run.
func (c *Client) RerunFailedJobs(account, owner, repo string, runID int64) error {
	path := fmt.Sprintf("%s/actions/runs/%d/rerun-failed-jobs", repoPath(owner, repo), runID)
	_, err := c.doJSONResponse(http.MethodPost, account, path, nil, http.StatusCreated, http.StatusAccepted, http.StatusOK)
	return err
}

// CompareCommits compares base...head via GitHub's Compare API (ETag-cached
// through Client.Get) and returns ahead_by commits plus safe GitHub compare URL.
func (c *Client) CompareCommits(account, owner, repo, base, head string) (aheadBy int, htmlURL string, err error) {
	path := repoPath(owner, repo) + "/compare/" + url.PathEscape(base) + "..." + url.PathEscape(head)
	body, err := c.Get(account, path)
	if err != nil {
		return 0, "", err
	}
	var raw struct {
		AheadBy int    `json:"ahead_by"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return 0, "", fmt.Errorf("read GitHub commit comparison: %w", err)
	}
	return raw.AheadBy, githubLink(raw.HTMLURL), nil
}

// FailedRunLogs fetches the tail of failed jobs in runID strictly into bounded
// memory buffers, flagging lines containing "##[error]".
func (c *Client) FailedRunLogs(account, owner, repo string, runID int64) ([]JobLogTail, error) {
	path := repoPath(owner, repo) + "/actions/runs/" + strconv.FormatInt(runID, 10) + "/jobs?per_page=100"
	body, err := c.GetFresh(account, path, 0)
	if err != nil {
		return nil, err
	}
	var rawJobs struct {
		Jobs []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
			HTMLURL    string `json:"html_url"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(body, &rawJobs); err != nil {
		return nil, fmt.Errorf("read jobs for logs: %w", err)
	}

	tails := make([]JobLogTail, 0)
	for _, j := range rawJobs.Jobs {
		if j.Conclusion != "failure" && j.Conclusion != "timed_out" && j.Conclusion != "startup_failure" {
			continue
		}
		if len(tails) >= maxFailedJobs {
			break
		}
		rawLog, truncated, lerr := c.fetchJobLogBytes(account, owner, repo, j.ID)
		if lerr != nil {
			tails = append(tails, JobLogTail{
				JobID:      j.ID,
				JobName:    j.Name,
				Conclusion: j.Conclusion,
				HTMLURL:    githubLink(j.HTMLURL),
				Lines: []LogLine{
					{Number: 1, Text: "Could not load job log: " + lerr.Error(), Error: true},
				},
			})
			continue
		}
		lines, tailTrunc := tailLogLines(string(rawLog))
		tails = append(tails, JobLogTail{
			JobID:      j.ID,
			JobName:    j.Name,
			Conclusion: j.Conclusion,
			HTMLURL:    githubLink(j.HTMLURL),
			Truncated:  truncated || tailTrunc,
			Lines:      lines,
		})
	}
	return tails, nil
}

func (c *Client) fetchJobLogBytes(account, owner, repo string, jobID int64) ([]byte, bool, error) {
	account = strings.ToLower(account)
	token, err := c.bearerToken(account)
	if err != nil {
		return nil, false, err
	}
	path := fmt.Sprintf("%s/actions/jobs/%d/logs", repoPath(owner, repo), jobID)
	req, err := http.NewRequest(http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, false, fmt.Errorf("build log request: %w", err)
	}
	setHeaders(req, token)

	noFollow := *c.HTTP
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := noFollow.Do(req)
	if err != nil {
		return nil, false, &Error{Message: "GitHub could not be reached for job logs."}
	}
	defer func() { _ = resp.Body.Close() }()
	c.noteHeaders(account, resp)

	switch resp.StatusCode {
	case http.StatusOK:
		return readBoundedLog(resp.Body)
	case http.StatusFound, http.StatusMovedPermanently, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		location := resp.Header.Get("Location")
		if !allowedRedirectLocation(c.BaseURL, location) {
			return nil, false, &Error{Status: resp.StatusCode, Message: "GitHub redirected job logs to an unaccepted address."}
		}
		// Fetch redirect URL without Authorization header.
		sreq, err := http.NewRequest(http.MethodGet, location, nil)
		if err != nil {
			return nil, false, &Error{Message: "Invalid job log redirect URL."}
		}
		sreq.Header.Set("User-Agent", "workflow-node")
		sresp, err := c.HTTP.Do(sreq)
		if err != nil {
			return nil, false, &Error{Message: "GitHub log storage could not be reached."}
		}
		defer func() { _ = sresp.Body.Close() }()
		if sresp.StatusCode != http.StatusOK {
			return nil, false, &Error{Status: sresp.StatusCode, Message: fmt.Sprintf("GitHub log storage answered HTTP %d.", sresp.StatusCode)}
		}
		return readBoundedLog(sresp.Body)
	default:
		return nil, false, c.failure(resp, path)
	}
}

func allowedRedirectLocation(baseURL, location string) bool {
	if httpsWithoutUser(location) {
		return true
	}
	// Allow loopback http redirects in unit tests when BaseURL is an httptest server.
	u, err := url.Parse(location)
	if err != nil || u.Scheme != "http" || u.User != nil {
		return false
	}
	return strings.HasPrefix(baseURL, "http://127.0.0.1:") || strings.HasPrefix(baseURL, "http://localhost:")
}

func readBoundedLog(r io.Reader) ([]byte, bool, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxLogBytes+1))
	if err != nil {
		return nil, false, &Error{Message: "GitHub log stream was cut off."}
	}
	if len(data) > maxLogBytes {
		return data[:maxLogBytes], true, nil
	}
	return data, false, nil
}

func tailLogLines(raw string) ([]LogLine, bool) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	rawLines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	truncated := false
	start := 0
	if len(rawLines) > maxTailLines {
		start = len(rawLines) - maxTailLines
		truncated = true
	}
	out := make([]LogLine, 0, len(rawLines)-start)
	for i := start; i < len(rawLines); i++ {
		text := sanitizeLogText(rawLines[i])
		isErr := strings.Contains(text, "##[error]") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "error:")
		out = append(out, LogLine{
			Number: i + 1,
			Text:   text,
			Error:  isErr,
		})
	}
	return out, truncated
}

func sanitizeLogText(s string) string {
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxLogLineRune {
			b.WriteString("…")
			break
		}
		if r < 0x20 && r != '\t' || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
		count++
	}
	return b.String()
}
