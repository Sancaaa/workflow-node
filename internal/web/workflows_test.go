package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"workflow-node/internal/store"
	"workflow-node/internal/workflow"
)

func validCanvasIR() workflow.WorkflowIR {
	return workflow.WorkflowIR{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          "CI",
		ButtonReady:   true,
		Permissions:   map[string]string{},
		On: workflow.TriggerIR{
			Push: &workflow.BranchTriggerIR{Branches: []string{"main"}},
		},
		Jobs: []workflow.JobIR{
			{
				ID:          "build",
				Name:        "Build",
				Kind:        workflow.JobKindSteps,
				RunsOn:      "ubuntu-latest",
				Permissions: map[string]string{"contents": "read"},
				Steps: []workflow.StepIR{
					{Name: "Checkout", Uses: "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683"},
					{Name: "Test", Run: "go test ./..."},
				},
			},
		},
	}
}

func TestWorkflowCompilePRReadinessDriftAndBootstrapCodeowners(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	protected := false
	codeownersContent := ""
	existingCI := ""
	branchesCreated := []string{}
	committedFiles := map[string]string{}
	openedPRs := []map[string]string{}

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api":
			_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/branches/main/protection":
			if !protected {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"required_pull_request_reviews": map[string]int{"required_approving_review_count": 1},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/rules/branches/main":
			_ = json.NewEncoder(w).Encode([]any{})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/contents/.github/workflows":
			if existingCI == "" {
				_ = json.NewEncoder(w).Encode([]any{})
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]string{{"name": "ci.yml", "type": "file"}})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/contents/.github/CODEOWNERS":
			if codeownersContent == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"type":     "file",
				"encoding": "base64",
				"content":  base64.StdEncoding.EncodeToString([]byte(codeownersContent)),
				"sha":      "co-sha-1",
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/Sancaaa/api/contents/"):
			ref := r.URL.Query().Get("ref")
			path := strings.TrimPrefix(r.URL.Path, "/repos/Sancaaa/api/contents/")
			if ref == "main" && path == ".github/workflows/ci.yml" && existingCI != "" {
				_ = json.NewEncoder(w).Encode(map[string]string{
					"type":     "file",
					"encoding": "base64",
					"content":  base64.StdEncoding.EncodeToString([]byte(existingCI)),
					"sha":      "ci-sha-1",
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/git/ref/heads/main":
			_ = json.NewEncoder(w).Encode(map[string]any{"object": map[string]string{"sha": "base-sha-123"}})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/Sancaaa/api/git/refs":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			branchesCreated = append(branchesCreated, body["ref"])
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/repos/Sancaaa/api/contents/"):
			path := strings.TrimPrefix(r.URL.Path, "/repos/Sancaaa/api/contents/")
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["branch"] == "main" {
				t.Fatalf("FORBIDDEN direct push to main on %s", path)
			}
			raw, _ := base64.StdEncoding.DecodeString(body["content"])
			committedFiles[body["branch"]+":"+path] = string(raw)
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/Sancaaa/api/pulls":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			openedPRs = append(openedPRs, body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":   len(openedPRs),
				"html_url": "https://github.com/Sancaaa/api/pull/" + strconv.Itoa(len(openedPRs)),
				"title":    body["title"],
			})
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
	app, _ := store.CreateApp(a.db, "API", "Sancaaa", "api", 1)
	base := "/api/apps/" + strconv.FormatInt(app.ID, 10) + "/workflows"

	// 1. Unpinned action tag blocked by compiler/linter before PR creation (422).
	badIR := validCanvasIR()
	badIR.Jobs[0].Steps[0].Uses = "actions/checkout@v4"
	want(t, a.do("POST", base+"/pr", admin, map[string]any{
		"file": "ci.yml", "ir": badIR,
	}), http.StatusUnprocessableEntity)

	// 2. Non-maintainer operator gets 403 saving/opening PRs.
	goodIR := validCanvasIR()
	want(t, a.do("POST", base+"/save", operator, map[string]any{
		"file": "ci.yml", "ir": goodIR,
	}), http.StatusForbidden)

	// 3. Compile & Save valid IR succeeds.
	want(t, a.do("POST", base+"/compile", admin, map[string]any{
		"file": "ci.yml", "ir": goodIR,
	}), http.StatusOK)
	want(t, a.do("POST", base+"/save", admin, map[string]any{
		"file": "ci.yml", "ir": goodIR,
	}), http.StatusOK)

	// 4. Missing Branch Protection / CODEOWNERS returns 409 requiring admin confirmation.
	warnRec := a.do("POST", base+"/pr", admin, map[string]any{
		"file": "ci.yml", "ir": goodIR,
	})
	want(t, warnRec, http.StatusConflict)
	if !strings.Contains(warnRec.Body.String(), "CODEOWNERS") {
		t.Fatalf("expected CODEOWNERS readiness warning, got %s", warnRec.Body.String())
	}

	// 5. Bootstrap Guardrails PR opens a PR for .github/CODEOWNERS.
	bootRec := a.do("POST", base+"/bootstrap-guardrails", admin, map[string]any{})
	want(t, bootRec, http.StatusCreated)

	// 6. Opening PR WITH confirm_guardrails_override: true logs History and opens workflow PR.
	prRec := a.do("POST", base+"/pr", admin, map[string]any{
		"file":                        "ci.yml",
		"ir":                          goodIR,
		"confirm_guardrails_override": true,
	})
	want(t, prRec, http.StatusCreated)
	if !a.has("workflow.pr.guardrail_override", store.ResultOK) || !a.has("workflow.pr.open", store.ResultOK) {
		t.Fatal("expected guardrail override and PR open entries in History")
	}

	// Verify both YAML and IR JSON were committed on a workflow-node/* branch (never main).
	mu.Lock()
	hasYAML, hasIR := false, false
	for k := range committedFiles {
		if strings.HasPrefix(k, "workflow-node/ci-") && strings.HasSuffix(k, ":.github/workflows/ci.yml") {
			hasYAML = true
		}
		if strings.HasPrefix(k, "workflow-node/ci-") && strings.HasSuffix(k, ":.workflow-node/ci.yml.ir.json") {
			hasIR = true
		}
	}
	if !hasYAML || !hasIR || len(openedPRs) != 2 || len(branchesCreated) != 2 {
		mu.Unlock()
		t.Fatalf("PR artifacts mismatch: yaml=%v ir=%v prs=%d branches=%d", hasYAML, hasIR, len(openedPRs), len(branchesCreated))
	}
	// Simulate manual drift on GitHub default branch -> blocks PR without overwrite_drift!
	existingCI = "name: Edited Manually\non: [push]\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo drifted\n"
	protected = true
	codeownersContent = "/.github/workflows/ @Sancaaa\n"
	mu.Unlock()

	driftRec := a.do("POST", base+"/pr", admin, map[string]any{
		"file": "ci.yml", "ir": goodIR,
	})
	want(t, driftRec, http.StatusConflict)
	if !strings.Contains(driftRec.Body.String(), "Manual edits detected") || !strings.Contains(driftRec.Body.String(), `"drifted":true`) {
		t.Fatalf("expected manual drift 409 conflict with diff, got %s", driftRec.Body.String())
	}

	// Confirming overwrite_drift: true opens the PR cleanly without guardrail warnings.
	want(t, a.do("POST", base+"/pr", admin, map[string]any{
		"file":            "ci.yml",
		"ir":              goodIR,
		"overwrite_drift": true,
	}), http.StatusCreated)
}
