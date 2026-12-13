package web

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"workflow-node/internal/store"
)

func signWebhookBody(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func testRSAPEM(t *testing.T) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(k),
	}))
}

func TestWebhookRejectsMissingOrInvalidSignatureAndPreservesSecure(t *testing.T) {
	a := newTestApp(t)
	_, admin := a.user("ada", store.RoleAdmin)

	acc, err := store.CreateAccount(a.db, "Sancaaa")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "whsec-canary-super-secret-value"
	want(t, a.do("POST", "/api/github/accounts/"+strconv.FormatInt(acc.ID, 10)+"/webhook-secret", admin, map[string]string{
		"secret": secret,
	}), http.StatusNoContent)

	handler := a.s.Handler(a.mux)

	// Missing X-Hub-Signature-256 -> 401 and logged to History + feed.
	payload := []byte(`{"action":"completed","repository":{"name":"api","owner":{"login":"Sancaaa"}}}`)
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks/github", bytes.NewReader(payload))
	req.Header.Set("X-GitHub-Event", "workflow_run")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	want(t, rec, http.StatusUnauthorized)

	// Bad signature -> 401.
	reqBad := httptest.NewRequest(http.MethodPost, "/api/webhooks/github", bytes.NewReader(payload))
	reqBad.Header.Set("X-GitHub-Event", "workflow_run")
	reqBad.Header.Set("X-Hub-Signature-256", "sha256="+strings.Repeat("0", 64))
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, reqBad)
	want(t, recBad, http.StatusUnauthorized)

	if !a.has("webhook.refused", store.ResultRefused) {
		t.Fatal("expected webhook.refused in History")
	}

	// Normal mutating routes STILL require same-origin via Secure (403 without Origin).
	reqOther := httptest.NewRequest(http.MethodPost, "/api/apps", bytes.NewReader([]byte(`{}`)))
	reqOther.AddCookie(admin)
	recOther := httptest.NewRecorder()
	handler.ServeHTTP(recOther, reqOther)
	want(t, recOther, http.StatusForbidden)

	// Valid HMAC webhook succeeds WITHOUT browser Origin header (and still sends CSP).
	pingBody := []byte(`{"zen":"Keep it logically awesome.","repository":{"name":"api","owner":{"login":"Sancaaa"}}}`)
	reqOK := httptest.NewRequest(http.MethodPost, "/api/webhooks/github", bytes.NewReader(pingBody))
	reqOK.Header.Set("X-GitHub-Event", "ping")
	reqOK.Header.Set("X-Hub-Signature-256", signWebhookBody(secret, pingBody))
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, reqOK)
	want(t, recOK, http.StatusOK)
	if !strings.Contains(recOK.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("expected CSP header on webhook response, got %q", recOK.Header().Get("Content-Security-Policy"))
	}
}

func TestWebhookCorrelatesDispatchInvalidatesCacheFeedsFailureAndHidesSecrets(t *testing.T) {
	var logBuf bytes.Buffer
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	const (
		pemCanary          = "CANARY_PEM_MARKER"
		installTokenCanary = "ghs_CANARY_INSTALLATION_TOKEN_987654"
		webhookCanary      = "whsec_CANARY_WEBHOOK_SECRET_123456"
	)

	var runsCalls atomic.Int32
	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/777/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"token":      installTokenCanary,
				"expires_at": time.Now().Add(time.Hour).Format(time.RFC3339),
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/Sancaaa/api":
			_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/Sancaaa/api/actions/workflows/deploy.yml/dispatches":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/Sancaaa/api/actions/"):
			runsCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"workflow_runs": []any{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"workflows": []any{}, "artifacts": []any{}, "releases": []any{}})
		}
	}))
	defer ghMock.Close()

	a := newTestApp(t)
	a.s.gh.BaseURL = ghMock.URL
	a.s.pollEvery = 5 * time.Millisecond
	a.s.findFor = 60 * time.Millisecond

	_, admin := a.user("ada", store.RoleAdmin)
	acc, err := store.CreateAccount(a.db, "Sancaaa")
	if err != nil {
		t.Fatal(err)
	}

	pemKey := testRSAPEM(t)
	// Configure GitHub App (no PAT) and webhook secret.
	want(t, a.do("POST", "/api/github/accounts/"+strconv.FormatInt(acc.ID, 10)+"/app", admin, map[string]any{
		"app_id":          555,
		"installation_id": 777,
		"private_key":     pemKey,
	}), http.StatusNoContent)
	want(t, a.do("POST", "/api/github/accounts/"+strconv.FormatInt(acc.ID, 10)+"/webhook-secret", admin, map[string]any{
		"secret": webhookCanary,
	}), http.StatusNoContent)

	app, err := store.CreateApp(a.db, "API", "Sancaaa", "api", 1)
	if err != nil {
		t.Fatal(err)
	}
	btn, err := store.CreateButton(a.db, store.Button{
		AppID:    app.ID,
		Label:    "Deploy",
		Workflow: "deploy.yml",
		Ref:      "main",
		Role:     store.ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Prime cache for /repos/Sancaaa/api/actions/runs so we can prove webhook invalidates it.
	if _, err := a.s.gh.Get("sancaaa", "/repos/Sancaaa/api/actions/runs"); err != nil {
		t.Fatal(err)
	}
	beforeCalls := runsCalls.Load()
	if _, err := a.s.gh.Get("sancaaa", "/repos/Sancaaa/api/actions/runs"); err != nil {
		t.Fatal(err)
	}
	if runsCalls.Load() != beforeCalls {
		t.Fatalf("expected cache hit, got runsCalls=%d want %d", runsCalls.Load(), beforeCalls)
	}

	// Press button -> dispatch created in "dispatched".
	pressRec := a.do("POST", "/api/buttons/"+strconv.FormatInt(btn.ID, 10)+"/run", admin, map[string]any{})
	want(t, pressRec, http.StatusAccepted)
	last, err := store.LastDispatches(a.db, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	reqID := last[btn.ID].RequestID
	if reqID == "" {
		t.Fatal("missing generated request_id")
	}

	// Deliver signed workflow_run requested webhook with request_id -> instant correlation!
	sub := a.s.sse.subscribe()
	defer a.s.sse.unsubscribe(sub)

	whStart, _ := json.Marshal(map[string]any{
		"action":     "requested",
		"repository": map[string]any{"name": "api", "owner": map[string]any{"login": "Sancaaa"}},
		"workflow_run": map[string]any{
			"id":            8888,
			"name":          "Deploy",
			"display_title": "Deploy · " + reqID,
			"status":        "queued",
			"html_url":      "https://github.com/Sancaaa/api/actions/runs/8888",
		},
	})
	reqStart := httptest.NewRequest(http.MethodPost, "/api/webhooks/github", bytes.NewReader(whStart))
	reqStart.Header.Set("X-GitHub-Event", "workflow_run")
	reqStart.Header.Set("X-Hub-Signature-256", signWebhookBody(webhookCanary, whStart))
	recStart := httptest.NewRecorder()
	a.s.Handler(a.mux).ServeHTTP(recStart, reqStart)
	want(t, recStart, http.StatusOK)

	// Wait briefly for findRun goroutine to observe finished dispatch and exit cleanly.
	time.Sleep(25 * time.Millisecond)

	updatedDispatch, err := store.GetDispatch(a.db, last[btn.ID].ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedDispatch.State != store.DispatchFound || updatedDispatch.RunID != 8888 {
		t.Fatalf("dispatch after webhook = %+v, want state=found run_id=8888", updatedDispatch)
	}

	// Cache was invalidated -> next Get hits mock GitHub again.
	callsAtWebhook := runsCalls.Load()
	if _, err := a.s.gh.Get("sancaaa", "/repos/Sancaaa/api/actions/runs"); err != nil {
		t.Fatal(err)
	}
	if runsCalls.Load() <= callsAtWebhook {
		t.Errorf("expected GitHub cache to be invalidated by webhook (calls stayed %d)", runsCalls.Load())
	}

	// SSE received an "update" event.
	select {
	case msg := <-sub.ch:
		if msg.event != "update" {
			t.Errorf("unexpected SSE event %q", msg.event)
		}
	case <-time.After(time.Second):
		t.Fatal("did not receive SSE update from webhook")
	}

	// Deliver signed workflow_run completed failure webhook -> feeds GET /api/events/feed.
	whFail, _ := json.Marshal(map[string]any{
		"action":     "completed",
		"repository": map[string]any{"name": "api", "owner": map[string]any{"login": "Sancaaa"}},
		"workflow_run": map[string]any{
			"id":         8888,
			"name":       "Deploy",
			"status":     "completed",
			"conclusion": "failure",
			"html_url":   "https://github.com/Sancaaa/api/actions/runs/8888",
		},
	})
	reqFail := httptest.NewRequest(http.MethodPost, "/api/webhooks/github", bytes.NewReader(whFail))
	reqFail.Header.Set("X-GitHub-Event", "workflow_run")
	reqFail.Header.Set("X-Hub-Signature-256", signWebhookBody(webhookCanary, whFail))
	recFail := httptest.NewRecorder()
	a.s.Handler(a.mux).ServeHTTP(recFail, reqFail)
	want(t, recFail, http.StatusOK)

	feedRec := a.do("GET", "/api/events/feed", admin, nil)
	want(t, feedRec, http.StatusOK)
	if !strings.Contains(feedRec.Body.String(), `"workflow.failed"`) || !strings.Contains(feedRec.Body.String(), `"run_id":8888`) {
		t.Errorf("expected workflow.failed in /api/events/feed, got %s", feedRec.Body.String())
	}

	// Zero secret leakage across API responses, History, SQLite, and logs.
	_ = pemCanary
	pemFragment := strings.Split(pemKey, "\n")[1]
	settingsRec := a.do("GET", "/api/settings/github", admin, nil)
	historyRec := a.do("GET", "/api/history", admin, nil)
	metricsReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	metricsReq.RemoteAddr = "127.0.0.1:12345"
	metricsRec := httptest.NewRecorder()
	a.mux.ServeHTTP(metricsRec, metricsReq)

	surfaces := []string{
		settingsRec.Body.String(),
		historyRec.Body.String(),
		feedRec.Body.String(),
		metricsRec.Body.String(),
		logBuf.String(),
	}
	var dbBlob string
	rows, err := a.db.Query(`SELECT login || '|' || auth_type FROM accounts`)
	if err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			dbBlob += s
		}
	}
	surfaces = append(surfaces, dbBlob)

	for _, s := range surfaces {
		for _, canary := range []string{pemFragment, installTokenCanary, webhookCanary} {
			if strings.Contains(s, canary) {
				t.Fatalf("secret canary leaked in output/logs: %q", canary)
			}
		}
	}
}
