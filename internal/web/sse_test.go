package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workflow-node/internal/store"
)

func TestSSEStreamsReadyHeartbeatAndSlowsPolling(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	a.s.ssePingEvery = 20 * time.Millisecond
	_, viewer := a.user("vera", store.RoleViewer)

	if got := a.s.refreshSeconds(); got != refreshNormal {
		t.Fatalf("refreshSeconds before SSE = %d, want %d", got, refreshNormal)
	}

	srv := httptest.NewServer(a.s.Handler(a.mux))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(viewer)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE Content-Type = %q", ct)
	}

	scanner := bufio.NewScanner(resp.Body)
	var sawReady, sawPing, sawUpdate bool
	sentUpdate := false
	for scanner.Scan() {
		line := scanner.Text()
		if line == "event: ready" {
			sawReady = true
		}
		if line == ": ping" {
			sawPing = true
			if got := a.s.refreshSeconds(); got != refreshSlow {
				t.Errorf("refreshSeconds with active SSE = %d, want %d", got, refreshSlow)
			}
			if !sentUpdate {
				sentUpdate = true
				a.s.broadcastSSE("update", map[string]any{"type": "workflow_run", "run_id": 123})
			}
		}
		if strings.Contains(line, `"run_id":123`) {
			sawUpdate = true
			cancel()
			break
		}
	}
	if !sawReady || !sawPing || !sawUpdate {
		t.Fatalf("SSE events missing: ready=%v ping=%v update=%v (err=%v)", sawReady, sawPing, sawUpdate, scanner.Err())
	}

	_ = resp.Body.Close()
	// Give handler a moment to unsubscribe on disconnect.
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) && a.s.sse.count() > 0 {
		time.Sleep(2 * time.Millisecond)
	}
	if got := a.s.refreshSeconds(); got != refreshNormal {
		t.Errorf("refreshSeconds after SSE closed = %d, want %d", got, refreshNormal)
	}
}

func TestMetricsScopingAndFeedCursor(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	_, viewer := a.user("vera", store.RoleViewer)
	_, admin := a.user("ada", store.RoleAdmin)

	// 1. Direct loopback gets 200.
	reqLoop := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqLoop.RemoteAddr = "127.0.0.1:4444"
	recLoop := httptest.NewRecorder()
	a.mux.ServeHTTP(recLoop, reqLoop)
	want(t, recLoop, http.StatusOK)
	if !strings.Contains(recLoop.Body.String(), "workflow_node_up 1") {
		t.Errorf("missing workflow_node_up metric: %s", recLoop.Body.String())
	}

	// 2. Proxied loopback request (X-Forwarded-For set) requires admin login.
	reqProxyAnon := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqProxyAnon.RemoteAddr = "127.0.0.1:4444"
	reqProxyAnon.Header.Set("X-Forwarded-For", "203.0.113.10")
	recProxyAnon := httptest.NewRecorder()
	a.mux.ServeHTTP(recProxyAnon, reqProxyAnon)
	want(t, recProxyAnon, http.StatusUnauthorized)

	reqProxyViewer := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqProxyViewer.RemoteAddr = "127.0.0.1:4444"
	reqProxyViewer.Header.Set("X-Forwarded-For", "203.0.113.10")
	reqProxyViewer.AddCookie(viewer)
	recProxyViewer := httptest.NewRecorder()
	a.mux.ServeHTTP(recProxyViewer, reqProxyViewer)
	want(t, recProxyViewer, http.StatusForbidden)

	reqProxyAdmin := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqProxyAdmin.RemoteAddr = "127.0.0.1:4444"
	reqProxyAdmin.Header.Set("X-Forwarded-For", "203.0.113.10")
	reqProxyAdmin.AddCookie(admin)
	recProxyAdmin := httptest.NewRecorder()
	a.mux.ServeHTTP(recProxyAdmin, reqProxyAdmin)
	want(t, recProxyAdmin, http.StatusOK)

	// 3. Feed cursor filtering works cleanly.
	a.s.pushFeed(FeedEvent{Type: "button.gate.refused", Message: "first"})
	a.s.pushFeed(FeedEvent{Type: "button.gate.override", Message: "second"})

	recAll := a.do("GET", "/api/events/feed?since=0", viewer, nil)
	want(t, recAll, http.StatusOK)
	if !strings.Contains(recAll.Body.String(), "first") || !strings.Contains(recAll.Body.String(), "second") {
		t.Fatalf("unexpected feed body: %s", recAll.Body.String())
	}

	recSince := a.do("GET", "/api/events/feed?since=1", viewer, nil)
	want(t, recSince, http.StatusOK)
	if strings.Contains(recSince.Body.String(), "first") || !strings.Contains(recSince.Body.String(), "second") {
		t.Fatalf("since=1 filter failed: %s", recSince.Body.String())
	}
}
