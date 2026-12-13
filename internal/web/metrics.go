package web

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"workflow-node/internal/store"
)

// Plain-text Prometheus metrics (FN10, OD-56) using Go standard library only.

type webMetrics struct {
	sseBroadcasts     atomic.Int64
	feedEvents        atomic.Int64
	dispatchWebhook   atomic.Int64
	dispatchPoll      atomic.Int64
	dispatchNotFound  atomic.Int64
	mu                sync.Mutex
	webhookCounts     map[string]int64 // key: "<event>|<result>"
}

func newWebMetrics() *webMetrics {
	return &webMetrics{
		webhookCounts: map[string]int64{},
	}
}

func sanitizeWebhookEventLabel(event string) string {
	switch event {
	case "workflow_run", "workflow_job", "deployment_status", "pull_request", "ping":
		return event
	default:
		return "other"
	}
}

func (m *webMetrics) incWebhook(event, result string) {
	key := sanitizeWebhookEventLabel(event) + "|" + result
	m.mu.Lock()
	m.webhookCounts[key]++
	m.mu.Unlock()
}

func (m *webMetrics) snapshotWebhooks() map[string]int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]int64, len(m.webhookCounts))
	for k, v := range m.webhookCounts {
		out[k] = v
	}
	return out
}

// metricsHandler serves GET /metrics to direct loopback scrapers (no proxy
// X-Forwarded-For) or authenticated admins.
func (s *Server) metricsHandler(w http.ResponseWriter, r *http.Request) {
	directLoopback := fromLocalProxy(r) && strings.TrimSpace(r.Header.Get("X-Forwarded-For")) == ""
	if !directLoopback {
		me, err := s.sessionUser(r)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "Log in first.")
			return
		}
		if err != nil {
			serverError(w, "check the session", err)
			return
		}
		if !can(me, ActionManageGitHub) {
			writeError(w, http.StatusForbidden, "Only an admin may read metrics remotely.")
			return
		}
	}

	var b strings.Builder
	b.WriteString("# HELP workflow_node_up Whether workflow-node is serving HTTP.\n")
	b.WriteString("# TYPE workflow_node_up gauge\n")
	b.WriteString("workflow_node_up 1\n")

	uptime := s.now().Sub(s.started).Seconds()
	if uptime < 0 {
		uptime = 0
	}
	b.WriteString("# HELP workflow_node_uptime_seconds Seconds since workflow-node started.\n")
	b.WriteString("# TYPE workflow_node_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "workflow_node_uptime_seconds %.3f\n", uptime)

	b.WriteString("# HELP workflow_node_sse_clients Currently connected browser SSE streams.\n")
	b.WriteString("# TYPE workflow_node_sse_clients gauge\n")
	fmt.Fprintf(&b, "workflow_node_sse_clients %d\n", s.sse.count())

	b.WriteString("# HELP workflow_node_sse_broadcasts_total Total SSE events broadcast.\n")
	b.WriteString("# TYPE workflow_node_sse_broadcasts_total counter\n")
	fmt.Fprintf(&b, "workflow_node_sse_broadcasts_total %d\n", s.metrics.sseBroadcasts.Load())

	b.WriteString("# HELP workflow_node_feed_events_total Structured events emitted to the feed.\n")
	b.WriteString("# TYPE workflow_node_feed_events_total counter\n")
	fmt.Fprintf(&b, "workflow_node_feed_events_total %d\n", s.metrics.feedEvents.Load())

	b.WriteString("# HELP workflow_node_dispatches_total Button run correlations by outcome source.\n")
	b.WriteString("# TYPE workflow_node_dispatches_total counter\n")
	fmt.Fprintf(&b, "workflow_node_dispatches_total{source=\"webhook\"} %d\n", s.metrics.dispatchWebhook.Load())
	fmt.Fprintf(&b, "workflow_node_dispatches_total{source=\"poll\"} %d\n", s.metrics.dispatchPoll.Load())
	fmt.Fprintf(&b, "workflow_node_dispatches_total{source=\"not_found\"} %d\n", s.metrics.dispatchNotFound.Load())

	wh := s.metrics.snapshotWebhooks()
	keys := make([]string, 0, len(wh))
	for k := range wh {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b.WriteString("# HELP workflow_node_webhooks_total Inbound GitHub webhook requests.\n")
	b.WriteString("# TYPE workflow_node_webhooks_total counter\n")
	for _, k := range keys {
		ev, res, _ := strings.Cut(k, "|")
		fmt.Fprintf(&b, "workflow_node_webhooks_total{event=%q,result=%q} %d\n", ev, res, wh[k])
	}

	if accounts, err := store.ListAccounts(s.db); err == nil {
		var reqs, notMod, mem int
		for _, a := range accounts {
			st := s.gh.StatsOf(a.Login)
			reqs += st.Requests
			notMod += st.NotModified
			mem += st.FromMemory
		}
		b.WriteString("# HELP workflow_node_github_requests_total Total GitHub API requests sent.\n")
		b.WriteString("# TYPE workflow_node_github_requests_total counter\n")
		fmt.Fprintf(&b, "workflow_node_github_requests_total %d\n", reqs)
		b.WriteString("# HELP workflow_node_github_not_modified_total Total conditional 304 responses.\n")
		b.WriteString("# TYPE workflow_node_github_not_modified_total counter\n")
		fmt.Fprintf(&b, "workflow_node_github_not_modified_total %d\n", notMod)
		b.WriteString("# HELP workflow_node_github_memory_hits_total Total cached GitHub API hits served from memory.\n")
		b.WriteString("# TYPE workflow_node_github_memory_hits_total counter\n")
		fmt.Fprintf(&b, "workflow_node_github_memory_hits_total %d\n", mem)
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
