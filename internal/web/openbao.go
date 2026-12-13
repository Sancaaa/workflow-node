package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"workflow-node/internal/github"
	"workflow-node/internal/openbao"
	"workflow-node/internal/store"
)

// OpenBao KV v2 one-way secret & variable bridge (FN12, OD-58).
// Secret values live only in transient memory during sync, sealed with NaCl
// box.SealAnonymous before crossing to GitHub, and are never persisted.

var protectedNameTokens = []string{"KEYSTORE", "SIGNING", "SIGN_KEY", "GPG", "PRIVATE_KEY"}

func isProtectedSecretName(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	for _, tok := range protectedNameTokens {
		if strings.Contains(upper, tok) {
			return true
		}
	}
	return false
}

func (s *Server) verifyAdminPassword(w http.ResponseWriter, r *http.Request, me store.User, password, action, target string) bool {
	limitKey := "user:" + strconv.FormatInt(me.ID, 10)
	if refuseWhileLimited(w, s.loginLimit, limitKey) {
		return false
	}
	hash, err := store.PasswordHash(s.db, me.ID)
	if err != nil {
		serverError(w, "read password hash", err)
		return false
	}
	right, err := s.checkPassword(r, hash, password)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "The server is busy. Try again in a moment.")
		return false
	}
	if !right {
		s.record(r, me, action, target, store.ResultRefused, "wrong password for step-up confirmation")
		writeError(w, http.StatusUnauthorized, "Wrong password.")
		return false
	}
	s.loginLimit.reset(limitKey)
	return true
}

func (s *Server) openbaoConfig(w http.ResponseWriter, r *http.Request, me store.User) {
	cfg, err := store.GetOpenBaoConfig(s.db)
	if err != nil {
		serverError(w, "read OpenBao config", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"address":         cfg.Address,
		"auth_mode":       cfg.AuthMode,
		"role_id":         cfg.RoleID,
		"approle_mount":   cfg.AppRoleMount,
		"namespace":       cfg.Namespace,
		"creds_set_at":    cfg.CredsSetAt,
		"creds_set":       s.bao.HasCredential(cfg.AuthMode),
		"allow_protected": cfg.AllowProtected,
	})
}

func (s *Server) saveOpenbaoConfig(w http.ResponseWriter, r *http.Request, me store.User) {
	var req struct {
		Address        string `json:"address"`
		AuthMode       string `json:"auth_mode"`
		RoleID         string `json:"role_id"`
		AppRoleMount   string `json:"approle_mount"`
		Namespace      string `json:"namespace"`
		Token          string `json:"token"`
		SecretID       string `json:"secret_id"`
		AllowProtected *bool  `json:"allow_protected"`
		Password       string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	old, err := store.GetOpenBaoConfig(s.db)
	if err != nil {
		serverError(w, "read OpenBao config", err)
		return
	}

	addr := strings.TrimRight(strings.TrimSpace(req.Address), "/")
	if addr != "" {
		if err := openbao.ValidateAddress(addr); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	allowProt := old.AllowProtected
	if req.AllowProtected != nil {
		allowProt = *req.AllowProtected
	}
	hasNewCred := strings.TrimSpace(req.Token) != "" || strings.TrimSpace(req.SecretID) != ""
	needsStepUp := hasNewCred || allowProt != old.AllowProtected
	if needsStepUp {
		if !s.verifyAdminPassword(w, r, me, req.Password, "openbao.config", "openbao") {
			return
		}
	}

	mode := req.AuthMode
	if mode == "" {
		mode = old.AuthMode
	}
	if mode != store.BaoAuthAppRole {
		mode = store.BaoAuthToken
	}

	credsSetAt := old.CredsSetAt
	if strings.TrimSpace(req.Token) != "" {
		if err := s.bao.SaveTokenCredential(req.Token); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		credsSetAt = s.now().Unix()
	}
	if strings.TrimSpace(req.SecretID) != "" {
		if err := s.bao.SaveAppRoleSecret(req.SecretID); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		credsSetAt = s.now().Unix()
	}

	next := store.OpenBaoConfig{
		Address:        addr,
		AuthMode:       mode,
		RoleID:         strings.TrimSpace(req.RoleID),
		AppRoleMount:   strings.TrimSpace(req.AppRoleMount),
		Namespace:      strings.TrimSpace(req.Namespace),
		CredsSetAt:     credsSetAt,
		AllowProtected: allowProt,
	}
	if err := store.SetOpenBaoConfig(s.db, next); err != nil {
		serverError(w, "save OpenBao config", err)
		return
	}
	s.bao.ClearCachedToken()
	s.record(r, me, "openbao.config", "openbao", store.ResultOK,
		fmt.Sprintf("mode %s allow_protected=%v", next.AuthMode, next.AllowProtected))
	writeJSON(w, http.StatusOK, map[string]any{
		"address":         next.Address,
		"auth_mode":       next.AuthMode,
		"role_id":         next.RoleID,
		"approle_mount":   next.AppRoleMount,
		"namespace":       next.Namespace,
		"creds_set_at":    next.CredsSetAt,
		"creds_set":       s.bao.HasCredential(next.AuthMode),
		"allow_protected": next.AllowProtected,
	})
}

func (s *Server) testOpenbao(w http.ResponseWriter, r *http.Request, me store.User) {
	if err := s.bao.Health(); err != nil {
		var be *openbao.Error
		if errors.As(err, &be) {
			s.record(r, me, "openbao.test", "openbao", store.ResultFailed, be.Message)
			writeError(w, http.StatusBadGateway, be.Message)
			return
		}
		s.record(r, me, "openbao.test", "openbao", store.ResultFailed, "internal error")
		serverError(w, "test OpenBao connection", err)
		return
	}
	s.record(r, me, "openbao.test", "openbao", store.ResultOK, "connected")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type targetDriftView struct {
	store.OpenBaoSyncTarget
	Drift   string `json:"drift"` // "synced", "openbao_newer", "changed_on_github", "missing", "error"
	Message string `json:"message,omitempty"`
}

type mappingView struct {
	ID             int64             `json:"id"`
	Mount          string            `json:"mount"`
	Path           string            `json:"path"`
	Key            string            `json:"key"`
	TargetType     string            `json:"target_type"`
	TargetName     string            `json:"target_name"`
	Protected      bool              `json:"protected"`
	CreatedAt      int64             `json:"created_at"`
	OpenBaoVersion int64             `json:"openbao_version"`
	OpenBaoError   string            `json:"openbao_error,omitempty"`
	Targets        []targetDriftView `json:"targets"`
}

func (s *Server) githubTargetTimestamps(app store.App, targetType string) (map[string]string, error) {
	var (
		items []github.Secret
		err   error
	)
	switch targetType {
	case store.TargetActions:
		items, _, err = s.gh.RepoSecrets(app.Owner, app.Owner, app.Repo)
	case store.TargetDependabot:
		items, _, err = s.gh.DependabotSecrets(app.Owner, app.Owner, app.Repo)
	case store.TargetVariable:
		items, _, err = s.gh.RepoVariables(app.Owner, app.Owner, app.Repo)
	default:
		return nil, fmt.Errorf("unknown target_type %q", targetType)
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(items))
	for _, it := range items {
		out[it.Name] = it.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	return out, nil
}

func (s *Server) listOpenbaoMappings(w http.ResponseWriter, r *http.Request, me store.User) {
	mappings, err := store.ListOpenBaoMappings(s.db)
	if err != nil {
		serverError(w, "list OpenBao mappings", err)
		return
	}
	cfg, err := store.GetOpenBaoConfig(s.db)
	if err != nil {
		serverError(w, "read OpenBao config", err)
		return
	}

	type metaCacheEntry struct {
		ver int64
		err string
	}
	metaCache := map[string]metaCacheEntry{}
	type ghCacheEntry struct {
		items map[string]string
		err   string
	}
	ghCache := map[string]ghCacheEntry{}

	views := make([]mappingView, 0, len(mappings))
	for _, m := range mappings {
		mv := mappingView{
			ID:         m.ID,
			Mount:      m.Mount,
			Path:       m.Path,
			Key:        m.Key,
			TargetType: m.TargetType,
			TargetName: m.TargetName,
			Protected:  isProtectedSecretName(m.TargetName) || isProtectedSecretName(m.Key),
			CreatedAt:  m.CreatedAt,
			Targets:    make([]targetDriftView, 0, len(m.Targets)),
		}

		if cfg.Address != "" && s.bao.HasCredential(cfg.AuthMode) {
			mk := m.Mount + "/" + m.Path
			mc, ok := metaCache[mk]
			if !ok {
				ver, _, merr := s.bao.ReadMetadata(m.Mount, m.Path)
				if merr != nil {
					mc.err = merr.Error()
				} else {
					mc.ver = ver
				}
				metaCache[mk] = mc
			}
			mv.OpenBaoVersion = mc.ver
			mv.OpenBaoError = mc.err
		}

		for _, t := range m.Targets {
			tv := targetDriftView{OpenBaoSyncTarget: t}
			gk := strconv.FormatInt(t.AppID, 10) + "|" + m.TargetType
			gc, ok := ghCache[gk]
			if !ok {
				items, gerr := s.githubTargetTimestamps(store.App{ID: t.AppID, Name: t.AppName, Owner: t.Owner, Repo: t.Repo}, m.TargetType)
				if gerr != nil {
					gc.err = gerr.Error()
				} else {
					gc.items = items
				}
				ghCache[gk] = gc
			}
			if gc.err != "" {
				tv.Drift = "error"
				tv.Message = gc.err
			} else {
				ghUpdated, exists := gc.items[m.TargetName]
				switch {
				case !exists:
					tv.Drift = "missing"
				case t.LastSyncedVersion > 0 && t.GitHubUpdatedAt != "" && ghUpdated != t.GitHubUpdatedAt:
					tv.Drift = "changed_on_github"
				case t.LastSyncedVersion == 0:
					tv.Drift = "changed_on_github"
				case mv.OpenBaoVersion > t.LastSyncedVersion:
					tv.Drift = "openbao_newer"
				default:
					tv.Drift = "synced"
				}
			}
			mv.Targets = append(mv.Targets, tv)
		}
		views = append(views, mv)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"allow_protected": cfg.AllowProtected,
		"mappings":        views,
	})
}

func (s *Server) createOpenbaoMapping(w http.ResponseWriter, r *http.Request, me store.User) {
	var req struct {
		Mount      string  `json:"mount"`
		Path       string  `json:"path"`
		Key        string  `json:"key"`
		TargetType string  `json:"target_type"`
		TargetName string  `json:"target_name"`
		AppIDs     []int64 `json:"app_ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !openbao.ValidMountOrPath(req.Mount) || !openbao.ValidMountOrPath(req.Path) || strings.TrimSpace(req.Key) == "" {
		writeError(w, http.StatusBadRequest, "Valid OpenBao mount, path, and key are required.")
		return
	}
	req.TargetName = strings.TrimSpace(req.TargetName)
	if !github.ValidEnvName(req.TargetName) {
		writeError(w, http.StatusBadRequest, "Target name must match ^[A-Za-z_][A-Za-z0-9_]*$ and not start with GITHUB_.")
		return
	}

	cfg, err := store.GetOpenBaoConfig(s.db)
	if err != nil {
		serverError(w, "read OpenBao config", err)
		return
	}
	if (isProtectedSecretName(req.TargetName) || isProtectedSecretName(req.Key)) && !cfg.AllowProtected {
		s.record(r, me, "openbao.mapping.add", req.TargetName, store.ResultRefused, "protected name blocked")
		writeError(w, http.StatusForbidden, "Protected secret names (KEYSTORE, SIGNING, SIGN_KEY, GPG, PRIVATE_KEY) are blocked unless enabled in OpenBao settings.")
		return
	}

	m, err := store.CreateOpenBaoMapping(s.db, store.OpenBaoMapping{
		Mount:      req.Mount,
		Path:       req.Path,
		Key:        req.Key,
		TargetType: req.TargetType,
		TargetName: req.TargetName,
	}, req.AppIDs)
	switch {
	case errors.Is(err, store.ErrInvalidOpenBaoMapping):
		writeError(w, http.StatusBadRequest, "Invalid mapping fields or empty target apps list.")
		return
	case errors.Is(err, store.ErrDuplicateMapping):
		writeError(w, http.StatusConflict, "That OpenBao mapping already exists.")
		return
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "One of the selected apps was not found.")
		return
	case err != nil:
		serverError(w, "save OpenBao mapping", err)
		return
	}

	s.record(r, me, "openbao.mapping.add", m.TargetType+":"+m.TargetName, store.ResultOK,
		fmt.Sprintf("%s/%s#%s to %d app(s)", m.Mount, m.Path, m.Key, len(m.Targets)))
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) deleteOpenbaoMapping(w http.ResponseWriter, r *http.Request, me store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "Mapping not found.")
		return
	}
	m, err := store.GetOpenBaoMapping(s.db, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Mapping not found.")
		return
	}
	if err != nil {
		serverError(w, "read OpenBao mapping", err)
		return
	}
	if err := store.DeleteOpenBaoMapping(s.db, id); err != nil {
		serverError(w, "delete OpenBao mapping", err)
		return
	}
	s.record(r, me, "openbao.mapping.remove", m.TargetType+":"+m.TargetName, store.ResultOK, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) syncOpenbaoMapping(w http.ResponseWriter, r *http.Request, me store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "Mapping not found.")
		return
	}
	var req struct {
		Password string  `json:"password"`
		AppIDs   []int64 `json:"app_ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}

	m, err := store.GetOpenBaoMapping(s.db, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Mapping not found.")
		return
	}
	if err != nil {
		serverError(w, "read OpenBao mapping", err)
		return
	}

	if !s.verifyAdminPassword(w, r, me, req.Password, "openbao.sync", m.TargetType+":"+m.TargetName) {
		return
	}

	cfg, err := store.GetOpenBaoConfig(s.db)
	if err != nil {
		serverError(w, "read OpenBao config", err)
		return
	}
	if (isProtectedSecretName(m.TargetName) || isProtectedSecretName(m.Key)) && !cfg.AllowProtected {
		s.record(r, me, "openbao.sync", m.TargetType+":"+m.TargetName, store.ResultRefused, "protected name blocked")
		writeError(w, http.StatusForbidden, "Protected secret names (KEYSTORE, SIGNING, SIGN_KEY, GPG, PRIVATE_KEY) are blocked unless enabled in OpenBao settings.")
		return
	}

	secretBytes, version, err := s.bao.ReadSecretKey(m.Mount, m.Path, m.Key)
	if err != nil {
		var be *openbao.Error
		if errors.As(err, &be) {
			s.record(r, me, "openbao.sync", m.TargetType+":"+m.TargetName, store.ResultFailed, be.Message)
			writeError(w, http.StatusBadGateway, be.Message)
			return
		}
		serverError(w, "read OpenBao secret", err)
		return
	}
	defer clear(secretBytes)

	filterApps := map[int64]bool{}
	for _, aid := range req.AppIDs {
		filterApps[aid] = true
	}

	type syncResult struct {
		AppID   int64  `json:"app_id"`
		AppName string `json:"app_name"`
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	results := make([]syncResult, 0, len(m.Targets))
	okCount := 0
	nowUnix := s.now().Unix()

	for _, t := range m.Targets {
		if len(filterApps) > 0 && !filterApps[t.AppID] {
			continue
		}
		app := store.App{ID: t.AppID, Name: t.AppName, Owner: t.Owner, Repo: t.Repo}
		var pushErr error
		switch m.TargetType {
		case store.TargetActions:
			pushErr = s.gh.PutSecret(app.Owner, app.Owner, app.Repo, m.TargetName, secretBytes)
		case store.TargetDependabot:
			pushErr = s.gh.PutDependabotSecret(app.Owner, app.Owner, app.Repo, m.TargetName, secretBytes)
		case store.TargetVariable:
			pushErr = s.gh.PutVariable(app.Owner, app.Owner, app.Repo, m.TargetName, string(secretBytes))
		}
		if pushErr != nil {
			results = append(results, syncResult{AppID: t.AppID, AppName: t.AppName, OK: false, Message: pushErr.Error()})
			continue
		}

		ghUpdatedAt := ""
		if stamps, gerr := s.githubTargetTimestamps(app, m.TargetType); gerr == nil {
			ghUpdatedAt = stamps[m.TargetName]
		}
		if err := store.RecordTargetSync(s.db, t.ID, version, ghUpdatedAt, nowUnix, me.Username); err != nil {
			results = append(results, syncResult{AppID: t.AppID, AppName: t.AppName, OK: false, Message: "pushed, but metadata update failed"})
			continue
		}
		okCount++
		results = append(results, syncResult{AppID: t.AppID, AppName: t.AppName, OK: true, Message: fmt.Sprintf("Synced v%d", version)})
	}

	resStatus := store.ResultOK
	if okCount < len(results) {
		resStatus = store.ResultFailed
	}
	s.record(r, me, "openbao.sync", m.TargetType+":"+m.TargetName, resStatus,
		fmt.Sprintf("v%d synced to %d/%d targets", version, okCount, len(results)))
	s.broadcastSSE("update", map[string]any{"type": "openbao", "mapping_id": m.ID})

	writeJSON(w, http.StatusOK, map[string]any{
		"version": version,
		"results": results,
	})
}
