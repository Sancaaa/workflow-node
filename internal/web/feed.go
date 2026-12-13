package web

import (
	"net/http"
	"strconv"
	"strings"
	"sync"

	"workflow-node/internal/store"
)

const (
	maxFeedEvents     = 200
	defaultFeedLimit  = 100
)

// FeedEvent is one structured notification event exposed to infra-node via
// GET /api/events/feed (OD-56). It never carries credentials, private keys, or
// raw webhook signatures.
type FeedEvent struct {
	ID         int64  `json:"id"`
	At         int64  `json:"at"`
	Type       string `json:"type"`
	AppID      int64  `json:"app_id,omitempty"`
	App        string `json:"app,omitempty"`
	Repo       string `json:"repo,omitempty"`
	RunID      int64  `json:"run_id,omitempty"`
	Status     string `json:"status,omitempty"`
	Conclusion string `json:"conclusion,omitempty"`
	URL        string `json:"url,omitempty"`
	Actor      string `json:"actor,omitempty"`
	Message    string `json:"message"`
}

type eventFeed struct {
	mu     sync.Mutex
	nextID int64
	events []FeedEvent
}

func newEventFeed() *eventFeed {
	return &eventFeed{nextID: 1}
}

func (f *eventFeed) push(ev FeedEvent) FeedEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev.ID = f.nextID
	f.nextID++
	f.events = append(f.events, ev)
	if len(f.events) > maxFeedEvents {
		drop := len(f.events) - maxFeedEvents
		f.events = append([]FeedEvent(nil), f.events[drop:]...)
	}
	return ev
}

func (f *eventFeed) listSince(since int64, limit int) (out []FeedEvent, lastID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nextID > 1 {
		lastID = f.nextID - 1
	}
	out = []FeedEvent{}
	for _, ev := range f.events {
		if ev.ID <= since {
			continue
		}
		out = append(out, ev)
		if len(out) >= limit {
			break
		}
	}
	return out, lastID
}

func (s *Server) pushFeed(ev FeedEvent) FeedEvent {
	if ev.At == 0 {
		ev.At = s.now().Unix()
	}
	ev.URL = safeGitHubURL(ev.URL)
	if len(ev.Message) > maxDetail {
		ev.Message = ev.Message[:maxDetail]
	}
	s.metrics.feedEvents.Add(1)
	return s.feed.push(ev)
}

func safeGitHubURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "https://github.com/") {
		return raw
	}
	return ""
}

// eventsFeed returns structured failure/gate/webhook/freeze events since a
// cursor (?since=<id>&limit=<n>) for infra-node's notification bot.
func (s *Server) eventsFeed(w http.ResponseWriter, r *http.Request, me store.User) {
	var since int64
	if raw := r.URL.Query().Get("since"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "Invalid since cursor.")
			return
		}
		since = n
	}

	limit := defaultFeedLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxFeedEvents {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 200.")
			return
		}
		limit = n
	}

	events, lastID := s.feed.listSince(since, limit)
	writeJSON(w, http.StatusOK, map[string]any{
		"events":  events,
		"last_id": lastID,
	})
}
