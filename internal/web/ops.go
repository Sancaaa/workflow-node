package web

import (
	"cmp"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"workflow-node/internal/github"
	"workflow-node/internal/store"
)

// Daily DevOps QoL handlers (FN15, OD-61):
//   - Run controls (cancel & re-run failed jobs) with Scoped RBAC
//   - Unified Failure Inbox & memory-only bounded failed-step logs
//   - Cross-repo Environment & Drift Matrix + Quick Rollback

func parsePathRunID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := r.PathValue("run_id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "Invalid workflow run id.")
		return 0, false
	}
	return id, true
}

func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	runID, ok := parsePathRunID(w, r)
	if !ok {
		return
	}
	target := app.Owner + "/" + app.Repo + " run " + strconv.FormatInt(runID, 10)
	if !s.canApp(me, app.ID, "", ActionPress) {
		s.record(r, me, "run.cancel", target, store.ResultRefused, "scoped RBAC")
		writeError(w, http.StatusForbidden, "Your role does not allow controlling runs on "+app.Name+".")
		return
	}
	if err := s.gh.CancelRun(app.Owner, app.Owner, app.Repo, runID); err != nil {
		s.record(r, me, "run.cancel", target, store.ResultFailed, err.Error())
		if isGitHubError(err) {
			githubFailure(w, "cancel run "+strconv.FormatInt(runID, 10), err)
			return
		}
		serverError(w, "cancel run", err)
		return
	}
	s.gh.InvalidateRepo(app.Owner, app.Repo)
	s.record(r, me, "run.cancel", target, store.ResultOK, "")
	s.broadcastSSE("update", map[string]any{"type": "run_control", "action": "cancel", "app_id": app.ID, "run_id": runID})
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "run_id": runID})
}

func (s *Server) rerunFailedJobs(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	runID, ok := parsePathRunID(w, r)
	if !ok {
		return
	}
	target := app.Owner + "/" + app.Repo + " run " + strconv.FormatInt(runID, 10)
	if !s.canApp(me, app.ID, "", ActionPress) {
		s.record(r, me, "run.rerun_failed", target, store.ResultRefused, "scoped RBAC")
		writeError(w, http.StatusForbidden, "Your role does not allow re-running jobs on "+app.Name+".")
		return
	}
	if err := s.gh.RerunFailedJobs(app.Owner, app.Owner, app.Repo, runID); err != nil {
		s.record(r, me, "run.rerun_failed", target, store.ResultFailed, err.Error())
		if isGitHubError(err) {
			githubFailure(w, "re-run failed jobs on "+strconv.FormatInt(runID, 10), err)
			return
		}
		serverError(w, "re-run failed jobs", err)
		return
	}
	s.gh.InvalidateRepo(app.Owner, app.Repo)
	s.record(r, me, "run.rerun_failed", target, store.ResultOK, "")
	s.broadcastSSE("update", map[string]any{"type": "run_control", "action": "rerun_failed", "app_id": app.ID, "run_id": runID})
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "run_id": runID})
}

func (s *Server) failedRunLogs(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	runID, ok := parsePathRunID(w, r)
	if !ok {
		return
	}
	if !s.canApp(me, app.ID, "", ActionView) {
		writeError(w, http.StatusForbidden, "Your role does not allow access to this app.")
		return
	}
	tails, err := s.gh.FailedRunLogs(app.Owner, app.Owner, app.Repo, runID)
	if err != nil {
		if isGitHubError(err) {
			githubFailure(w, "fetch failed job logs for run "+strconv.FormatInt(runID, 10), err)
			return
		}
		serverError(w, "fetch failed job logs", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"app_id": app.ID,
		"run_id": runID,
		"jobs":   tails,
	})
}

func isFailedRunConclusion(status, conclusion string) bool {
	if status != "completed" {
		return false
	}
	switch conclusion {
	case "failure", "timed_out", "startup_failure", "action_required":
		return true
	default:
		return false
	}
}

type inboxFailureItem struct {
	AppID    int64 `json:"app_id"`
	AppName  string `json:"app_name"`
	Owner    string `json:"owner"`
	Repo     string `json:"repo"`
	CanRerun bool   `json:"can_rerun"`
	runView
}

func (s *Server) failureInbox(w http.ResponseWriter, r *http.Request, me store.User) {
	allApps, err := store.ListApps(s.db)
	if err != nil {
		serverError(w, "list apps for inbox", err)
		return
	}

	var filterAppID int64
	if raw := strings.TrimSpace(r.URL.Query().Get("app_id")); raw != "" {
		id, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil || id < 1 {
			writeError(w, http.StatusBadRequest, "Invalid app_id filter.")
			return
		}
		filterAppID = id
	}

	visible := make([]store.App, 0, len(allApps))
	for _, app := range allApps {
		if filterAppID > 0 && app.ID != filterAppID {
			continue
		}
		if s.canApp(me, app.ID, "", ActionView) {
			visible = append(visible, app)
		}
	}

	perAppRuns := make([][]inboxFailureItem, len(visible))
	perAppErrs := make([]map[string]any, len(visible))
	var wg sync.WaitGroup
	for i, app := range visible {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runs, rerr := s.gh.Runs(app.Owner, app.Owner, app.Repo, 0, "", 20)
			if rerr != nil {
				msg := "GitHub could not be reached."
				if isGitHubError(rerr) {
					msg = rerr.Error()
				} else {
					slog.Error("read runs for failure inbox", "repo", app.Owner+"/"+app.Repo, "err", rerr)
				}
				perAppErrs[i] = map[string]any{"app_id": app.ID, "app_name": app.Name, "error": msg}
				return
			}
			var failed []github.Run
			for _, run := range runs {
				if isFailedRunConclusion(run.Status, run.Conclusion) {
					failed = append(failed, run)
				}
			}
			views := s.runViews(app, failed)
			canRerun := s.canApp(me, app.ID, "", ActionPress)
			items := make([]inboxFailureItem, 0, len(views))
			for _, v := range views {
				items = append(items, inboxFailureItem{
					AppID:    app.ID,
					AppName:  app.Name,
					Owner:    app.Owner,
					Repo:     app.Repo,
					CanRerun: canRerun,
					runView:  v,
				})
			}
			perAppRuns[i] = items
		}()
	}
	wg.Wait()

	failures := make([]inboxFailureItem, 0)
	for _, list := range perAppRuns {
		failures = append(failures, list...)
	}
	slices.SortFunc(failures, func(a, b inboxFailureItem) int {
		if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})

	errs := []map[string]any{}
	for _, e := range perAppErrs {
		if e != nil {
			errs = append(errs, e)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"failures": failures,
		"errors":   errs,
	})
}

func (s *Server) bulkRerunFailed(w http.ResponseWriter, r *http.Request, me store.User) {
	var req struct {
		Items []struct {
			AppID int64 `json:"app_id"`
			RunID int64 `json:"run_id"`
		} `json:"items"`
	}
	if !readJSONMax(w, r, &req, 32<<10) {
		return
	}
	if len(req.Items) == 0 {
		writeError(w, http.StatusBadRequest, "Select at least one failed run to re-run.")
		return
	}

	type itemResult struct {
		AppID   int64  `json:"app_id"`
		RunID   int64  `json:"run_id"`
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	results := make([]itemResult, 0, len(req.Items))
	okCount := 0
	for _, it := range req.Items {
		if it.AppID <= 0 || it.RunID <= 0 {
			results = append(results, itemResult{AppID: it.AppID, RunID: it.RunID, OK: false, Message: "Invalid app_id or run_id."})
			continue
		}
		app, err := store.GetApp(s.db, it.AppID)
		if err != nil {
			results = append(results, itemResult{AppID: it.AppID, RunID: it.RunID, OK: false, Message: "App not found."})
			continue
		}
		target := app.Owner + "/" + app.Repo + " run " + strconv.FormatInt(it.RunID, 10)
		if !s.canApp(me, app.ID, "", ActionPress) {
			s.record(r, me, "run.rerun_failed", target, store.ResultRefused, "scoped RBAC")
			results = append(results, itemResult{AppID: it.AppID, RunID: it.RunID, OK: false, Message: "Forbidden for this app."})
			continue
		}
		if err := s.gh.RerunFailedJobs(app.Owner, app.Owner, app.Repo, it.RunID); err != nil {
			s.record(r, me, "run.rerun_failed", target, store.ResultFailed, err.Error())
			results = append(results, itemResult{AppID: it.AppID, RunID: it.RunID, OK: false, Message: err.Error()})
			continue
		}
		s.gh.InvalidateRepo(app.Owner, app.Repo)
		s.record(r, me, "run.rerun_failed", target, store.ResultOK, "bulk rerun")
		okCount++
		results = append(results, itemResult{AppID: it.AppID, RunID: it.RunID, OK: true, Message: "Re-run queued"})
	}

	s.broadcastSSE("update", map[string]any{"type": "run_control", "action": "bulk_rerun", "count": okCount})
	writeJSON(w, http.StatusOK, map[string]any{
		"restarted": okCount,
		"results":   results,
	})
}

type matrixDeployButton struct {
	ID            int64  `json:"id"`
	Label         string `json:"label"`
	EnvScope      string `json:"env_scope"`
	Workflow      string `json:"workflow"`
	StrongConfirm bool   `json:"strong_confirm"`
	CanPress      bool   `json:"can_press"`
}

type matrixAppRow struct {
	AppID           int64                `json:"app_id"`
	AppName         string               `json:"app_name"`
	Owner           string               `json:"owner"`
	Repo            string               `json:"repo"`
	URL             string               `json:"url"`
	DefaultBranch   string               `json:"default_branch"`
	LatestRelease   string               `json:"latest_release"`
	PreviousVersion string               `json:"previous_version"`
	AheadOfProd     *int                 `json:"ahead_of_prod,omitempty"`
	CompareURL      string               `json:"compare_url,omitempty"`
	Environments    []environmentView    `json:"environments"`
	DeployButtons   []matrixDeployButton `json:"deploy_buttons"`
	Error           string               `json:"error,omitempty"`
}

func (s *Server) envMatrix(w http.ResponseWriter, r *http.Request, me store.User) {
	allApps, err := store.ListApps(s.db)
	if err != nil {
		serverError(w, "list apps for env matrix", err)
		return
	}
	visible := make([]store.App, 0, len(allApps))
	for _, app := range allApps {
		if s.canApp(me, app.ID, "", ActionView) {
			visible = append(visible, app)
		}
	}

	rows := make([]matrixAppRow, len(visible))
	envSet := map[string]bool{store.EnvStaging: true, store.EnvProduction: true}
	var envMu sync.Mutex
	var wg sync.WaitGroup

	for i, app := range visible {
		wg.Add(1)
		go func() {
			defer wg.Done()
			row := matrixAppRow{
				AppID:         app.ID,
				AppName:       app.Name,
				Owner:         app.Owner,
				Repo:          app.Repo,
				URL:           repoURL(app),
				DefaultBranch: "main",
				Environments:  []environmentView{},
				DeployButtons: []matrixDeployButton{},
			}

			if repoInfo, rerr := s.gh.GetRepo(app.Owner, app.Owner, app.Repo); rerr == nil && repoInfo.DefaultBranch != "" {
				row.DefaultBranch = repoInfo.DefaultBranch
			}
			runs, rerr := s.gh.Runs(app.Owner, app.Owner, app.Repo, 0, "", versionRunsRead)
			if rerr != nil {
				if isGitHubError(rerr) {
					row.Error = rerr.Error()
				} else {
					row.Error = "Could not read workflow runs."
				}
				rows[i] = row
				return
			}
			releases, _ := s.releasesOf(app)
			if len(releases) > 0 {
				row.LatestRelease = releases[0].Tag
			}
			envs := environmentsOf(runs, releases, repoURL(app))
			row.Environments = envs

			envMu.Lock()
			for _, e := range envs {
				envSet[e.Name] = true
			}
			envMu.Unlock()

			var prodEnv *environmentView
			for ei := range envs {
				if envs[ei].Name == store.EnvProduction {
					prodEnv = &envs[ei]
					break
				}
			}
			if prodEnv != nil {
				if goodSHA(prodEnv.Commit) {
					if ahead, cmpURL, cerr := s.gh.CompareCommits(app.Owner, app.Owner, app.Repo, prodEnv.Commit, row.DefaultBranch); cerr == nil {
						row.AheadOfProd = &ahead
						row.CompareURL = cmpURL
					}
				}
				prodNorm := strings.TrimPrefix(prodEnv.Version, "v")
				for _, rel := range releases {
					if strings.TrimPrefix(rel.Tag, "v") != prodNorm {
						row.PreviousVersion = rel.Tag
						break
					}
				}
			} else if len(releases) > 1 {
				row.PreviousVersion = releases[1].Tag
			} else if len(releases) == 1 {
				row.PreviousVersion = releases[0].Tag
			}

			if btns, berr := store.ListButtons(s.db, app.ID); berr == nil {
				for _, b := range btns {
					canPress := s.canApp(me, app.ID, b.EffectiveEnvScope(), ActionPress) && s.canPressApp(me, app.ID, b)
					row.DeployButtons = append(row.DeployButtons, matrixDeployButton{
						ID:            b.ID,
						Label:         b.Label,
						EnvScope:      b.EffectiveEnvScope(),
						Workflow:      b.Workflow,
						StrongConfirm: b.StrongConfirm || b.EffectiveEnvScope() == store.EnvProduction,
						CanPress:      canPress,
					})
				}
			}
			rows[i] = row
		}()
	}
	wg.Wait()

	columns := make([]string, 0, len(envSet))
	for k := range envSet {
		columns = append(columns, k)
	}
	slices.SortFunc(columns, func(a, b string) int {
		if a == store.EnvStaging && b == store.EnvProduction {
			return -1
		}
		if a == store.EnvProduction && b == store.EnvStaging {
			return 1
		}
		return cmp.Compare(a, b)
	})

	freeze, _ := store.GetFreeze(s.db)
	writeJSON(w, http.StatusOK, map[string]any{
		"columns": columns,
		"rows":    rows,
		"freeze":  freeze,
	})
}

func (s *Server) quickRollback(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	var req struct {
		ButtonID       int64  `json:"button_id"`
		Version        string `json:"version"`
		Environment    string `json:"environment"`
		Confirm        string `json:"confirm"`
		OverrideReason string `json:"override_reason"`
	}
	if !readJSONMax(w, r, &req, maxButtonBody) {
		return
	}
	if req.ButtonID < 1 {
		writeError(w, http.StatusBadRequest, "Select a deploy button for rollback.")
		return
	}
	b, err := store.GetButton(s.db, req.ButtonID)
	if err != nil || b.AppID != app.ID {
		writeError(w, http.StatusNotFound, "Deploy button not found on this app.")
		return
	}

	version := strings.TrimSpace(req.Version)
	if version == "" {
		writeError(w, http.StatusBadRequest, "Rollback version is required.")
		return
	}
	env := strings.ToLower(strings.TrimSpace(req.Environment))
	if env == "" {
		env = b.EffectiveEnvScope()
	}

	values := map[string]string{}
	versionBound := false
	for _, in := range b.Inputs {
		if !in.Ask {
			continue
		}
		lname := strings.ToLower(in.Name)
		switch {
		case !versionBound && (lname == "version" || lname == "tag" || lname == "release" || strings.Contains(lname, "version")):
			values[in.Name] = version
			versionBound = true
		case (lname == "env" || lname == "environment") && env != "":
			values[in.Name] = env
		}
	}
	if !versionBound {
		// Fallback to first asked input if named custom (e.g. ref_tag).
		for _, in := range b.Inputs {
			if in.Ask {
				values[in.Name] = version
				versionBound = true
				break
			}
		}
	}

	preq := pressRequest{
		Confirm:        req.Confirm,
		Values:         values,
		OverrideReason: req.OverrideReason,
	}
	forceConfirm := b.EffectiveEnvScope() == store.EnvProduction || env == store.EnvProduction
	s.executeButtonDispatch(w, r, me, app, b, preq, "deploy.rollback", forceConfirm)
}
