package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"workflow-node/internal/github"
	"workflow-node/internal/store"
	"workflow-node/internal/workflow"
)

const maxWebhookBody = 1 << 20 // 1 MiB cap for inbound GitHub webhook payloads

// Handler wraps next with Secure while exempting POST /api/webhooks/github
// from the browser sameOrigin check (GitHub sends HMAC signatures instead of a
// browser Origin header). The exact CSP and security headers are preserved, and
// internal/web/security.go remains untouched for kit sync.
func (s *Server) Handler(next http.Handler) http.Handler {
	secured := Secure(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/webhooks/github" {
			w.Header().Set("Content-Security-Policy",
				"default-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
			w.Header().Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
			return
		}
		secured.ServeHTTP(w, r)
	})
}

type webhookPayload struct {
	Action     string `json:"action"`
	Repository struct {
		Name     string `json:"name"`
		FullName string `json:"full_name"`
		Owner    struct {
			Login string `json:"login"`
		} `json:"owner"`
	} `json:"repository"`
	Organization struct {
		Login string `json:"login"`
	} `json:"organization"`
	WorkflowRun *struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		DisplayTitle string `json:"display_title"`
		Event        string `json:"event"`
		Status       string `json:"status"`
		Conclusion   string `json:"conclusion"`
		HTMLURL      string `json:"html_url"`
		HeadBranch   string `json:"head_branch"`
		RunNumber    int64  `json:"run_number"`
	} `json:"workflow_run"`
	WorkflowJob *struct {
		ID         int64  `json:"id"`
		RunID      int64  `json:"run_id"`
		Name       string `json:"name"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		HTMLURL    string `json:"html_url"`
	} `json:"workflow_job"`
	DeploymentStatus *struct {
		ID          int64  `json:"id"`
		State       string `json:"state"`
		Environment string `json:"environment"`
		TargetURL   string `json:"target_url"`
		Description string `json:"description"`
	} `json:"deployment_status"`
	Deployment *struct {
		Environment string `json:"environment"`
	} `json:"deployment"`
	PullRequest *struct {
		Number  int64  `json:"number"`
		State   string `json:"state"`
		HTMLURL string `json:"html_url"`
		Head    struct {
			SHA string `json:"sha"`
			Ref string `json:"ref"`
		} `json:"head"`
	} `json:"pull_request"`
}

func verifyHMACSHA256(body []byte, sigHeader, secret string) bool {
	if secret == "" {
		return false
	}
	hexSig, ok := strings.CutPrefix(sigHeader, "sha256=")
	if !ok || len(hexSig) != sha256.Size*2 {
		return false
	}
	got, err := hex.DecodeString(hexSig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

func (s *Server) verifyWebhookAccount(body []byte, sigHeader, ownerHint string) (store.Account, bool) {
	if !strings.HasPrefix(sigHeader, "sha256=") || len(sigHeader) != 7+sha256.Size*2 {
		return store.Account{}, false
	}
	accounts, err := store.ListAccounts(s.db)
	if err != nil {
		slog.Error("list accounts for webhook verification", "err", err)
		return store.Account{}, false
	}

	var candidates []store.Account
	for _, a := range accounts {
		if !a.WebhookSecretSet {
			continue
		}
		if ownerHint != "" && strings.EqualFold(a.Login, ownerHint) {
			candidates = append([]store.Account{a}, candidates...)
		} else {
			candidates = append(candidates, a)
		}
	}
	for _, a := range candidates {
		secret, err := s.gh.LoadWebhookSecret(a.Login)
		if err != nil || secret == "" {
			continue
		}
		if verifyHMACSHA256(body, sigHeader, secret) {
			return a, true
		}
	}
	return store.Account{}, false
}

func webhookRepo(p *webhookPayload) (owner, repo string) {
	owner = strings.TrimSpace(p.Repository.Owner.Login)
	repo = strings.TrimSpace(p.Repository.Name)
	if (owner == "" || repo == "") && strings.Contains(p.Repository.FullName, "/") {
		o, r, _ := strings.Cut(p.Repository.FullName, "/")
		if owner == "" {
			owner = strings.TrimSpace(o)
		}
		if repo == "" {
			repo = strings.TrimSpace(r)
		}
	}
	if owner == "" {
		owner = strings.TrimSpace(p.Organization.Login)
	}
	return owner, repo
}

// githubWebhook receives signed GitHub webhooks (POST /api/webhooks/github),
// verifies X-Hub-Signature-256 against the configured HMAC-SHA256 secret,
// invalidates cached GitHub API data, correlates workflow_dispatch request_id
// immediately, and fans out updates to SSE and /api/events/feed.
func (s *Server) githubWebhook(w http.ResponseWriter, r *http.Request) {
	event := strings.TrimSpace(r.Header.Get("X-GitHub-Event"))
	if event == "" {
		event = "unknown"
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.metrics.incWebhook(event, "bad_request")
			writeError(w, http.StatusRequestEntityTooLarge, "Webhook payload is larger than 1 MB.")
			return
		}
		s.metrics.incWebhook(event, "bad_request")
		writeError(w, http.StatusBadRequest, "Could not read webhook body.")
		return
	}

	// Best-effort owner hint from unverified JSON only to order candidate secrets;
	// every field remains untrusted until HMAC-SHA256 passes.
	var payload webhookPayload
	_ = json.Unmarshal(body, &payload)
	hintOwner, _ := webhookRepo(&payload)

	sigHeader := r.Header.Get("X-Hub-Signature-256")
	account, verified := s.verifyWebhookAccount(body, sigHeader, hintOwner)
	if !verified {
		s.metrics.incWebhook(event, "invalid_signature")
		detail := "event " + sanitizeWebhookEventLabel(event)
		if github.ValidLogin(hintOwner) {
			detail += " owner " + hintOwner
		}
		if s.anon.allow() {
			s.record(r, store.User{}, "webhook.refused", "", store.ResultRefused, detail)
			s.pushFeed(FeedEvent{
				Type:    "webhook.refused",
				Message: "Rejected unsigned or invalid GitHub webhook (" + detail + ").",
			})
		}
		writeError(w, http.StatusUnauthorized, "Invalid webhook signature.")
		return
	}

	if err := json.Unmarshal(body, &payload); err != nil {
		s.metrics.incWebhook(event, "bad_request")
		writeError(w, http.StatusBadRequest, "Webhook payload is not valid JSON.")
		return
	}

	s.metrics.incWebhook(event, "ok")
	if event == "ping" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": "ping", "account": account.Login})
		return
	}

	owner, repo := webhookRepo(&payload)
	if github.ValidLogin(owner) && github.ValidRepo(repo) {
		s.gh.InvalidateRepo(owner, repo)
	}

	var matchedApp *store.App
	if apps, err := store.ListApps(s.db); err == nil {
		for i := range apps {
			if strings.EqualFold(apps[i].Owner, owner) && strings.EqualFold(apps[i].Repo, repo) {
				matchedApp = &apps[i]
				break
			}
		}
	}

	ssePayload := map[string]any{
		"type":   event,
		"action": payload.Action,
		"owner":  owner,
		"repo":   repo,
	}
	if matchedApp != nil {
		ssePayload["app_id"] = matchedApp.ID
	}

	switch event {
	case "workflow_run":
		if payload.WorkflowRun != nil {
			wr := payload.WorkflowRun
			ssePayload["run_id"] = wr.ID
			ssePayload["status"] = wr.Status
			ssePayload["conclusion"] = wr.Conclusion

			if matchedApp != nil {
				s.correlateWebhookRun(*matchedApp, wr.ID, wr.DisplayTitle, wr.HTMLURL, clientIP(r))
				if payload.Action == "completed" && isFailureConclusion(wr.Conclusion) {
					s.pushFeed(FeedEvent{
						Type:       "workflow.failed",
						AppID:      matchedApp.ID,
						App:        matchedApp.Name,
						Repo:       owner + "/" + repo,
						RunID:      wr.ID,
						Status:     wr.Status,
						Conclusion: wr.Conclusion,
						URL:        safeGitHubURL(wr.HTMLURL),
						Message:    "Workflow " + wr.Name + " ended with " + wr.Conclusion + " on " + owner + "/" + repo + ".",
					})
				}
			}
		}
	case "workflow_job":
		if payload.WorkflowJob != nil {
			ssePayload["run_id"] = payload.WorkflowJob.RunID
			ssePayload["status"] = payload.WorkflowJob.Status
			ssePayload["conclusion"] = payload.WorkflowJob.Conclusion
		}
	case "deployment_status":
		if payload.DeploymentStatus != nil {
			ds := payload.DeploymentStatus
			ssePayload["status"] = ds.State
			envName := ds.Environment
			if envName == "" && payload.Deployment != nil {
				envName = payload.Deployment.Environment
			}
			if (ds.State == "failure" || ds.State == "error") && matchedApp != nil {
				s.pushFeed(FeedEvent{
					Type:    "deployment.failed",
					AppID:   matchedApp.ID,
					App:     matchedApp.Name,
					Repo:    owner + "/" + repo,
					Status:  ds.State,
					URL:     safeGitHubURL(ds.TargetURL),
					Message: "Deployment to " + envName + " ended with " + ds.State + " on " + owner + "/" + repo + ".",
				})
			}
		}
	case "pull_request":
		if payload.PullRequest != nil {
			pr := payload.PullRequest
			ssePayload["status"] = pr.State
			if matchedApp != nil && pr.Number > 0 && pr.Head.SHA != "" &&
				(payload.Action == "opened" || payload.Action == "synchronize" || payload.Action == "reopened") {
				s.validatePRWorkflows(*matchedApp, pr.Number, pr.Head.SHA, pr.HTMLURL, clientIP(r))
			}
		}
	}

	s.broadcastSSE("update", ssePayload)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": event})
}

func isFailureConclusion(conclusion string) bool {
	switch conclusion {
	case "failure", "timed_out", "action_required", "startup_failure":
		return true
	default:
		return false
	}
}

func (s *Server) correlateWebhookRun(app store.App, runID int64, displayTitle, htmlURL, ip string) {
	if runID <= 0 || displayTitle == "" {
		return
	}
	pending, err := store.PendingDispatchesForApp(s.db, app.ID)
	if err != nil {
		slog.Error("list pending dispatches for webhook", "err", err)
		return
	}
	cleanURL := safeGitHubURL(htmlURL)
	for _, d := range pending {
		if d.RequestID == "" || !strings.Contains(displayTitle, d.RequestID) {
			continue
		}
		target := buttonTarget(app, "dispatch")
		if b, err := store.GetButton(s.db, d.ButtonID); err == nil {
			target = buttonTarget(app, b.Label)
		}
		who := store.User{ID: d.UserID, Username: d.Username}
		if s.finishRunFound(d, runID, cleanURL, target, who, ip, "webhook") {
			return
		}
	}
}

func (s *Server) finishRunFound(d store.Dispatch, runID int64, runURL, target string, who store.User, ip, source string) bool {
	won, err := store.TryFinishDispatch(s.db, d.ID, store.DispatchFound, runID, runURL, "")
	if err != nil {
		slog.Error("record the run of a button", "err", err)
		return false
	}
	if !won {
		return false
	}
	if source == "webhook" {
		s.metrics.dispatchWebhook.Add(1)
	} else {
		s.metrics.dispatchPoll.Add(1)
	}
	detail := "request_id " + d.RequestID + " is run " + strconv.FormatInt(runID, 10)
	if runURL != "" {
		detail += " " + runURL
	}
	s.recordFrom(ip, who, "button.run", target, store.ResultOK, detail)
	s.broadcastSSE("update", map[string]any{
		"type":       "dispatch",
		"app_id":     d.AppID,
		"button_id":  d.ButtonID,
		"run_id":     runID,
		"state":      store.DispatchFound,
		"request_id": d.RequestID,
	})
	return true
}

func isWorkflowFilePath(path string) bool {
	if !strings.HasPrefix(path, ".github/workflows/") {
		return false
	}
	return strings.HasSuffix(path, ".yml") || strings.HasSuffix(path, ".yaml")
}

func (s *Server) validatePRWorkflows(app store.App, prNumber int64, headSHA, prURL, ip string) {
	files, err := s.gh.ListPullRequestFiles(app.Owner, app.Owner, app.Repo, prNumber)
	if err != nil {
		slog.Warn("list PR files for workflow check run", "repo", app.Owner+"/"+app.Repo, "pr", prNumber, "err", err)
		return
	}
	var wfFiles []string
	for _, f := range files {
		if f.Status == "removed" || !isWorkflowFilePath(f.Filename) {
			continue
		}
		wfFiles = append(wfFiles, f.Filename)
	}
	if len(wfFiles) == 0 {
		return
	}

	annotations := make([]github.CheckAnnotation, 0)
	errorCount := 0
	warnCount := 0
	for _, wfPath := range wfFiles {
		content, _, found, err := s.gh.GetFileContent(app.Owner, app.Owner, app.Repo, wfPath, headSHA)
		if err != nil {
			errorCount++
			annotations = append(annotations, github.CheckAnnotation{
				Path:            wfPath,
				StartLine:       1,
				EndLine:         1,
				AnnotationLevel: "failure",
				Title:           "workflow-node/fetch",
				Message:         "Could not read workflow file at " + headSHA + ": " + err.Error(),
			})
			continue
		}
		if !found {
			continue
		}
		findings, err := workflow.LintYAML(wfPath, []byte(content))
		if err != nil {
			errorCount++
			annotations = append(annotations, github.CheckAnnotation{
				Path:            wfPath,
				StartLine:       1,
				EndLine:         1,
				AnnotationLevel: "failure",
				Title:           "workflow-node/lint",
				Message:         err.Error(),
			})
			continue
		}
		for _, f := range findings {
			line := f.Line
			if line <= 0 {
				line = 1
			}
			level := "warning"
			if f.Severity == "error" {
				level = "failure"
				errorCount++
			} else {
				warnCount++
			}
			annotations = append(annotations, github.CheckAnnotation{
				Path:            wfPath,
				StartLine:       line,
				EndLine:         line,
				AnnotationLevel: level,
				Title:           f.Rule,
				Message:         f.Message,
			})
		}
	}

	conclusion := "success"
	title := "Workflow validation passed"
	if errorCount > 0 {
		conclusion = "failure"
		title = "Workflow validation failed (" + strconv.Itoa(errorCount) + " error(s), " + strconv.Itoa(warnCount) + " warning(s))"
	} else if warnCount > 0 {
		title = "Workflow validation passed with " + strconv.Itoa(warnCount) + " warning(s)"
	}

	summary := "Validated " + strconv.Itoa(len(wfFiles)) + " workflow file(s) with actionlint and security lint rules (" +
		strconv.Itoa(errorCount) + " error(s), " + strconv.Itoa(warnCount) + " warning(s))."
	output := github.CheckRunOutput{
		Title:       title,
		Summary:     summary,
		Annotations: annotations,
	}
	if err := s.gh.PublishCheckRun(app.Owner, app.Owner, app.Repo, "workflow-node/validate", headSHA, "completed", conclusion, output); err != nil {
		slog.Warn("publish Check Run workflow-node/validate", "repo", app.Owner+"/"+app.Repo, "pr", prNumber, "err", err)
		return
	}

	res := store.ResultOK
	if conclusion != "success" {
		res = store.ResultFailed
		s.pushFeed(FeedEvent{
			Type:       "workflow.pr_check_failed",
			AppID:      app.ID,
			App:        app.Name,
			Repo:       app.Owner + "/" + app.Repo,
			Status:     "completed",
			Conclusion: conclusion,
			URL:        safeGitHubURL(prURL),
			Message:    title + " on PR #" + strconv.FormatInt(prNumber, 10) + " in " + app.Owner + "/" + app.Repo + ".",
		})
	}
	s.recordFrom(ip, store.User{}, "webhook.pr.validate", app.Owner+"/"+app.Repo+"#"+strconv.FormatInt(prNumber, 10), res, summary)
}
