package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"workflow-node/internal/store"
)

func setupTwoAppsWithMockGH(t *testing.T) (a *testApp, admin, otto, vera *http.Cookie, ottoUser, veraUser store.User, appA, appB store.App) {
	t.Helper()
	a = newTestApp(t)
	a.s.pollEvery = 5 * time.Millisecond
	a.s.findFor = 15 * time.Millisecond

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dispatches"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/"):
			if strings.Contains(r.URL.Path, "/actions/runs") {
				_ = json.NewEncoder(w).Encode(map[string]any{"workflow_runs": []any{}})
				return
			}
			if strings.Contains(r.URL.Path, "/actions/workflows") {
				_ = json.NewEncoder(w).Encode(map[string]any{"workflows": []any{}})
				return
			}
			if strings.Contains(r.URL.Path, "/actions/artifacts") {
				_ = json.NewEncoder(w).Encode(map[string]any{"artifacts": []any{}})
				return
			}
			if strings.Contains(r.URL.Path, "/releases") {
				_ = json.NewEncoder(w).Encode([]any{})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(gh.Close)
	a.s.gh.BaseURL = gh.URL

	_, admin = a.user("ada", store.RoleAdmin)
	ottoUser, otto = a.user("otto", store.RoleOperator)
	veraUser, vera = a.user("vera", store.RoleViewer)

	if _, err := store.CreateAccount(a.db, "Sancaaa"); err != nil {
		t.Fatal(err)
	}
	if err := a.s.gh.SaveToken("Sancaaa", "ghp_fake_token_for_rbac_tests"); err != nil {
		t.Fatal(err)
	}

	var err error
	appA, err = store.CreateApp(a.db, "AppA", "Sancaaa", "app-a", 1)
	if err != nil {
		t.Fatal(err)
	}
	appB, err = store.CreateApp(a.db, "AppB", "Sancaaa", "app-b", 2)
	if err != nil {
		t.Fatal(err)
	}
	return a, admin, otto, vera, ottoUser, veraUser, appA, appB
}

func TestScopedRBACOperatorAppAndEnvEnforcement(t *testing.T) {
	t.Parallel()
	a, admin, otto, _, ottoUser, _, appA, appB := setupTwoAppsWithMockGH(t)

	btnAStaging, err := store.CreateButton(a.db, store.Button{
		AppID: appA.ID, Label: "Deploy A Staging", Workflow: "deploy.yml", Ref: "main",
		EnvScope: store.EnvStaging, Role: store.ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	btnAProd, err := store.CreateButton(a.db, store.Button{
		AppID: appA.ID, Label: "Deploy A Prod", Workflow: "deploy.yml", Ref: "main",
		EnvScope: store.EnvProduction, Role: store.ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	btnBStaging, err := store.CreateButton(a.db, store.Button{
		AppID: appB.ID, Label: "Deploy B Staging", Workflow: "deploy.yml", Ref: "main",
		EnvScope: store.EnvStaging, Role: store.ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Scope otto strictly to App A staging operator.
	want(t, a.do("POST", "/api/rbac/roles", admin, map[string]any{
		"user_id":   ottoUser.ID,
		"app_id":    appA.ID,
		"env_scope": store.ScopeStaging,
		"role":      store.AppRoleOperator,
	}), http.StatusOK)

	// Overview hides App B from otto.
	appsRec := a.do("GET", "/api/apps", otto, nil)
	want(t, appsRec, http.StatusOK)
	if !strings.Contains(appsRec.Body.String(), `"AppA"`) || strings.Contains(appsRec.Body.String(), `"AppB"`) {
		t.Fatalf("scoped Overview visibility mismatch: %s", appsRec.Body.String())
	}

	// App B read endpoints return 403 for otto.
	want(t, a.do("GET", "/api/apps/"+strconv.FormatInt(appB.ID, 10)+"/runs", otto, nil), http.StatusForbidden)
	want(t, a.do("GET", "/api/apps/"+strconv.FormatInt(appB.ID, 10)+"/versions", otto, nil), http.StatusForbidden)
	want(t, a.do("GET", "/api/apps/"+strconv.FormatInt(appB.ID, 10)+"/assets/1/download", otto, nil), http.StatusForbidden)

	// Pressing App B button returns 403.
	want(t, a.do("POST", "/api/buttons/"+strconv.FormatInt(btnBStaging.ID, 10)+"/run", otto, map[string]any{}), http.StatusForbidden)

	// Pressing App A production button returns 403.
	want(t, a.do("POST", "/api/buttons/"+strconv.FormatInt(btnAProd.ID, 10)+"/run", otto, map[string]any{}), http.StatusForbidden)

	// Pressing App A staging button succeeds (202).
	want(t, a.do("POST", "/api/buttons/"+strconv.FormatInt(btnAStaging.ID, 10)+"/run", otto, map[string]any{}), http.StatusAccepted)
	time.Sleep(25 * time.Millisecond)

	// Non-admin cannot view or mutate RBAC table.
	want(t, a.do("GET", "/api/rbac", otto, nil), http.StatusForbidden)

	// Restoring global fallback restores App B visibility.
	want(t, a.do("POST", "/api/rbac/users/"+strconv.FormatInt(ottoUser.ID, 10)+"/reset-global", admin, map[string]any{}), http.StatusNoContent)
	appsAfter := a.do("GET", "/api/apps", otto, nil)
	want(t, appsAfter, http.StatusOK)
	if !strings.Contains(appsAfter.Body.String(), `"AppB"`) {
		t.Fatalf("expected AppB after reset-global: %s", appsAfter.Body.String())
	}
}

func TestMaintainerRoleScopedPerApp(t *testing.T) {
	t.Parallel()
	a, admin, _, vera, _, veraUser, appA, appB := setupTwoAppsWithMockGH(t)

	// Grant vera maintainer role on App A only.
	want(t, a.do("POST", "/api/rbac/roles", admin, map[string]any{
		"user_id":   veraUser.ID,
		"app_id":    appA.ID,
		"env_scope": store.ScopeAll,
		"role":      store.AppRoleMaintainer,
	}), http.StatusOK)

	// Maintainer can create a button on App A and rename App A, but gets 403 on App B and global freeze.
	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(appA.ID, 10)+"/buttons", vera, map[string]any{
		"label": "Build A", "workflow": "ci.yml", "ref": "main", "role": "operator",
	}), http.StatusCreated)
	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(appA.ID, 10), vera, map[string]any{
		"name": "AppA Updated",
	}), http.StatusNoContent)

	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(appB.ID, 10)+"/buttons", vera, map[string]any{
		"label": "Build B", "workflow": "ci.yml", "ref": "main", "role": "operator",
	}), http.StatusForbidden)
	want(t, a.do("POST", "/api/apps/"+strconv.FormatInt(appB.ID, 10), vera, map[string]any{
		"name": "Hack B",
	}), http.StatusForbidden)
	want(t, a.do("POST", "/api/settings/freeze", vera, map[string]any{
		"enabled": true, "reason": "Unauthorized freeze",
	}), http.StatusForbidden)
}

func TestGlobalDeploymentFreezeBlocksProductionUntilAdminOverride(t *testing.T) {
	t.Parallel()
	a, admin, otto, _, _, _, appA, _ := setupTwoAppsWithMockGH(t)

	btnStaging, err := store.CreateButton(a.db, store.Button{
		AppID: appA.ID, Label: "Deploy Staging", Workflow: "deploy.yml", Ref: "main",
		EnvScope: store.EnvStaging, Role: store.ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	btnProd, err := store.CreateButton(a.db, store.Button{
		AppID: appA.ID, Label: "Deploy Production", Workflow: "deploy.yml", Ref: "main",
		EnvScope: store.EnvProduction, Role: store.ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Non-admin cannot toggle freeze.
	want(t, a.do("POST", "/api/settings/freeze", otto, map[string]any{
		"enabled": true, "reason": "No permissions",
	}), http.StatusForbidden)

	// Reason must be valid when enabling freeze.
	want(t, a.do("POST", "/api/settings/freeze", admin, map[string]any{
		"enabled": true, "reason": "x",
	}), http.StatusBadRequest)

	// Enable Global Deployment Freeze.
	want(t, a.do("POST", "/api/settings/freeze", admin, map[string]any{
		"enabled": true, "reason": "Friday change freeze — Incident #42",
	}), http.StatusOK)

	// Staging deploy is NOT blocked by freeze.
	want(t, a.do("POST", "/api/buttons/"+strconv.FormatInt(btnStaging.ID, 10)+"/run", otto, map[string]any{}), http.StatusAccepted)
	time.Sleep(25 * time.Millisecond)

	// Production deploy IS blocked with 409 Conflict and freeze metadata.
	refused := a.do("POST", "/api/buttons/"+strconv.FormatInt(btnProd.ID, 10)+"/run", otto, map[string]any{})
	want(t, refused, http.StatusConflict)
	if !strings.Contains(refused.Body.String(), "Friday change freeze") || !strings.Contains(refused.Body.String(), `"freeze":true`) {
		t.Fatalf("unexpected freeze refusal payload: %s", refused.Body.String())
	}

	// Operator cannot break-glass override freeze.
	want(t, a.do("POST", "/api/buttons/"+strconv.FormatInt(btnProd.ID, 10)+"/run", otto, map[string]any{
		"override_reason": "Operator trying to bypass global freeze",
	}), http.StatusForbidden)

	// Admin CAN break-glass override with a 10..500 char reason; recorded in History & event feed.
	want(t, a.do("POST", "/api/buttons/"+strconv.FormatInt(btnProd.ID, 10)+"/run", admin, map[string]any{
		"override_reason": "Emergency production hotfix approved by incident commander",
	}), http.StatusAccepted)
	time.Sleep(25 * time.Millisecond)

	if !a.has("button.gate.override", store.ResultOK) {
		t.Fatal("expected button.gate.override in History")
	}
	feed := a.do("GET", "/api/events/feed", admin, nil)
	want(t, feed, http.StatusOK)
	if !strings.Contains(feed.Body.String(), `"app.freeze"`) || !strings.Contains(feed.Body.String(), `"button.gate.override"`) {
		t.Fatalf("expected freeze and override events in feed, got: %s", feed.Body.String())
	}

	// Lift freeze -> normal production press succeeds without override.
	want(t, a.do("POST", "/api/settings/freeze", admin, map[string]any{
		"enabled": false,
	}), http.StatusOK)
	want(t, a.do("POST", "/api/buttons/"+strconv.FormatInt(btnProd.ID, 10)+"/run", otto, map[string]any{}), http.StatusAccepted)
	time.Sleep(25 * time.Millisecond)
}
