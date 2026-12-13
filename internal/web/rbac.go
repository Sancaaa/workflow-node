package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"workflow-node/internal/store"
)

// Scoped RBAC and Global Deployment Freeze handlers (FN11, OD-57).

const (
	minFreezeReason = 5
	maxFreezeReason = 500
)

func cleanFreezeReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if n := len([]rune(reason)); n < minFreezeReason || n > maxFreezeReason {
		return "", fmt.Errorf("A freeze reason is %d to %d characters.", minFreezeReason, maxFreezeReason)
	}
	for _, c := range reason {
		if unicode.IsControl(c) {
			return "", errors.New("A freeze reason cannot contain control characters or line breaks.")
		}
	}
	return reason, nil
}

func (s *Server) listRBAC(w http.ResponseWriter, r *http.Request, me store.User) {
	roles, err := store.ListUserAppRoles(s.db)
	if err != nil {
		serverError(w, "list app role grants", err)
		return
	}
	scopedUsers, err := store.ListScopedUserIDs(s.db)
	if err != nil {
		serverError(w, "list scoped users", err)
		return
	}
	users, err := store.ListUsers(s.db)
	if err != nil {
		serverError(w, "list users", err)
		return
	}
	apps, err := store.ListApps(s.db)
	if err != nil {
		serverError(w, "list apps", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"roles":        roles,
		"scoped_users": scopedUsers,
		"users":        users,
		"apps":         apps,
	})
}

func (s *Server) setRBACRole(w http.ResponseWriter, r *http.Request, me store.User) {
	var req struct {
		UserID   int64  `json:"user_id"`
		AppID    int64  `json:"app_id"`
		EnvScope string `json:"env_scope"`
		Role     string `json:"role"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	grant, err := store.SetUserAppRole(s.db, req.UserID, req.AppID, req.EnvScope, req.Role)
	if errors.Is(err, store.ErrInvalidScopeOrRole) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "User or app not found.")
		return
	}
	if err != nil {
		serverError(w, "save user app role", err)
		return
	}
	s.record(r, me, "rbac.role.set", "user "+grant.Username+" / "+grant.AppName, store.ResultOK,
		"scope "+grant.EnvScope+" role "+grant.Role)
	writeJSON(w, http.StatusOK, grant)
}

func (s *Server) deleteRBACRole(w http.ResponseWriter, r *http.Request, me store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "Role grant not found.")
		return
	}
	if err := store.DeleteUserAppRole(s.db, id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Role grant not found.")
		return
	} else if err != nil {
		serverError(w, "remove user app role", err)
		return
	}
	s.record(r, me, "rbac.role.remove", "grant #"+strconv.FormatInt(id, 10), store.ResultOK, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resetUserScope(w http.ResponseWriter, r *http.Request, me store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "User not found.")
		return
	}
	u, err := store.GetUser(s.db, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "User not found.")
		return
	}
	if err != nil {
		serverError(w, "read user", err)
		return
	}
	if err := store.ClearUserScope(s.db, id); err != nil {
		serverError(w, "reset user scope", err)
		return
	}
	s.record(r, me, "rbac.user.global", "user "+u.Username, store.ResultOK, "restored global role fallback")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getFreeze(w http.ResponseWriter, r *http.Request, me store.User) {
	st, err := store.GetFreeze(s.db)
	if err != nil {
		serverError(w, "read deployment freeze state", err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) setFreeze(w http.ResponseWriter, r *http.Request, me store.User) {
	var req struct {
		Enabled bool   `json:"enabled"`
		Reason  string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := ""
	if req.Enabled {
		cleaned, err := cleanFreezeReason(req.Reason)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		reason = cleaned
	}
	now := s.now().Unix()
	if err := store.SetFreeze(s.db, req.Enabled, reason, me.Username, now); err != nil {
		serverError(w, "update deployment freeze", err)
		return
	}
	st := store.FreezeState{Enabled: req.Enabled, Reason: reason, SetBy: me.Username, SetAt: now}
	if req.Enabled {
		s.record(r, me, "settings.freeze", "production", store.ResultOK, "enabled: "+reason)
		s.pushFeed(FeedEvent{
			Type:    "app.freeze",
			Actor:   me.Username,
			Status:  "enabled",
			Message: me.Username + " enabled Global Deployment Freeze: " + reason,
		})
	} else {
		s.record(r, me, "settings.freeze", "production", store.ResultOK, "disabled")
		s.pushFeed(FeedEvent{
			Type:    "app.freeze",
			Actor:   me.Username,
			Status:  "disabled",
			Message: me.Username + " lifted Global Deployment Freeze.",
		})
	}
	s.broadcastSSE("update", map[string]any{"type": "freeze", "enabled": req.Enabled, "reason": reason})
	writeJSON(w, http.StatusOK, st)
}
