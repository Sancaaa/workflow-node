package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"

	"workflow-node/internal/store"
	"workflow-node/internal/workflow"
	"workflow-node/internal/workflow/compiler"
)

// Workflow IR, 3-domain Compiler, Manual Drift & PR Escalation API (FN13, OD-59).

type designerWorkflowView struct {
	File        string                     `json:"file"`
	Managed     bool                       `json:"managed"`
	IRHash      string                     `json:"ir_hash,omitempty"`
	IR          *workflow.WorkflowIR       `json:"ir,omitempty"`
	Compiled    *compiler.CompileResult    `json:"compiled,omitempty"`
	Drift       *compiler.DriftReport      `json:"drift,omitempty"`
	Inspection  *workflow.LegacyInspection `json:"inspection,omitempty"`
	GitHubYAML  string                     `json:"github_yaml,omitempty"`
	UpdatedAt   int64                      `json:"updated_at,omitempty"`
	UpdatedBy   string                     `json:"updated_by,omitempty"`
}

func cleanWorkflowFilename(raw string) (string, error) {
	clean, err := store.CleanWorkflowFile(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if path.Base(clean) != clean {
		return "", errors.New("workflow filename cannot contain path separators")
	}
	return clean, nil
}

func (s *Server) workflowDesigner(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	if !s.canApp(me, app.ID, "", ActionView) {
		writeError(w, http.StatusForbidden, "Your role does not allow access to this app.")
		return
	}

	records, err := store.ListWorkflowIRs(s.db, app.ID)
	if err != nil {
		serverError(w, "list workflow IRs", err)
		return
	}
	byFile := map[string]store.WorkflowIRRecord{}
	for _, rec := range records {
		byFile[rec.File] = rec
	}

	defaultBranch := "main"
	if repoInfo, err := s.gh.GetRepo(app.Owner, app.Owner, app.Repo); err == nil && repoInfo.DefaultBranch != "" {
		defaultBranch = repoInfo.DefaultBranch
	}

	var readiness *workflow.RepoReadiness
	if prot, revs, co, coFound, rerr := s.gh.ReadinessProbe(app.Owner, app.Owner, app.Repo, defaultBranch); rerr == nil {
		rep := workflow.BuildReadinessReport(defaultBranch, prot, revs, co, coFound)
		readiness = &rep
	}

	remoteFiles, _ := s.gh.ListWorkflowFiles(app.Owner, app.Owner, app.Repo, defaultBranch)
	fileSet := map[string]bool{}
	orderedFiles := make([]string, 0, len(records)+len(remoteFiles))
	for _, rec := range records {
		if !fileSet[rec.File] {
			fileSet[rec.File] = true
			orderedFiles = append(orderedFiles, rec.File)
		}
	}
	for _, rf := range remoteFiles {
		if !fileSet[rf] {
			fileSet[rf] = true
			orderedFiles = append(orderedFiles, rf)
		}
	}

	items := make([]designerWorkflowView, 0, len(orderedFiles))
	for _, file := range orderedFiles {
		item := designerWorkflowView{File: file}
		rec, hasDB := byFile[file]

		ghYAML, _, ghFound, _ := s.gh.GetFileContent(app.Owner, app.Owner, app.Repo, ".github/workflows/"+file, defaultBranch)
		if ghFound {
			item.GitHubYAML = ghYAML
		}

		if hasDB {
			item.Managed = true
			item.IRHash = rec.IRHash
			item.UpdatedAt = rec.UpdatedAt
			item.UpdatedBy = rec.UpdatedBy
			if parsed, perr := workflow.ParseIR([]byte(rec.IRJSON)); perr == nil {
				item.IR = parsed
				if compiled, cerr := compiler.Compile(parsed); cerr == nil {
					item.Compiled = compiled
				}
				if ghFound {
					if drift, derr := compiler.DetectManualDrift(".github/workflows/"+file, parsed, []byte(ghYAML)); derr == nil {
						item.Drift = drift
					}
				}
			}
		} else if ghFound {
			actualHash, _ := compiler.ExtractIRHash([]byte(ghYAML))
			if insp, ierr := workflow.InspectLegacyWorkflow(file, []byte(ghYAML), actualHash); ierr == nil {
				item.Inspection = insp
			}
		}
		items = append(items, item)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"app":            infoOf(app),
		"default_branch": defaultBranch,
		"readiness":      readiness,
		"workflows":      items,
	})
}

func (s *Server) compileWorkflowIR(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	if !s.canApp(me, app.ID, "", ActionView) {
		writeError(w, http.StatusForbidden, "Your role does not allow access to this app.")
		return
	}
	var req struct {
		File string          `json:"file"`
		IR   json.RawMessage `json:"ir"`
	}
	if !readJSONMax(w, r, &req, 256<<10) {
		return
	}
	file, err := cleanWorkflowFilename(req.File)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ir, err := workflow.ParseIR(req.IR)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    err.Error(),
			"findings": []workflow.LintFinding{},
		})
		return
	}
	compiled, cerr := compiler.Compile(ir)
	if cerr != nil {
		findings := []workflow.LintFinding{}
		if compiled != nil && compiled.Findings != nil {
			findings = compiled.Findings
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    cerr.Error(),
			"findings": findings,
		})
		return
	}

	defaultBranch := "main"
	if repoInfo, err := s.gh.GetRepo(app.Owner, app.Owner, app.Repo); err == nil && repoInfo.DefaultBranch != "" {
		defaultBranch = repoInfo.DefaultBranch
	}
	var drift *compiler.DriftReport
	if ghYAML, _, found, gerr := s.gh.GetFileContent(app.Owner, app.Owner, app.Repo, ".github/workflows/"+file, defaultBranch); gerr == nil && found {
		drift, _ = compiler.DetectManualDrift(".github/workflows/"+file, ir, []byte(ghYAML))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"file":     file,
		"compiled": compiled,
		"drift":    drift,
	})
}

func (s *Server) saveWorkflowIR(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	if !s.canApp(me, app.ID, "", ActionManageApp) {
		writeError(w, http.StatusForbidden, "Your role does not allow saving workflow IR for this app.")
		return
	}
	var req struct {
		File string          `json:"file"`
		IR   json.RawMessage `json:"ir"`
	}
	if !readJSONMax(w, r, &req, 256<<10) {
		return
	}
	file, err := cleanWorkflowFilename(req.File)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ir, err := workflow.ParseIR(req.IR)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	compiled, err := compiler.Compile(ir)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    err.Error(),
			"findings": func() []workflow.LintFinding { if compiled != nil { return compiled.Findings }; return []workflow.LintFinding{} }(),
		})
		return
	}

	prettyIR, err := json.MarshalIndent(ir, "", "  ")
	if err != nil {
		serverError(w, "encode workflow IR", err)
		return
	}
	rec, err := store.UpsertWorkflowIR(s.db, app.ID, file, string(prettyIR), compiled.IRHash, me.Username)
	if err != nil {
		serverError(w, "save workflow IR", err)
		return
	}
	s.record(r, me, "workflow.ir.save", app.Name+" / "+file, store.ResultOK, compiled.IRHash)
	writeJSON(w, http.StatusOK, map[string]any{
		"record":   rec,
		"compiled": compiled,
	})
}

func (s *Server) openWorkflowPR(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	if !s.canApp(me, app.ID, "", ActionManageApp) {
		writeError(w, http.StatusForbidden, "Your role does not allow opening workflow PRs for this app.")
		return
	}
	var req struct {
		File               string          `json:"file"`
		IR                 json.RawMessage `json:"ir"`
		ConfirmGuardrails  bool            `json:"confirm_guardrails_override"`
		OverwriteDrift     bool            `json:"overwrite_drift"`
	}
	if !readJSONMax(w, r, &req, 256<<10) {
		return
	}
	file, err := cleanWorkflowFilename(req.File)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ir, err := workflow.ParseIR(req.IR)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		return
	}
	compiled, err := compiler.Compile(ir)
	if err != nil {
		findings := []workflow.LintFinding{}
		if compiled != nil && compiled.Findings != nil {
			findings = compiled.Findings
		}
		s.record(r, me, "workflow.pr.open", app.Name+" / "+file, store.ResultRefused, "lint failed: "+err.Error())
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    err.Error(),
			"findings": findings,
		})
		return
	}

	repoInfo, err := s.gh.GetRepo(app.Owner, app.Owner, app.Repo)
	if err != nil {
		githubFailure(w, "read repository info", err)
		return
	}
	defaultBranch := repoInfo.DefaultBranch
	if defaultBranch == "" {
		defaultBranch = "main"
	}

	// Check manual drift against current default branch YAML on GitHub.
	var diffText string
	ghYAML, _, found, gerr := s.gh.GetFileContent(app.Owner, app.Owner, app.Repo, ".github/workflows/"+file, defaultBranch)
	if gerr != nil {
		githubFailure(w, "check existing workflow on GitHub", gerr)
		return
	}
	if found {
		drift, derr := compiler.DetectManualDrift(".github/workflows/"+file, ir, []byte(ghYAML))
		if derr == nil && drift.Drifted {
			diffText = drift.Diff
			if !req.OverwriteDrift {
				s.record(r, me, "workflow.pr.open", app.Name+" / "+file, store.ResultRefused, "manual drift detected")
				writeJSON(w, http.StatusConflict, map[string]any{
					"error": "Manual edits detected on GitHub (.github/workflows/" + file + "). Review the unified diff and confirm overwrite before opening a PR.",
					"drift": drift,
				})
				return
			}
		}
	} else {
		diffText = compiler.UnifiedDiff(".github/workflows/"+file, "", compiled.YAMLText)
	}

	// Check Repo Readiness Guardrails (Branch Protection / CODEOWNERS).
	prot, revs, co, coFound, rerr := s.gh.ReadinessProbe(app.Owner, app.Owner, app.Repo, defaultBranch)
	if rerr != nil {
		githubFailure(w, "check repository readiness", rerr)
		return
	}
	readiness := workflow.BuildReadinessReport(defaultBranch, prot, revs, co, coFound)
	if !readiness.Ready {
		if !req.ConfirmGuardrails {
			s.record(r, me, "workflow.pr.open", app.Name+" / "+file, store.ResultRefused, "repo readiness warnings require admin confirmation")
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":     "Repository guardrails have warnings. Explicit admin confirmation is required before opening this PR.",
				"readiness": readiness,
			})
			return
		}
		if !can(me, ActionManageGitHub) {
			s.record(r, me, "workflow.pr.open", app.Name+" / "+file, store.ResultRefused, "guardrail confirmation requires global admin")
			writeError(w, http.StatusForbidden, "Only a global admin may confirm opening a PR with Repo Readiness warnings.")
			return
		}
		s.record(r, me, "workflow.pr.guardrail_override", app.Name+" / "+file, store.ResultOK,
			strings.Join(readiness.Warnings, "; "))
	}

	prettyIR, err := json.MarshalIndent(ir, "", "  ")
	if err != nil {
		serverError(w, "encode workflow IR", err)
		return
	}
	if _, err := store.UpsertWorkflowIR(s.db, app.ID, file, string(prettyIR), compiled.IRHash, me.Username); err != nil {
		serverError(w, "save workflow IR", err)
		return
	}

	stem := strings.TrimSuffix(strings.TrimSuffix(file, ".yml"), ".yaml")
	branchName := fmt.Sprintf("workflow-node/%s-%d", stem, s.now().Unix())
	title := fmt.Sprintf("chore(workflows): update .github/workflows/%s", file)
	prBody := fmt.Sprintf(
		"Generated by `workflow-node` (`%s`).\n\n- `actionlint`: 0 errors\n- Top-level `permissions: {}` with per-job least-privilege\n\n```diff\n%s\n```\n",
		compiled.IRHash, diffText,
	)

	pr, err := s.gh.CreateWorkflowPR(app.Owner, app.Owner, app.Repo, defaultBranch, branchName, file, compiled.YAML, prettyIR, title, prBody)
	if err != nil {
		githubFailure(w, "open workflow pull request", err)
		return
	}
	s.record(r, me, "workflow.pr.open", app.Name+" / "+file, store.ResultOK,
		fmt.Sprintf("PR #%d branch %s %s", pr.Number, branchName, pr.HTMLURL))
	s.broadcastSSE("update", map[string]any{"type": "workflow_pr", "app_id": app.ID, "file": file, "pr_number": pr.Number})
	writeJSON(w, http.StatusCreated, map[string]any{
		"pull_request": pr,
		"ir_hash":      compiled.IRHash,
	})
}

func (s *Server) bootstrapGuardrailsPR(w http.ResponseWriter, r *http.Request, me store.User) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	if !s.canApp(me, app.ID, "", ActionManageApp) {
		writeError(w, http.StatusForbidden, "Your role does not allow bootstrapping guardrails on this app.")
		return
	}
	repoInfo, err := s.gh.GetRepo(app.Owner, app.Owner, app.Repo)
	if err != nil {
		githubFailure(w, "read repository info", err)
		return
	}
	defaultBranch := repoInfo.DefaultBranch
	if defaultBranch == "" {
		defaultBranch = "main"
	}

	branchName := fmt.Sprintf("workflow-node/codeowners-%d", s.now().Unix())
	codeowners := workflow.BootstrapCodeownersContent(app.Owner)
	pr, err := s.gh.CreateGuardrailsPR(app.Owner, app.Owner, app.Repo, defaultBranch, branchName, codeowners)
	if err != nil {
		githubFailure(w, "open CODEOWNERS pull request", err)
		return
	}
	s.record(r, me, "workflow.guardrails.pr", app.Name, store.ResultOK, fmt.Sprintf("PR #%d %s", pr.Number, pr.HTMLURL))
	writeJSON(w, http.StatusCreated, map[string]any{"pull_request": pr})
}
