package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"workflow-node/internal/store"
)

func TestRunCancelRerunAndBoundedFailedLogs(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	canceled := []string{}
	reran := []string{}
	storageAuthLeak := ""

	var bigLog strings.Builder
	for i := 1; i <= 180; i++ {
		if i == 175 {
			bigLog.WriteString("##[error]unit test TestSmoke failed at assert.go:42\n")
		} else {
			fmt.Fprintf(&bigLog, "step output line %d\n", i)
		}
	}

	logStorage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		storageAuthLeak = r.Header.Get("Authorization")
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(bigLog.String()))
	}))
	defer logStorage.Close()

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/repos/Sancaaa/api/actions/runs/55/cancel":
			canceled = append(canceled, "55")
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/Sancaaa/api/actions/runs/55/rerun-failed-jobs":
			reran = append(reran, "55")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/actions/runs/55/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobs": []map[string]any{
					{"id": 901, "name": "test", "conclusion": "failure", "html_url": "https://github.com/Sancaaa/api/runs/901"},
					{"id": 902, "name": "lint", "conclusion": "success", "html_url": "https://github.com/Sancaaa/api/runs/902"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/actions/jobs/901/logs":
			http.Redirect(w, r, logStorage.URL+"/blob/901", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gh.Close()

	a := newTestApp(t)
	a.s.gh.BaseURL = gh.URL
	_, admin := a.user("ada", store.RoleAdmin)
	ottoUser, operator := a.user("otto", store.RoleOperator)
	_, viewer := a.user("vera", store.RoleViewer)

	if _, err := store.CreateAccount(a.db, "Sancaaa"); err != nil {
		t.Fatal(err)
	}
	if err := a.s.gh.SaveToken("Sancaaa", "ghp_test"); err != nil {
		t.Fatal(err)
	}
	app, _ := store.CreateApp(a.db, "API", "Sancaaa", "api", 1)

	// Viewer refused on cancel & rerun-failed.
	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(app.ID, 10)+"/runs/55/cancel", viewer, map[string]any{}), http.StatusForbidden)
	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(app.ID, 10)+"/runs/55/rerun-failed", viewer, map[string]any{}), http.StatusForbidden)

	// Scoped operator without grant on API is refused.
	otherApp, _ := store.CreateApp(a.db, "Other", "Sancaaa", "other", 2)
	if _, err := store.SetUserAppRole(a.db, ottoUser.ID, otherApp.ID, store.ScopeAll, store.AppRoleOperator); err != nil {
		t.Fatal(err)
	}
	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(app.ID, 10)+"/runs/55/cancel", operator, map[string]any{}), http.StatusForbidden)

	// Admin cancels and reruns cleanly.
	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(app.ID, 10)+"/runs/55/cancel", admin, map[string]any{}), http.StatusAccepted)
	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(app.ID, 10)+"/runs/55/rerun-failed", admin, map[string]any{}), http.StatusAccepted)
	if len(canceled) != 1 || len(reran) != 1 {
		t.Fatalf("expected cancel & rerun hits on GitHub, got canceled=%v reran=%v", canceled, reran)
	}

	// Failed logs endpoint tails to 150 lines, flags ##[error], and never leaks auth header on redirect.
	logRec := a.do("GET", "/api/apps/"+strconv.FormatInt(app.ID, 10)+"/runs/55/logs", admin, nil)
	want(t, logRec, http.StatusOK)
	var logResp struct {
		Jobs []struct {
			JobName   string `json:"job_name"`
			Truncated bool   `json:"truncated"`
			Lines     []struct {
				Number int    `json:"number"`
				Text   string `json:"text"`
				Error  bool   `json:"error"`
			} `json:"lines"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(logRec.Body.Bytes(), &logResp); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	if len(logResp.Jobs) != 1 || !logResp.Jobs[0].Truncated || len(logResp.Jobs[0].Lines) != 150 {
		t.Fatalf("unexpected log tail: %+v", logResp)
	}
	sawErrLine := false
	for _, ln := range logResp.Jobs[0].Lines {
		if strings.Contains(ln.Text, "##[error]") && ln.Error {
			sawErrLine = true
		}
	}
	if !sawErrLine {
		t.Fatalf("expected ##[error] line flagged with error:true")
	}
	if storageAuthLeak != "" {
		t.Fatalf("Authorization header leaked to redirected log storage: %q", storageAuthLeak)
	}
}

func TestFailureInboxAndBulkRerunAcrossRepos(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	reran := map[string]bool{}

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/actions/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"workflow_runs": []map[string]any{
					{"id": 101, "name": "CI", "status": "completed", "conclusion": "failure", "run_attempt": 1, "head_branch": "main", "updated_at": "2026-12-13T10:00:00Z"},
					{"id": 102, "name": "CI", "status": "completed", "conclusion": "success", "run_attempt": 1, "head_branch": "main", "updated_at": "2026-12-13T11:00:00Z"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/web/actions/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"workflow_runs": []map[string]any{
					{"id": 201, "name": "Build", "status": "completed", "conclusion": "timed_out", "run_attempt": 1, "head_branch": "main", "updated_at": "2026-12-13T12:00:00Z"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			_ = json.NewEncoder(w).Encode(map[string]any{"jobs": []any{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rerun-failed-jobs"):
			reran[r.URL.Path] = true
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gh.Close()

	a := newTestApp(t)
	a.s.gh.BaseURL = gh.URL
	_, admin := a.user("ada", store.RoleAdmin)

	if _, err := store.CreateAccount(a.db, "Sancaaa"); err != nil {
		t.Fatal(err)
	}
	_ = a.s.gh.SaveToken("Sancaaa", "ghp_test")
	appAPI, _ := store.CreateApp(a.db, "API", "Sancaaa", "api", 1)
	appWeb, _ := store.CreateApp(a.db, "Web", "Sancaaa", "web", 2)

	rec := a.do("GET", "/api/inbox/failures", admin, nil)
	want(t, rec, http.StatusOK)
	var inboxResp struct {
		Failures []struct {
			AppID int64 `json:"app_id"`
			ID    int64 `json:"id"`
		} `json:"failures"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &inboxResp); err != nil {
		t.Fatalf("decode inbox: %v", err)
	}
	if len(inboxResp.Failures) != 2 || inboxResp.Failures[0].ID != 201 || inboxResp.Failures[1].ID != 101 {
		t.Fatalf("expected 2 newest-first failures [201, 101], got %+v", inboxResp.Failures)
	}

	filtered := a.do("GET", "/api/inbox/failures?app_id="+strconv.FormatInt(appAPI.ID, 10), admin, nil)
	want(t, filtered, http.StatusOK)
	var fResp struct {
		Failures []struct {
			ID int64 `json:"id"`
		} `json:"failures"`
	}
	_ = json.Unmarshal(filtered.Body.Bytes(), &fResp)
	if len(fResp.Failures) != 1 || fResp.Failures[0].ID != 101 {
		t.Fatalf("expected filtered run 101, got %+v", fResp.Failures)
	}

	bulkRec := a.do("POST", "/api/inbox/rerun-failed", admin, map[string]any{
		"items": []map[string]int64{
			{"app_id": appAPI.ID, "run_id": 101},
			{"app_id": appWeb.ID, "run_id": 201},
		},
	})
	want(t, bulkRec, http.StatusOK)
	if len(reran) != 2 {
		t.Fatalf("expected 2 rerun calls, got %v", reran)
	}
}

func TestEnvMatrixCommitsAheadAndQuickRollback(t *testing.T) {
	t.Parallel()
	prodSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var mu sync.Mutex
	dispatched := []map[string]any{}

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api":
			_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/actions/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"workflow_runs": []map[string]any{
					{
						"id":            11,
						"display_title": "deploy production v1.1.0 req1",
						"status":        "completed",
						"conclusion":    "success",
						"head_sha":      prodSHA,
						"created_at":    "2026-12-13T10:00:00Z",
						"html_url":      "https://github.com/Sancaaa/api/actions/runs/11",
					},
					{
						"id":            12,
						"display_title": "deploy staging v1.2.0 req2",
						"status":        "completed",
						"conclusion":    "success",
						"head_sha":      "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
						"created_at":    "2026-12-13T11:00:00Z",
						"html_url":      "https://github.com/Sancaaa/api/actions/runs/12",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tag_name": "v1.2.0", "name": "1.2.0"},
				{"tag_name": "v1.1.0", "name": "1.1.0"},
				{"tag_name": "v1.0.0", "name": "1.0.0"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api/compare/"+prodSHA+"...main":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ahead_by": 4,
				"html_url": "https://github.com/Sancaaa/api/compare/" + prodSHA + "...main",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/Sancaaa/api/actions/workflows/deploy.yml/dispatches":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			dispatched = append(dispatched, body)
			w.WriteHeader(http.StatusNoContent)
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
	_ = a.s.gh.SaveToken("Sancaaa", "ghp_test")
	app, _ := store.CreateApp(a.db, "API", "Sancaaa", "api", 1)
	btn, err := store.CreateButton(a.db, store.Button{
		AppID:         app.ID,
		Label:         "Deploy Prod",
		Workflow:      "deploy.yml",
		Ref:           "main",
		EnvScope:      store.EnvProduction,
		Role:          store.ButtonOperator,
		StrongConfirm: true,
		Inputs: []store.Input{
			{Name: "environment", Value: "production"},
			{Name: "version", Ask: true, Label: "Version", Pattern: `^v[0-9]+\.[0-9]+\.[0-9]+$`},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Matrix computes ahead_by=4 and previous_version=v1.2.0 (newest release != prod v1.1.0).
	matRec := a.do("GET", "/api/matrix", admin, nil)
	want(t, matRec, http.StatusOK)
	var matResp struct {
		Rows []struct {
			AppID           int64  `json:"app_id"`
			AheadOfProd     *int   `json:"ahead_of_prod"`
			PreviousVersion string `json:"previous_version"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(matRec.Body.Bytes(), &matResp); err != nil {
		t.Fatalf("decode matrix: %v", err)
	}
	if len(matResp.Rows) != 1 || matResp.Rows[0].AheadOfProd == nil || *matResp.Rows[0].AheadOfProd != 4 {
		t.Fatalf("expected ahead_of_prod=4, got %+v", matResp.Rows)
	}

	// Missing Strong Confirm -> 400.
	rbURL := "/api/apps/" + strconv.FormatInt(app.ID, 10) + "/rollback"
	want(t, a.do("POST", rbURL, admin, map[string]any{
		"button_id": btn.ID, "version": "v1.0.0", "confirm": "wrong",
	}), http.StatusBadRequest)

	// Active Global Freeze blocks rollback -> 409 for missing override, 403 for operator trying override, 202 for admin break-glass override.
	if err := store.SetFreeze(a.db, true, "Incident freeze", "ada", a.s.now().Unix()); err != nil {
		t.Fatal(err)
	}
	want(t, a.do("POST", rbURL, admin, map[string]any{
		"button_id": btn.ID, "version": "v1.0.0", "confirm": "API",
	}), http.StatusConflict)
	want(t, a.do("POST", rbURL, operator, map[string]any{
		"button_id": btn.ID, "version": "v1.0.0", "confirm": "API", "override_reason": "Emergency rollback needed",
	}), http.StatusForbidden)
	want(t, a.do("POST", rbURL, admin, map[string]any{
		"button_id": btn.ID, "version": "v1.0.0", "confirm": "API", "override_reason": "Incident rollback to v1.0.0",
	}), http.StatusAccepted)
	if len(dispatched) != 1 {
		t.Fatalf("expected 1 rollback dispatch, got %d", len(dispatched))
	}
}

func TestConfigAsCodeYAMLExportAndFreshDBImport(t *testing.T) {
	t.Parallel()
	src := newTestApp(t)
	_, srcAdmin := src.user("ada", store.RoleAdmin)
	srcOtto, _ := src.user("otto", store.RoleOperator)

	if _, err := store.CreateAccount(src.db, "Sancaaa"); err != nil {
		t.Fatal(err)
	}
	const canaryPAT = "ghp_secret_canary_never_export"
	_ = src.s.gh.SaveToken("Sancaaa", canaryPAT)

	app, err := store.CreateApp(src.db, "API", "Sancaaa", "api", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateButton(src.db, store.Button{
		AppID:         app.ID,
		Label:         "Deploy Prod",
		Workflow:      "deploy.yml",
		Ref:           "main",
		EnvScope:      store.EnvProduction,
		Role:          store.ButtonOperator,
		StrongConfirm: true,
		Inputs:        []store.Input{{Name: "version", Ask: true, Label: "Version", Pattern: `^v[0-9.]+$`}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetUserAppRole(src.db, srcOtto.ID, app.ID, store.ScopeStaging, store.AppRoleOperator); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateOpenBaoMapping(src.db, store.OpenBaoMapping{
		Mount: "secret", Path: "apps/api", Key: "api_key", TargetType: store.TargetActions, TargetName: "API_KEY",
	}, []int64{app.ID}); err != nil {
		t.Fatal(err)
	}

	expRec := src.do("GET", "/api/config/export", srcAdmin, nil)
	want(t, expRec, http.StatusOK)
	yamlBody := expRec.Body.String()
	if strings.Contains(yamlBody, canaryPAT) {
		t.Fatalf("exported workflow-node.yaml leaked GitHub PAT secret!")
	}
	if !strings.Contains(yamlBody, "Deploy Prod") || !strings.Contains(yamlBody, "API_KEY") {
		t.Fatalf("exported YAML missing expected config items:\n%s", yamlBody)
	}

	// Import into a brand new fresh DB (with user otto existing).
	dst := newTestApp(t)
	_, dstAdmin := dst.user("ada", store.RoleAdmin)
	dstOtto, _ := dst.user("otto", store.RoleOperator)

	req := httptest.NewRequest(http.MethodPost, "/api/config/import", bytes.NewBufferString(yamlBody))
	req.Header.Set("Content-Type", "application/yaml")
	req.AddCookie(dstAdmin)
	impRec := httptest.NewRecorder()
	dst.mux.ServeHTTP(impRec, req)
	want(t, impRec, http.StatusOK)

	apps, _ := store.ListApps(dst.db)
	if len(apps) != 1 || apps[0].Name != "API" {
		t.Fatalf("imported apps mismatch: %+v", apps)
	}
	btns, _ := store.ListButtons(dst.db, apps[0].ID)
	if len(btns) != 1 || btns[0].Label != "Deploy Prod" || !btns[0].StrongConfirm {
		t.Fatalf("imported buttons mismatch: %+v", btns)
	}
	roles, _ := store.ListUserAppRoles(dst.db)
	if len(roles) != 1 || roles[0].UserID != dstOtto.ID || roles[0].EnvScope != store.ScopeStaging {
		t.Fatalf("imported RBAC roles mismatch: %+v", roles)
	}
	mappings, _ := store.ListOpenBaoMappings(dst.db)
	if len(mappings) != 1 || mappings[0].TargetName != "API_KEY" || len(mappings[0].Targets) != 1 {
		t.Fatalf("imported OpenBao mappings mismatch: %+v", mappings)
	}
}
