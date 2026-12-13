package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"workflow-node/internal/store"
	"workflow-node/internal/workflow"
	"workflow-node/internal/workflow/compiler"
)

// Workflow IR Templates, Sancaaa/pipelines SHA auto-resolution & Bulk PR Apply
// (FN14, OD-59). Admin-only (ActionManageGitHub).

func (s *Server) resolvePipelinesSHA() (tag string, sha string) {
	accounts, err := store.ListAccounts(s.db)
	if err != nil {
		return "", workflow.DefaultPipelinesSHA
	}
	for _, a := range accounts {
		if a.TokenSetAt == 0 {
			continue
		}
		latest := s.readLatestPipelines(a.Login)
		if latest.err == nil && latest.sha != "" {
			return latest.tag, latest.sha
		}
	}
	return "", workflow.DefaultPipelinesSHA
}

func (s *Server) findTemplateSpec(slug string) (workflow.TemplateSpec, bool, error) {
	if tpl, ok := workflow.FindBuiltInTemplate(slug); ok {
		return tpl, true, nil
	}
	rec, err := store.GetWorkflowTemplate(s.db, slug)
	if errors.Is(err, store.ErrNotFound) {
		return workflow.TemplateSpec{}, false, nil
	}
	if err != nil {
		return workflow.TemplateSpec{}, false, err
	}
	return workflow.TemplateSpec{
		Slug:             rec.Slug,
		Name:             rec.Name,
		Description:      rec.Description,
		DefaultFile:      rec.DefaultFile,
		BuiltIn:          false,
		UsesPipelinesSHA: strings.Contains(rec.IRJSON, "{{pipelines_sha}}"),
		Params:           rec.Params,
		IRJSON:           rec.IRJSON,
	}, true, nil
}

func (s *Server) listTemplates(w http.ResponseWriter, r *http.Request, me store.User) {
	custom, err := store.ListWorkflowTemplates(s.db)
	if err != nil {
		serverError(w, "list workflow templates", err)
		return
	}
	tag, sha := s.resolvePipelinesSHA()

	all := workflow.BuiltInTemplates()
	for _, rec := range custom {
		all = append(all, workflow.TemplateSpec{
			Slug:             rec.Slug,
			Name:             rec.Name,
			Description:      rec.Description,
			DefaultFile:      rec.DefaultFile,
			BuiltIn:          false,
			UsesPipelinesSHA: strings.Contains(rec.IRJSON, "{{pipelines_sha}}"),
			Params:           rec.Params,
			IRJSON:           rec.IRJSON,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pipelines_tag": tag,
		"pipelines_sha": sha,
		"templates":     all,
	})
}

func (s *Server) saveTemplate(w http.ResponseWriter, r *http.Request, me store.User) {
	var req struct {
		Slug        string                `json:"slug"`
		Name        string                `json:"name"`
		Description string                `json:"description"`
		DefaultFile string                `json:"default_file"`
		Params      []store.TemplateParam `json:"params"`
		IR          json.RawMessage       `json:"ir"`
	}
	if !readJSONMax(w, r, &req, 256<<10) {
		return
	}
	if _, ok := workflow.FindBuiltInTemplate(strings.ToLower(strings.TrimSpace(req.Slug))); ok {
		writeError(w, http.StatusConflict, "Built-in template slugs cannot be overwritten.")
		return
	}
	ir, err := workflow.ParseIR(req.IR)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		return
	}
	if _, cerr := compiler.Compile(ir); cerr != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": cerr.Error()})
		return
	}
	pretty, _ := json.MarshalIndent(ir, "", "  ")
	rec, err := store.UpsertWorkflowTemplate(s.db, store.WorkflowTemplateRecord{
		Slug:        req.Slug,
		Name:        req.Name,
		Description: req.Description,
		DefaultFile: req.DefaultFile,
		Params:      req.Params,
		IRJSON:      string(pretty),
		UpdatedBy:   me.Username,
	})
	if errors.Is(err, store.ErrInvalidTemplate) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		serverError(w, "save workflow template", err)
		return
	}
	s.record(r, me, "workflow.template.save", rec.Slug, store.ResultOK, rec.DefaultFile)
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) deleteTemplate(w http.ResponseWriter, r *http.Request, me store.User) {
	slug := r.PathValue("name")
	if _, ok := workflow.FindBuiltInTemplate(slug); ok {
		writeError(w, http.StatusBadRequest, "Built-in templates cannot be deleted.")
		return
	}
	if err := store.DeleteWorkflowTemplate(s.db, slug); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Template not found.")
		return
	} else if err != nil {
		serverError(w, "delete workflow template", err)
		return
	}
	s.record(r, me, "workflow.template.remove", slug, store.ResultOK, "")
	w.WriteHeader(http.StatusNoContent)
}

type bulkRequest struct {
	Mode            string            `json:"mode"` // "template" or "bump_pin"
	Slug            string            `json:"slug"`
	File            string            `json:"file"`
	Params          map[string]string `json:"params"`
	MatchPrefix     string            `json:"match_prefix"` // e.g. "Sancaaa/pipelines/.github/workflows/security.yml@"
	NewUses         string            `json:"new_uses"`     // full pinned uses@... or empty to auto-resolve Sancaaa/pipelines
	AppIDs          []int64           `json:"app_ids"`
	OverwriteDrift  bool              `json:"overwrite_drift"`
	ConfirmWarnings bool              `json:"confirm_guardrails_override"`
}

type bulkTargetPlan struct {
	app           store.App
	file          string
	defaultBranch string
	ir            *workflow.WorkflowIR
	compiled      *compiler.CompileResult
	diff          string
	drifted       bool
	readiness     workflow.RepoReadiness
	errMsg        string
}

func rewriteIRUsesPin(ir *workflow.WorkflowIR, matchPrefix, newUses string) (*workflow.WorkflowIR, bool) {
	cp := *ir
	cp.Jobs = make([]workflow.JobIR, len(ir.Jobs))
	changed := false
	for i, j := range ir.Jobs {
		jc := j
		if j.Kind == workflow.JobKindReusableCaller && strings.HasPrefix(j.Uses, matchPrefix) && j.Uses != newUses {
			jc.Uses = newUses
			changed = true
		}
		if len(j.Steps) > 0 {
			jc.Steps = make([]workflow.StepIR, len(j.Steps))
			for si, st := range j.Steps {
				stc := st
				if st.Uses != "" && strings.HasPrefix(st.Uses, matchPrefix) && st.Uses != newUses {
					stc.Uses = newUses
					changed = true
				}
				jc.Steps[si] = stc
			}
		}
		cp.Jobs[i] = jc
	}
	return &cp, changed
}

func (s *Server) buildBulkPlans(req bulkRequest) ([]bulkTargetPlan, string, error) {
	if len(req.AppIDs) == 0 {
		return nil, "", errors.New("Select at least one target app.")
	}
	_, pipelinesSHA := s.resolvePipelinesSHA()

	var baseIR *workflow.WorkflowIR
	var templateFile string
	if req.Mode == "" || req.Mode == "template" {
		tpl, ok, err := s.findTemplateSpec(req.Slug)
		if err != nil {
			return nil, "", err
		}
		if !ok {
			return nil, "", errors.New("Unknown workflow template.")
		}
		rendered, err := workflow.RenderTemplateIR(tpl, req.Params, pipelinesSHA)
		if err != nil {
			return nil, "", err
		}
		baseIR = rendered
		templateFile = strings.TrimSpace(req.File)
		if templateFile == "" {
			templateFile = tpl.DefaultFile
		}
		var ferr error
		templateFile, ferr = cleanWorkflowFilename(templateFile)
		if ferr != nil {
			return nil, "", ferr
		}
	} else if req.Mode == "bump_pin" {
		if strings.TrimSpace(req.MatchPrefix) == "" || !workflow.SHAPinnedUsesRe.MatchString(strings.TrimSpace(req.NewUses)) {
			return nil, "", errors.New("bump_pin requires match_prefix and a 40-char SHA-pinned new_uses value.")
		}
	} else {
		return nil, "", errors.New("mode must be 'template' or 'bump_pin'.")
	}

	plans := []bulkTargetPlan{}
	seen := map[int64]bool{}
	for _, appID := range req.AppIDs {
		if seen[appID] {
			continue
		}
		seen[appID] = true
		app, err := store.GetApp(s.db, appID)
		if err != nil {
			plans = append(plans, bulkTargetPlan{app: store.App{ID: appID, Name: fmt.Sprintf("#%d", appID)}, errMsg: "App not found."})
			continue
		}

		defaultBranch := "main"
		if repoInfo, rerr := s.gh.GetRepo(app.Owner, app.Owner, app.Repo); rerr == nil && repoInfo.DefaultBranch != "" {
			defaultBranch = repoInfo.DefaultBranch
		}
		prot, revs, co, coFound, _ := s.gh.ReadinessProbe(app.Owner, app.Owner, app.Repo, defaultBranch)
		readiness := workflow.BuildReadinessReport(defaultBranch, prot, revs, co, coFound)

		if req.Mode == "" || req.Mode == "template" {
			compiled, cerr := compiler.Compile(baseIR)
			if cerr != nil {
				plans = append(plans, bulkTargetPlan{app: app, file: templateFile, errMsg: cerr.Error()})
				continue
			}
			ghYAML, _, found, _ := s.gh.GetFileContent(app.Owner, app.Owner, app.Repo, ".github/workflows/"+templateFile, defaultBranch)
			diff := ""
			drifted := false
			if found {
				if dr, derr := compiler.DetectManualDrift(".github/workflows/"+templateFile, baseIR, []byte(ghYAML)); derr == nil {
					diff = dr.Diff
					drifted = dr.Drifted
				}
			} else {
				diff = compiler.UnifiedDiff(".github/workflows/"+templateFile, "", compiled.YAMLText)
			}
			plans = append(plans, bulkTargetPlan{
				app:           app,
				file:          templateFile,
				defaultBranch: defaultBranch,
				ir:            baseIR,
				compiled:      compiled,
				diff:          diff,
				drifted:       drifted,
				readiness:     readiness,
			})
		} else {
			// bump_pin across all managed workflow_irs of this app
			records, lerr := store.ListWorkflowIRs(s.db, app.ID)
			if lerr != nil || len(records) == 0 {
				plans = append(plans, bulkTargetPlan{app: app, errMsg: "No managed workflow IRs to bump."})
				continue
			}
			bumpedAny := false
			for _, rec := range records {
				parsed, perr := workflow.ParseIR([]byte(rec.IRJSON))
				if perr != nil {
					continue
				}
				nextIR, changed := rewriteIRUsesPin(parsed, req.MatchPrefix, req.NewUses)
				if !changed {
					continue
				}
				bumpedAny = true
				compiled, cerr := compiler.Compile(nextIR)
				if cerr != nil {
					plans = append(plans, bulkTargetPlan{app: app, file: rec.File, errMsg: cerr.Error()})
					continue
				}
				ghYAML, _, found, _ := s.gh.GetFileContent(app.Owner, app.Owner, app.Repo, ".github/workflows/"+rec.File, defaultBranch)
				diff := compiler.UnifiedDiff(".github/workflows/"+rec.File, ghYAML, compiled.YAMLText)
				drifted := false
				if found {
					if dr, derr := compiler.DetectManualDrift(".github/workflows/"+rec.File, nextIR, []byte(ghYAML)); derr == nil {
						drifted = dr.Drifted
					}
				}
				plans = append(plans, bulkTargetPlan{
					app:           app,
					file:          rec.File,
					defaultBranch: defaultBranch,
					ir:            nextIR,
					compiled:      compiled,
					diff:          diff,
					drifted:       drifted,
					readiness:     readiness,
				})
			}
			if !bumpedAny {
				plans = append(plans, bulkTargetPlan{app: app, errMsg: "No matching pin found in managed workflows."})
			}
		}
	}
	return plans, pipelinesSHA, nil
}

func (s *Server) bulkPreviewTemplates(w http.ResponseWriter, r *http.Request, me store.User) {
	var req bulkRequest
	if !readJSONMax(w, r, &req, 64<<10) {
		return
	}
	plans, sha, err := s.buildBulkPlans(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	type previewItem struct {
		AppID     int64                  `json:"app_id"`
		AppName   string                 `json:"app_name"`
		Repo      string                 `json:"repo"`
		File      string                 `json:"file"`
		IRHash    string                 `json:"ir_hash,omitempty"`
		Diff      string                 `json:"diff,omitempty"`
		Drifted   bool                   `json:"drifted"`
		Readiness workflow.RepoReadiness `json:"readiness"`
		Error     string                 `json:"error,omitempty"`
	}
	out := make([]previewItem, 0, len(plans))
	for _, p := range plans {
		item := previewItem{
			AppID:     p.app.ID,
			AppName:   p.app.Name,
			Repo:      p.app.Owner + "/" + p.app.Repo,
			File:      p.file,
			Diff:      p.diff,
			Drifted:   p.drifted,
			Readiness: p.readiness,
			Error:     p.errMsg,
		}
		if p.compiled != nil {
			item.IRHash = p.compiled.IRHash
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pipelines_sha": sha,
		"previews":      out,
	})
}

func (s *Server) bulkApplyTemplates(w http.ResponseWriter, r *http.Request, me store.User) {
	var req bulkRequest
	if !readJSONMax(w, r, &req, 64<<10) {
		return
	}
	plans, _, err := s.buildBulkPlans(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	type applyItem struct {
		AppID       int64   `json:"app_id"`
		AppName     string  `json:"app_name"`
		File        string  `json:"file"`
		OK          bool    `json:"ok"`
		Message     string  `json:"message"`
		PullRequest any     `json:"pull_request,omitempty"`
	}
	results := make([]applyItem, 0, len(plans))
	okCount := 0

	for _, p := range plans {
		if p.errMsg != "" || p.compiled == nil {
			results = append(results, applyItem{AppID: p.app.ID, AppName: p.app.Name, File: p.file, OK: false, Message: p.errMsg})
			continue
		}
		if !p.readiness.Ready && !req.ConfirmWarnings {
			results = append(results, applyItem{
				AppID: p.app.ID, AppName: p.app.Name, File: p.file, OK: false,
				Message: "Skipped: Repo Readiness warnings require confirm_guardrails_override.",
			})
			continue
		}
		if p.drifted && !req.OverwriteDrift {
			results = append(results, applyItem{
				AppID: p.app.ID, AppName: p.app.Name, File: p.file, OK: false,
				Message: "Skipped: manual drift detected on GitHub (enable overwrite_drift to replace).",
			})
			continue
		}

		prettyIR, _ := json.MarshalIndent(p.ir, "", "  ")
		if _, err := store.UpsertWorkflowIR(s.db, p.app.ID, p.file, string(prettyIR), p.compiled.IRHash, me.Username); err != nil {
			results = append(results, applyItem{AppID: p.app.ID, AppName: p.app.Name, File: p.file, OK: false, Message: "Could not store IR."})
			continue
		}

		stem := strings.TrimSuffix(strings.TrimSuffix(p.file, ".yml"), ".yaml")
		branch := fmt.Sprintf("workflow-node/bulk-%s-%d", stem, s.now().Unix())
		title := fmt.Sprintf("chore(workflows): apply %s to .github/workflows/%s", func() string {
			if req.Mode == "bump_pin" { return "SHA pin update" }
			return req.Slug
		}(), p.file)
		body := fmt.Sprintf("Bulk workflow update from `workflow-node` (`%s`).\n\n```diff\n%s\n```\n", p.compiled.IRHash, p.diff)

		pr, perr := s.gh.CreateWorkflowPR(p.app.Owner, p.app.Owner, p.app.Repo, p.defaultBranch, branch, p.file, p.compiled.YAML, prettyIR, title, body)
		if perr != nil {
			results = append(results, applyItem{AppID: p.app.ID, AppName: p.app.Name, File: p.file, OK: false, Message: perr.Error()})
			continue
		}
		okCount++
		results = append(results, applyItem{
			AppID: p.app.ID, AppName: p.app.Name, File: p.file, OK: true,
			Message: fmt.Sprintf("PR #%d opened", pr.Number), PullRequest: pr,
		})
	}

	s.record(r, me, "workflow.bulk_pr", req.Slug, func() string {
		if okCount == len(results) { return store.ResultOK }
		return store.ResultFailed
	}(), fmt.Sprintf("%d/%d PR(s) opened", okCount, len(results)))
	s.broadcastSSE("update", map[string]any{"type": "workflow_bulk_pr"})

	writeJSON(w, http.StatusOK, map[string]any{
		"opened":  okCount,
		"results": results,
	})
}
