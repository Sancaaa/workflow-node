package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"workflow-node/internal/github"
	"workflow-node/internal/store"
)

func TestTemplatesListResolvePipelinesSHAAndCustomCRUD(t *testing.T) {
	t.Parallel()
	resolvedSHA := "fedcba9876543210fedcba9876543210fedcba98"
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/Sancaaa/pipelines/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": "v2.4.0"})
		case "/repos/Sancaaa/pipelines/commits/v2.4.0":
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": resolvedSHA})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gh.Close()

	a := newTestApp(t)
	a.s.gh.BaseURL = gh.URL
	_, admin := a.user("ada", store.RoleAdmin)
	_, operator := a.user("otto", store.RoleOperator)

	if _, err := store.CreateAccount(a.db, "Sancaaa"); err != nil {
		t.Fatal(err)
	}
	if err := a.s.gh.SaveToken("Sancaaa", "ghp_test"); err != nil {
		t.Fatal(err)
	}

	// Non-admin cannot access /api/templates.
	want(t, a.do("GET", "/api/templates", operator, nil), http.StatusForbidden)

	// Admin gets resolved pipelines SHA + 7 built-ins.
	rec := a.do("GET", "/api/templates", admin, nil)
	want(t, rec, http.StatusOK)
	var listResp struct {
		PipelinesTag string `json:"pipelines_tag"`
		PipelinesSHA string `json:"pipelines_sha"`
		Templates    []struct {
			Slug             string `json:"slug"`
			BuiltIn          bool   `json:"built_in"`
			UsesPipelinesSHA bool   `json:"uses_pipelines_sha"`
		} `json:"templates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode templates: %v", err)
	}
	if listResp.PipelinesTag != "v2.4.0" || listResp.PipelinesSHA != resolvedSHA {
		t.Fatalf("pipelines resolution = (%q, %q), want (v2.4.0, %s)", listResp.PipelinesTag, listResp.PipelinesSHA, resolvedSHA)
	}
	if len(listResp.Templates) < 7 {
		t.Fatalf("expected >=7 built-in templates, got %d", len(listResp.Templates))
	}

	// Overwriting a built-in slug is refused (409).
	ir := validCanvasIR()
	want(t, a.do("POST", "/api/templates", admin, map[string]any{
		"slug":         "ci-go",
		"name":         "Hack",
		"default_file": "ci.yml",
		"ir":           ir,
	}), http.StatusConflict)

	// Saving a custom template succeeds and shows up in list, then deletes cleanly.
	want(t, a.do("POST", "/api/templates", admin, map[string]any{
		"slug":         "team-custom-go",
		"name":         "Team Custom Go",
		"description":  "Internal team CI",
		"default_file": "team-ci.yml",
		"ir":           ir,
	}), http.StatusOK)

	want(t, a.do("POST", "/api/templates/ci-go/delete", admin, map[string]any{}), http.StatusBadRequest)
	want(t, a.do("POST", "/api/templates/team-custom-go/delete", admin, map[string]any{}), http.StatusNoContent)
}

func TestBulkPRApplyTemplateAndBumpSHAPin(t *testing.T) {
	t.Parallel()
	resolvedSHA := "abcdef0123456789abcdef0123456789abcdef01"
	bumpedSHA := "9999999999999999999999999999999999999999"

	var mu sync.Mutex
	prsByRepo := map[string][]map[string]string{}

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		switch r.URL.Path {
		case "/repos/Sancaaa/pipelines/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": "v2.5.0"})
			return
		case "/repos/Sancaaa/pipelines/commits/v2.5.0":
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": resolvedSHA})
			return
		}

		for _, repo := range []string{"api", "web"} {
			prefix := "/repos/Sancaaa/" + repo
			if !strings.HasPrefix(r.URL.Path, prefix) {
				continue
			}
			rest := strings.TrimPrefix(r.URL.Path, prefix)
			switch {
			case r.Method == http.MethodGet && rest == "":
				_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
			case r.Method == http.MethodGet && rest == "/branches/main/protection":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"required_pull_request_reviews": map[string]int{"required_approving_review_count": 1},
				})
			case r.Method == http.MethodGet && rest == "/rules/branches/main":
				_ = json.NewEncoder(w).Encode([]any{})
			case r.Method == http.MethodGet && rest == "/contents/.github/CODEOWNERS":
				_ = json.NewEncoder(w).Encode(map[string]string{
					"type":     "file",
					"encoding": "base64",
					"content":  base64.StdEncoding.EncodeToString([]byte("/.github/workflows/ @Sancaaa/devops\n")),
					"sha":      "co-sha",
				})
			case r.Method == http.MethodGet && strings.HasPrefix(rest, "/contents/"):
				w.WriteHeader(http.StatusNotFound)
			case r.Method == http.MethodGet && rest == "/git/ref/heads/main":
				_ = json.NewEncoder(w).Encode(map[string]any{"object": map[string]string{"sha": "base-sha"}})
			case r.Method == http.MethodPost && rest == "/git/refs":
				w.WriteHeader(http.StatusCreated)
			case r.Method == http.MethodPut && strings.HasPrefix(rest, "/contents/"):
				w.WriteHeader(http.StatusCreated)
			case r.Method == http.MethodPost && rest == "/pulls":
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				prsByRepo[repo] = append(prsByRepo[repo], body)
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"number":   len(prsByRepo[repo]),
					"html_url": "https://github.com/Sancaaa/" + repo + "/pull/" + strconv.Itoa(len(prsByRepo[repo])),
					"title":    body["title"],
				})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer gh.Close()

	a := newTestApp(t)
	a.s.gh.BaseURL = gh.URL
	_, admin := a.user("ada", store.RoleAdmin)

	if _, err := store.CreateAccount(a.db, "Sancaaa"); err != nil {
		t.Fatal(err)
	}
	if err := a.s.gh.SaveToken("Sancaaa", "ghp_test"); err != nil {
		t.Fatal(err)
	}
	appAPI, _ := store.CreateApp(a.db, "API", "Sancaaa", "api", 1)
	appWeb, _ := store.CreateApp(a.db, "Web", "Sancaaa", "web", 2)

	// 1. Preview pipelines-security across both apps.
	prevRec := a.do("POST", "/api/templates/bulk-preview", admin, map[string]any{
		"mode":    "template",
		"slug":    "pipelines-security",
		"file":    "security.yml",
		"app_ids": []int64{appAPI.ID, appWeb.ID},
	})
	want(t, prevRec, http.StatusOK)
	var prevResp struct {
		PipelinesSHA string `json:"pipelines_sha"`
		Previews     []struct {
			AppID int64  `json:"app_id"`
			Diff  string `json:"diff"`
			Error string `json:"error"`
		} `json:"previews"`
	}
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prevResp); err != nil {
		t.Fatalf("decode bulk preview: %v", err)
	}
	if prevResp.PipelinesSHA != resolvedSHA || len(prevResp.Previews) != 2 {
		t.Fatalf("unexpected bulk preview: sha=%q count=%d", prevResp.PipelinesSHA, len(prevResp.Previews))
	}
	for _, p := range prevResp.Previews {
		if p.Error != "" || !strings.Contains(p.Diff, "Sancaaa/pipelines/.github/workflows/security.yml@"+resolvedSHA) {
			t.Fatalf("preview %+v missing resolved pipelines caller diff", p)
		}
	}

	// 2. Apply template across both apps -> opens 2 independent PRs.
	applyRec := a.do("POST", "/api/templates/bulk-apply", admin, map[string]any{
		"mode":    "template",
		"slug":    "pipelines-security",
		"file":    "security.yml",
		"app_ids": []int64{appAPI.ID, appWeb.ID},
	})
	want(t, applyRec, http.StatusOK)
	var applyResp struct {
		Opened  int `json:"opened"`
		Results []struct {
			OK bool `json:"ok"`
		} `json:"results"`
	}
	if err := json.Unmarshal(applyRec.Body.Bytes(), &applyResp); err != nil {
		t.Fatalf("decode bulk apply: %v", err)
	}
	if applyResp.Opened != 2 || len(prsByRepo["api"]) != 1 || len(prsByRepo["web"]) != 1 {
		t.Fatalf("expected 1 PR per repo (2 total), got opened=%d api=%d web=%d", applyResp.Opened, len(prsByRepo["api"]), len(prsByRepo["web"]))
	}

	// 3. Bump Sancaaa/pipelines SHA pin across managed workflow IRs -> opens 2 new PRs.
	bumpRec := a.do("POST", "/api/templates/bulk-apply", admin, map[string]any{
		"mode":         "bump_pin",
		"match_prefix": "Sancaaa/pipelines/.github/workflows/security.yml@",
		"new_uses":     "Sancaaa/pipelines/.github/workflows/security.yml@" + bumpedSHA,
		"app_ids":      []int64{appAPI.ID, appWeb.ID},
	})
	want(t, bumpRec, http.StatusOK)
	if len(prsByRepo["api"]) != 2 || len(prsByRepo["web"]) != 2 {
		t.Fatalf("expected bump_pin PR on both repos, got api=%d web=%d", len(prsByRepo["api"]), len(prsByRepo["web"]))
	}
}

func TestWebhookPullRequestCheckRunValidator(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	badWorkflowYAML := "name: CI\non: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    permissions:\n      contents: read\n    steps:\n      - uses: actions/checkout@v4\n      - run: echo \"${{ github.event.issue.title }}\"\n"
	goodWorkflowYAML := "name: CI\non: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    permissions:\n      contents: read\n    steps:\n      - uses: actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683\n      - run: go test ./...\n"

	currentYAML := badWorkflowYAML
	var checkRuns []struct {
		Name       string                `json:"name"`
		HeadSHA    string                `json:"head_sha"`
		Status     string                `json:"status"`
		Conclusion string                `json:"conclusion"`
		Output     github.CheckRunOutput `json:"output"`
	}

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/pulls/7/files":
			_ = json.NewEncoder(w).Encode([]github.PRFile{
				{Filename: ".github/workflows/ci.yml", Status: "modified"},
				{Filename: "README.md", Status: "modified"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/contents/.github/workflows/ci.yml":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"type":     "file",
				"encoding": "base64",
				"content":  base64.StdEncoding.EncodeToString([]byte(currentYAML)),
				"sha":      "wf-sha",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/Sancaaa/api/check-runs":
			var body struct {
				Name       string                `json:"name"`
				HeadSHA    string                `json:"head_sha"`
				Status     string                `json:"status"`
				Conclusion string                `json:"conclusion"`
				Output     github.CheckRunOutput `json:"output"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			checkRuns = append(checkRuns, body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": len(checkRuns)})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gh.Close()

	a := newTestApp(t)
	a.s.gh.BaseURL = gh.URL
	_, admin := a.user("ada", store.RoleAdmin)

	acc, err := store.CreateAccount(a.db, "Sancaaa")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.s.gh.SaveToken("Sancaaa", "ghp_test"); err != nil {
		t.Fatal(err)
	}
	const secret = "whsec-pr-validator-test"
	want(t, a.do("POST", "/api/github/accounts/"+strconv.FormatInt(acc.ID, 10)+"/webhook-secret", admin, map[string]string{
		"secret": secret,
	}), http.StatusNoContent)
	_, _ = store.CreateApp(a.db, "API", "Sancaaa", "api", 1)

	handler := a.s.Handler(a.mux)

	sendPR := func(action, sha string) {
		body := []byte(`{"action":"` + action + `","repository":{"name":"api","owner":{"login":"Sancaaa"}},"pull_request":{"number":7,"state":"open","html_url":"https://github.com/Sancaaa/api/pull/7","head":{"sha":"` + sha + `","ref":"feat/ci"}}}`)
		req := httptest.NewRequest(http.MethodPost, "/api/webhooks/github", bytes.NewReader(body))
		req.Header.Set("X-GitHub-Event", "pull_request")
		req.Header.Set("X-Hub-Signature-256", signWebhookBody(secret, body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		want(t, rec, http.StatusOK)
	}

	// 1. PR with unpinned @v4 and script injection fails Check Run with annotations & feed alert.
	sendPR("opened", "1111111111111111111111111111111111111111")
	if len(checkRuns) != 1 {
		t.Fatalf("expected 1 check run, got %d", len(checkRuns))
	}
	cr := checkRuns[0]
	if cr.Name != "workflow-node/validate" || cr.Conclusion != "failure" || len(cr.Output.Annotations) < 2 {
		t.Fatalf("expected failure workflow-node/validate with >=2 annotations, got %+v", cr)
	}

	feedRec := a.do("GET", "/api/events/feed", admin, nil)
	want(t, feedRec, http.StatusOK)
	if !strings.Contains(feedRec.Body.String(), "workflow.pr_check_failed") {
		t.Fatalf("expected workflow.pr_check_failed in feed, got %s", feedRec.Body.String())
	}

	// 2. Fixed PR synchronize passes Check Run.
	mu.Lock()
	currentYAML = goodWorkflowYAML
	mu.Unlock()
	sendPR("synchronize", "2222222222222222222222222222222222222222")
	if len(checkRuns) != 2 || checkRuns[1].Conclusion != "success" {
		t.Fatalf("expected 2nd check run with conclusion=success, got %+v", checkRuns)
	}
}
