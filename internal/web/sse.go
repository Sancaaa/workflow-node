package web

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"workflow-node/internal/store"
)

const (
	defaultSSEPingInterval = 25 * time.Second
	sseClientBuffer        = 32
)

type sseMessage struct {
	event string
	data  string
}

type sseClient struct {
	ch chan sseMessage
}

type sseHub struct {
	mu      sync.Mutex
	clients map[*sseClient]struct{}
}

func newSSEHub() *sseHub {
	return &sseHub{clients: map[*sseClient]struct{}{}}
}

func (h *sseHub) subscribe() *sseClient {
	c := &sseClient{ch: make(chan sseMessage, sseClientBuffer)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return c
}

func (h *sseHub) unsubscribe(c *sseClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

func (h *sseHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *sseHub) broadcast(event string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	msg := sseMessage{event: event, data: string(raw)}

	h.mu.Lock()
	targets := make([]*sseClient, 0, len(h.clients))
	for c := range h.clients {
		targets = append(targets, c)
	}
	h.mu.Unlock()

	for _, c := range targets {
		select {
		case c.ch <- msg:
		default:
			// Slow or disconnected browser tab: drop rather than blocking webhooks.
		}
	}
}

func (s *Server) broadcastSSE(event string, payload any) {
	s.metrics.sseBroadcasts.Add(1)
	s.sse.broadcast(event, payload)
}

// eventsSSE streams authenticated server-sent events so open tabs refresh
// immediately on workflow/webhook/gate updates without waiting for a poll.
func (s *Server) eventsSSE(w http.ResponseWriter, r *http.Request, me store.User) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Streaming is not supported by this response writer.")
		return
	}

	// Clear any server write deadline on this long-lived SSE response.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	if _, err := w.Write([]byte("event: ready\ndata: {\"ok\":true}\n\n")); err != nil {
		return
	}
	flusher.Flush()

	client := s.sse.subscribe()
	defer s.sse.unsubscribe(client)

	pingEvery := s.ssePingEvery
	if pingEvery <= 0 {
		pingEvery = defaultSSEPingInterval
	}
	ticker := time.NewTicker(pingEvery)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-client.ch:
			if _, err := w.Write([]byte("event: " + msg.event + "\ndata: " + msg.data + "\n\n")); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
