package workflow

import (
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/rhysd/actionlint"
)

// LintFinding describes a single actionlint or security lint problem.
type LintFinding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // "error" or "warning"
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Message  string `json:"message"`
}

// LegacyInspection summarizes an unmanaged GitHub Actions YAML file parsed by
// actionlint (read-only view + security lint + optional IR import draft).
type LegacyInspection struct {
	File        string        `json:"file"`
	Name        string        `json:"name"`
	Managed     bool          `json:"managed"`
	IRHash      string        `json:"ir_hash,omitempty"`
	JobsCount   int           `json:"jobs_count"`
	Findings    []LintFinding `json:"findings"`
	ImportedIR  *WorkflowIR   `json:"imported_ir,omitempty"`
}

var (
	SHAPinnedUsesRe = regexp.MustCompile(`^[^@\s]+@[0-9a-f]{40}$`)
	JobIDRe         = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
	scriptInjectRe  = regexp.MustCompile(`\$\{\{\s*github\.event\.`)
)

// LintYAML runs actionlint.Parse + actionlint.Lint plus zizmor-class security
// checks (unpinned third-party actions, script injection in run:, write-all).
func LintYAML(path string, src []byte) ([]LintFinding, error) {
	findings := []LintFinding{}

	parsed, parseErrs := actionlint.Parse(src)
	if len(parseErrs) > 0 {
		for _, e := range parseErrs {
			findings = append(findings, LintFinding{
				Rule:     "actionlint/" + e.Kind,
				Severity: "error",
				Line:     e.Line,
				Column:   e.Column,
				Message:  e.Message,
			})
		}
		return findings, nil
	}

	linter, err := actionlint.NewLinter(io.Discard, &actionlint.LinterOptions{})
	if err != nil {
		return nil, fmt.Errorf("create actionlint linter: %w", err)
	}
	lintErrs, err := linter.Lint(path, src, nil)
	if err != nil {
		return nil, fmt.Errorf("actionlint.Lint: %w", err)
	}
	for _, e := range lintErrs {
		findings = append(findings, LintFinding{
			Rule:     "actionlint/" + e.Kind,
			Severity: "error",
			Line:     e.Line,
			Column:   e.Column,
			Message:  e.Message,
		})
	}

	if parsed != nil {
		findings = append(findings, securityLintAST(parsed)...)
	}
	return findings, nil
}

func securityLintAST(w *actionlint.Workflow) []LintFinding {
	findings := []LintFinding{}

	if w.Permissions == nil || w.Permissions.All != nil || len(w.Permissions.Scopes) > 0 {
		if w.Permissions != nil && w.Permissions.All != nil && strings.EqualFold(w.Permissions.All.Value, "write-all") {
			pos := w.Permissions.All.Pos
			findings = append(findings, LintFinding{
				Rule:     "security/write-all",
				Severity: "error",
				Line:     pos.Line,
				Column:   pos.Col,
				Message:  "Top-level permissions: write-all is forbidden; declare permissions: {} and least-privilege per-job scopes.",
			})
		}
	}

	jobIDs := make([]string, 0, len(w.Jobs))
	for id := range w.Jobs {
		jobIDs = append(jobIDs, id)
	}
	sort.Strings(jobIDs)

	for _, id := range jobIDs {
		j := w.Jobs[id]
		if j == nil {
			continue
		}
		if j.Permissions != nil && j.Permissions.All != nil && strings.EqualFold(j.Permissions.All.Value, "write-all") {
			pos := j.Permissions.All.Pos
			findings = append(findings, LintFinding{
				Rule:     "security/write-all",
				Severity: "error",
				Line:     pos.Line,
				Column:   pos.Col,
				Message:  fmt.Sprintf("Job %q uses permissions: write-all.", id),
			})
		}
		if j.WorkflowCall != nil && j.WorkflowCall.Uses != nil {
			uses := strings.TrimSpace(j.WorkflowCall.Uses.Value)
			if !strings.HasPrefix(uses, "./") && !SHAPinnedUsesRe.MatchString(uses) {
				pos := j.WorkflowCall.Uses.Pos
				findings = append(findings, LintFinding{
					Rule:     "security/unpinned-uses",
					Severity: "error",
					Line:     pos.Line,
					Column:   pos.Col,
					Message:  fmt.Sprintf("Reusable caller %q must pin a 40-char commit SHA.", uses),
				})
			}
			if j.WorkflowCall.InheritSecrets {
				pos := j.Pos
				findings = append(findings, LintFinding{
					Rule:     "security/secrets-inherit",
					Severity: "error",
					Line:     pos.Line,
					Column:   pos.Col,
					Message:  fmt.Sprintf("Job %q uses secrets: inherit; pass explicit secrets.", id),
				})
			}
		}
		for _, step := range j.Steps {
			if step == nil {
				continue
			}
			if act, ok := step.Exec.(*actionlint.ExecAction); ok && act.Uses != nil {
				uses := strings.TrimSpace(act.Uses.Value)
				if !strings.HasPrefix(uses, "./") && !strings.HasPrefix(uses, "docker://") && !SHAPinnedUsesRe.MatchString(uses) {
					findings = append(findings, LintFinding{
						Rule:     "security/unpinned-uses",
						Severity: "error",
						Line:     act.Uses.Pos.Line,
						Column:   act.Uses.Pos.Col,
						Message:  fmt.Sprintf("Action %q in job %q must be pinned to a 40-char commit SHA.", uses, id),
					})
				}
			}
			if run, ok := step.Exec.(*actionlint.ExecRun); ok && run.Run != nil {
				if scriptInjectRe.MatchString(run.Run.Value) {
					findings = append(findings, LintFinding{
						Rule:     "security/script-injection",
						Severity: "error",
						Line:     run.Run.Pos.Line,
						Column:   run.Run.Pos.Col,
						Message:  fmt.Sprintf("Untrusted github.event.* expression in run: of job %q; bind via env: instead.", id),
					})
				}
			}
		}
	}
	return findings
}

// InspectLegacyWorkflow parses an unmanaged GitHub Actions YAML file using
// actionlint, checks security findings, and builds a best-effort WorkflowIR
// draft for import into the Canvas Designer.
func InspectLegacyWorkflow(file string, src []byte, existingHash string) (*LegacyInspection, error) {
	findings, err := LintYAML(".github/workflows/"+file, src)
	if err != nil {
		return nil, err
	}
	parsed, parseErrs := actionlint.Parse(src)
	report := &LegacyInspection{
		File:     file,
		Managed:  existingHash != "",
		IRHash:   existingHash,
		Findings: findings,
	}
	if parsed == nil || len(parseErrs) > 0 {
		return report, nil
	}
	if parsed.Name != nil {
		report.Name = parsed.Name.Value
	}
	report.JobsCount = len(parsed.Jobs)

	draft := &WorkflowIR{
		SchemaVersion: CurrentSchemaVersion,
		Name:          report.Name,
		Permissions:   map[string]string{},
		On:            TriggerIR{},
		Jobs:          make([]JobIR, 0, len(parsed.Jobs)),
	}
	if draft.Name == "" {
		draft.Name = strings.TrimSuffix(strings.TrimSuffix(file, ".yml"), ".yaml")
	}
	for _, ev := range parsed.On {
		switch e := ev.(type) {
		case *actionlint.WebhookEvent:
			if e.Hook != nil && e.Hook.Value == "push" {
				bt := &BranchTriggerIR{}
				if e.Branches != nil {
					for _, b := range e.Branches.Values {
						if b != nil {
							bt.Branches = append(bt.Branches, b.Value)
						}
					}
				}
				draft.On.Push = bt
			}
			if e.Hook != nil && e.Hook.Value == "pull_request" {
				bt := &BranchTriggerIR{}
				if e.Branches != nil {
					for _, b := range e.Branches.Values {
						if b != nil {
							bt.Branches = append(bt.Branches, b.Value)
						}
					}
				}
				draft.On.PullRequest = bt
			}
		case *actionlint.WorkflowDispatchEvent:
			draft.On.WorkflowDispatch = &WorkflowDispatchIR{}
			draft.ButtonReady = true
		case *actionlint.ScheduledEvent:
			for _, c := range e.Schedules {
				if c.Cron != nil {
					draft.On.Schedule = append(draft.On.Schedule, ScheduleIR{Cron: c.Cron.Value})
				}
			}
		}
	}

	jobIDs := make([]string, 0, len(parsed.Jobs))
	for id := range parsed.Jobs {
		jobIDs = append(jobIDs, id)
	}
	sort.Strings(jobIDs)

	for _, id := range jobIDs {
		j := parsed.Jobs[id]
		if j == nil {
			continue
		}
		jir := JobIR{
			ID:          id,
			Permissions: map[string]string{},
		}
		if j.Name != nil {
			jir.Name = j.Name.Value
		}
		for _, dep := range j.Needs {
			jir.Needs = append(jir.Needs, dep.Value)
		}
		if j.If != nil {
			jir.If = j.If.Value
		}
		if j.Permissions != nil {
			for k, s := range j.Permissions.Scopes {
				if s.Value != nil {
					jir.Permissions[k] = s.Value.Value
				}
			}
		}
		if j.WorkflowCall != nil {
			jir.Kind = JobKindReusableCaller
			if j.WorkflowCall.Uses != nil {
				jir.Uses = j.WorkflowCall.Uses.Value
			}
		} else {
			jir.Kind = JobKindSteps
			if j.RunsOn != nil && len(j.RunsOn.Labels) > 0 {
				jir.RunsOn = j.RunsOn.Labels[0].Value
			}
			if jir.RunsOn == "" {
				jir.RunsOn = "ubuntu-latest"
			}
			for _, st := range j.Steps {
				if st == nil {
					continue
				}
				sir := StepIR{}
				if st.ID != nil {
					sir.ID = st.ID.Value
				}
				if st.Name != nil {
					sir.Name = st.Name.Value
				}
				if act, ok := st.Exec.(*actionlint.ExecAction); ok && act.Uses != nil {
					sir.Uses = act.Uses.Value
					if len(act.Inputs) > 0 {
						sir.With = map[string]string{}
						for k, v := range act.Inputs {
							if v.Value != nil {
								sir.With[k] = v.Value.Value
							}
						}
					}
				}
				if run, ok := st.Exec.(*actionlint.ExecRun); ok && run.Run != nil {
					sir.Run = run.Run.Value
				}
				if sir.Uses != "" || sir.Run != "" {
					jir.Steps = append(jir.Steps, sir)
				}
			}
		}
		draft.Jobs = append(draft.Jobs, jir)
	}
	report.ImportedIR = draft
	return report, nil
}
