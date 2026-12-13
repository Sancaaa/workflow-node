// Copied from infra-node internal/web/server.go on 2026-12-03, trimmed for factory-node.

package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"workflow-node/internal/github"
	"workflow-node/internal/openbao"
	"workflow-node/internal/store"
)

// Server holds what every request needs.
type Server struct {
	// Version and started fill the line under the tool's name in the sidebar
	// (OD-33). main sets Version; started is when this process began.
	Version    string
	started    time.Time
	db         *sql.DB
	loginLimit *loginLimiter
	clock      func() time.Time // time source for TOTP and sessions; tests may override
	// checks limits how many passwords are being checked at once. bcrypt is slow
	// on purpose, so a flood of logins would keep every CPU busy; the others wait
	// their turn, and give up if it takes too long.
	checks chan struct{}
	anon   *eventCap
	// gh is the one client for GitHub: it holds the token files (under the data
	// folder) and the memory cache. Tests point its BaseURL at a fake.
	gh *github.Client
	// After a button press, a goroutine looks for the run every pollEvery, for up
	// to findFor (roadmap: 3 s, 2 minutes). They are fields so a test can make
	// them milliseconds instead of waiting two minutes.
	pollEvery    time.Duration
	findFor      time.Duration
	sse          *sseHub
	feed         *eventFeed
	metrics      *webMetrics
	ssePingEvery time.Duration
	bao          *openbao.Client
}

// NewServer needs the data folder because the GitHub tokens and OpenBao
// credentials are files in its secrets/ folder.
func NewServer(db *sql.DB, dataDir string) *Server {
	secretsDir := filepath.Join(dataDir, "secrets")
	s := &Server{
		started:      time.Now(),
		db:           db,
		loginLimit:   newLoginLimiter(),
		clock:        time.Now,
		checks:       make(chan struct{}, 4),
		anon:         &eventCap{now: time.Now},
		gh:           github.NewClient(secretsDir),
		pollEvery:    defaultPollEvery,
		findFor:      defaultFindFor,
		sse:          newSSEHub(),
		feed:         newEventFeed(),
		metrics:      newWebMetrics(),
		ssePingEvery: defaultSSEPingInterval,
		bao:          openbao.NewClient(secretsDir),
	}
	s.gh.LookupApp = func(login string) (github.AppConfig, bool) {
		acc, err := store.GetAccountByLogin(s.db, login)
		if err != nil || acc.AuthType != store.AuthGitHubApp {
			return github.AppConfig{}, false
		}
		return github.AppConfig{
			AppID:          acc.AppID,
			InstallationID: acc.InstallationID,
		}, true
	}
	s.bao.LookupConfig = func() (openbao.Config, error) {
		cfg, err := store.GetOpenBaoConfig(s.db)
		if err != nil {
			return openbao.Config{}, err
		}
		return openbao.Config{
			Address:      cfg.Address,
			AuthMode:     cfg.AuthMode,
			RoleID:       cfg.RoleID,
			AppRoleMount: cfg.AppRoleMount,
			Namespace:    cfg.Namespace,
		}, nil
	}
	s.expireLeftoverDispatches()
	return s
}

func (s *Server) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// handler is what a route does once the person is known and allowed.
type handler func(w http.ResponseWriter, r *http.Request, me store.User)

// route is one line of the API. The table in routes() is the whole API, so a
// route cannot be added without saying who may use it, and a test can walk it.
type route struct {
	pattern string
	action  Action
	public  bool // login or signed webhook: no session cookie needed
	raw     http.HandlerFunc
	handle  handler
}

func (s *Server) routes() []route {
	return []route{
		{pattern: "POST /api/login", public: true, raw: s.login},
		{pattern: "POST /api/webhooks/github", public: true, raw: s.githubWebhook},

		{pattern: "POST /api/logout", action: ActionSelf, handle: s.logout},
		{pattern: "GET /api/me", action: ActionSelf, handle: s.me},
		{pattern: "POST /api/me/password", action: ActionSelf, handle: s.changePassword},
		{pattern: "POST /api/me/totp/reset", action: ActionSelf, handle: s.resetMyTOTP},
		{pattern: "GET /api/me/sessions", action: ActionSelf, handle: s.mySessions},
		{pattern: "POST /api/me/sessions/revoke-others", action: ActionSelf, handle: s.revokeOtherSessions},

		{pattern: "GET /api/history", action: ActionView, handle: s.history},
		{pattern: "GET /api/security", action: ActionView, handle: s.securitySummary},
		{pattern: "GET /api/compliance", action: ActionView, handle: s.compliance},
		{pattern: "GET /api/secrets", action: ActionManageGitHub, handle: s.secretsInventory},
		{pattern: "GET /api/openbao/config", action: ActionManageGitHub, handle: s.openbaoConfig},
		{pattern: "POST /api/openbao/config", action: ActionManageGitHub, handle: s.saveOpenbaoConfig},
		{pattern: "POST /api/openbao/test", action: ActionManageGitHub, handle: s.testOpenbao},
		{pattern: "GET /api/openbao/mappings", action: ActionManageGitHub, handle: s.listOpenbaoMappings},
		{pattern: "POST /api/openbao/mappings", action: ActionManageGitHub, handle: s.createOpenbaoMapping},
		{pattern: "POST /api/openbao/mappings/{id}/delete", action: ActionManageGitHub, handle: s.deleteOpenbaoMapping},
		{pattern: "POST /api/openbao/mappings/{id}/sync", action: ActionManageGitHub, handle: s.syncOpenbaoMapping},
		{pattern: "GET /api/events", action: ActionView, handle: s.eventsSSE},
		{pattern: "GET /api/events/feed", action: ActionView, handle: s.eventsFeed},

		{pattern: "GET /api/apps", action: ActionView, handle: s.listApps},
		{pattern: "GET /api/apps/{id}/runs", action: ActionView, handle: s.appRuns},
		{pattern: "POST /api/apps/{id}/runs/{run_id}/cancel", action: ActionPress, handle: s.cancelRun},
		{pattern: "POST /api/apps/{id}/runs/{run_id}/rerun-failed", action: ActionPress, handle: s.rerunFailedJobs},
		{pattern: "GET /api/apps/{id}/runs/{run_id}/logs", action: ActionView, handle: s.failedRunLogs},
		{pattern: "POST /api/apps/{id}/rollback", action: ActionPress, handle: s.quickRollback},
		{pattern: "GET /api/inbox/failures", action: ActionView, handle: s.failureInbox},
		{pattern: "POST /api/inbox/rerun-failed", action: ActionPress, handle: s.bulkRerunFailed},
		{pattern: "GET /api/matrix", action: ActionView, handle: s.envMatrix},
		{pattern: "GET /api/config/export", action: ActionManageGitHub, handle: s.exportConfigYAML},
		{pattern: "POST /api/config/import", action: ActionManageGitHub, handle: s.importConfigYAML},
		{pattern: "GET /api/apps/{id}/versions", action: ActionView, handle: s.appVersions},
		{pattern: "GET /api/apps/{id}/assets/{asset_id}/download", action: ActionView, handle: s.downloadAsset},
		{pattern: "GET /api/apps/{id}/workflows/designer", action: ActionView, handle: s.workflowDesigner},
		{pattern: "POST /api/apps/{id}/workflows/compile", action: ActionView, handle: s.compileWorkflowIR},
		{pattern: "POST /api/apps/{id}/workflows/save", action: ActionManageApp, handle: s.saveWorkflowIR},
		{pattern: "POST /api/apps/{id}/workflows/pr", action: ActionManageApp, handle: s.openWorkflowPR},
		{pattern: "POST /api/apps/{id}/workflows/bootstrap-guardrails", action: ActionManageApp, handle: s.bootstrapGuardrailsPR},
		{pattern: "GET /api/templates", action: ActionManageGitHub, handle: s.listTemplates},
		{pattern: "POST /api/templates", action: ActionManageGitHub, handle: s.saveTemplate},
		{pattern: "POST /api/templates/{name}/delete", action: ActionManageGitHub, handle: s.deleteTemplate},
		{pattern: "POST /api/templates/bulk-preview", action: ActionManageGitHub, handle: s.bulkPreviewTemplates},
		{pattern: "POST /api/templates/bulk-apply", action: ActionManageGitHub, handle: s.bulkApplyTemplates},
		{pattern: "POST /api/apps", action: ActionManageGitHub, handle: s.createApp},
		{pattern: "POST /api/apps/{id}", action: ActionManageApp, handle: s.updateApp},
		{pattern: "POST /api/apps/{id}/delete", action: ActionManageGitHub, handle: s.deleteApp},

		{pattern: "POST /api/apps/{id}/buttons", action: ActionManageApp, handle: s.createButton},
		{pattern: "POST /api/buttons/{id}", action: ActionManageApp, handle: s.updateButton},
		{pattern: "POST /api/buttons/{id}/delete", action: ActionManageApp, handle: s.deleteButton},
		{pattern: "POST /api/buttons/{id}/run", action: ActionPress, handle: s.pressButton},

		{pattern: "GET /api/settings/github", action: ActionManageGitHub, handle: s.githubSettings},
		{pattern: "GET /api/settings/freeze", action: ActionView, handle: s.getFreeze},
		{pattern: "POST /api/settings/freeze", action: ActionSettings, handle: s.setFreeze},
		{pattern: "POST /api/settings/links", action: ActionSettings, handle: s.saveLinks},
		{pattern: "GET /api/github/alerts", action: ActionManageGitHub, handle: s.githubAlerts},
		{pattern: "POST /api/github/accounts", action: ActionManageGitHub, handle: s.createAccount},
		{pattern: "POST /api/github/accounts/{id}/token", action: ActionManageGitHub, handle: s.setAccountToken},
		{pattern: "POST /api/github/accounts/{id}/app", action: ActionManageGitHub, handle: s.setAccountApp},
		{pattern: "POST /api/github/accounts/{id}/webhook-secret", action: ActionManageGitHub, handle: s.setAccountWebhookSecret},
		{pattern: "POST /api/github/accounts/{id}/test", action: ActionManageGitHub, handle: s.testToken},
		{pattern: "POST /api/github/accounts/{id}/delete", action: ActionManageGitHub, handle: s.deleteAccount},

		{pattern: "GET /api/rbac", action: ActionManageUsers, handle: s.listRBAC},
		{pattern: "POST /api/rbac/roles", action: ActionManageUsers, handle: s.setRBACRole},
		{pattern: "POST /api/rbac/roles/{id}/delete", action: ActionManageUsers, handle: s.deleteRBACRole},
		{pattern: "POST /api/rbac/users/{id}/reset-global", action: ActionManageUsers, handle: s.resetUserScope},

		{pattern: "GET /api/users", action: ActionManageUsers, handle: s.listUsers},
		{pattern: "POST /api/users", action: ActionManageUsers, handle: s.createUser},
		{pattern: "POST /api/users/{id}/role", action: ActionManageUsers, handle: s.setUserRole},
		{pattern: "POST /api/users/{id}/password", action: ActionManageUsers, handle: s.resetUserPassword},
		{pattern: "POST /api/users/{id}/totp-reset", action: ActionManageUsers, handle: s.resetUserTOTP},
		{pattern: "POST /api/users/{id}/disable", action: ActionManageUsers, handle: s.disableUser},
		{pattern: "POST /api/users/{id}/enable", action: ActionManageUsers, handle: s.enableUser},

		// Everything else under /api: a person who is not logged in gets the same
		// 401 as for a real route (nothing about the API is learned without a
		// login), and a logged-in one gets a plain 404.
		{pattern: "/api/", action: ActionSelf, handle: notFound},
	}
}

// Routes registers the API and loopback/admin-scoped metrics endpoint.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /metrics", s.metricsHandler)
	for _, rt := range s.routes() {
		switch {
		case rt.public:
			h := rt.raw
			if h == nil {
				h = s.login
			}
			mux.HandleFunc(rt.pattern, h)
		default:
			mux.HandleFunc(rt.pattern, s.api(rt.action, rt.handle))
		}
	}
}

// api wraps every route except login: it finds the person behind the session
// cookie (401 if there is none), asks can() whether their role allows the
// action (403 if not), and only then runs the handler. A change from another
// website is already refused before this, by Secure.
//
// A refusal is written to History, so it can be seen who tried what.
func (s *Server) api(action Action, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		me, err := s.sessionUser(r)
		if errors.Is(err, store.ErrNotFound) {
			s.recordCapped(r, store.User{}, "unauthenticated", store.ResultRefused, r.Method+" "+r.URL.Path)
			writeError(w, http.StatusUnauthorized, "Log in first.")
			return
		}
		if err != nil {
			serverError(w, "check the session", err)
			return
		}
		if !can(me, action) && (action != ActionManageApp || !s.hasAnyMaintainerRole(me)) {
			s.record(r, me, string(action), "", store.ResultRefused, r.Method+" "+r.URL.Path)
			writeError(w, http.StatusForbidden, "Your role is not allowed to do that.")
			return
		}
		h(w, r, me)
	}
}

func notFound(w http.ResponseWriter, r *http.Request, me store.User) {
	writeError(w, http.StatusNotFound, "There is nothing at that address.")
}

// maxDetail is as long as a line of History may be: the text can come from a
// request, so it is capped.
const maxDetail = 2000

// record writes one line of History. A failure to write is logged and
// otherwise ignored: the action it describes has already happened (or been
// refused), and failing the request now would not undo it.
//
// detail is free text for a person, and must never hold a secret: no
// password, TOTP secret or code, no token.
func (s *Server) record(r *http.Request, who store.User, action, target, result, detail string) {
	s.recordFrom(clientIP(r), who, action, target, result, detail)
}

// recordFrom is record for code that no longer has the request: the goroutine
// that finds a run long after the press was answered. It keeps the address the
// press came from.
func (s *Server) recordFrom(ip string, who store.User, action, target, result, detail string) {
	if len(detail) > maxDetail {
		detail = detail[:maxDetail]
	}
	err := store.AddEvent(s.db, store.Event{
		UserID: who.ID, Username: who.Username,
		Action: action, Target: target, Result: result, Detail: detail,
		IP: ip,
	})
	if err != nil {
		slog.Error("write history", "err", err)
	}
}

// recordCapped is record for requests nobody is logged in for (who is the zero
// User, or the account a login was refused for), within the cap of eventCap.
func (s *Server) recordCapped(r *http.Request, who store.User, action, result, detail string) {
	if !s.anon.allow() {
		return
	}
	s.record(r, who, action, "", result, detail)
}

// ------------------------------------------------------------- requests

// readJSON reads a small JSON body. The cap stops anyone from making the
// server read a huge one.
func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	return readJSONMax(w, r, into, 4096)
}

// readJSONMax is readJSON for the few bodies that can be larger (a button with
// its inputs).
func readJSONMax(w http.ResponseWriter, r *http.Request, into any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, "The request is not valid JSON.")
		return false
	}
	return true
}

func serverError(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "err", err)
	writeError(w, http.StatusInternalServerError, "Something went wrong on the server.")
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clientIP is the address of the person, for the login limiter and History.
// Caddy puts the real address last in X-Forwarded-For. The header is believed
// only from loopback (fromLocalProxy, security.go).
func clientIP(r *http.Request) string {
	if fromLocalProxy(r) {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			parts := strings.Split(forwarded, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	return remoteIP(r)
}

// fromLocalProxy: Caddy runs on this machine, so a request that came from
// loopback may carry X-Forwarded-Proto and X-Forwarded-For. From anywhere else
// they are a client's own claim and are ignored.
func fromLocalProxy(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
