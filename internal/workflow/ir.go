// Package workflow models the typed Workflow Intermediate Representation (IR),
// security linter, actionlint integration, and Repo Readiness checks (FN13, OD-59).
package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const CurrentSchemaVersion = 1

// JobKind distinguishes step-based jobs from reusable workflow caller jobs.
type JobKind string

const (
	JobKindSteps          JobKind = "steps"
	JobKindReusableCaller JobKind = "reusable_caller"
)

// WorkflowIR is the typed Intermediate Representation edited by the Canvas
// Designer and compiled deterministically into .github/workflows/<file>.yml.
type WorkflowIR struct {
	SchemaVersion int               `json:"schema_version"`
	Name          string            `json:"name"`
	RunName       string            `json:"run_name,omitempty"`
	ButtonReady   bool              `json:"button_ready,omitempty"`
	Permissions   map[string]string `json:"permissions,omitempty"`
	Concurrency   *ConcurrencyIR    `json:"concurrency,omitempty"`
	On            TriggerIR         `json:"on"`
	Env           map[string]string `json:"env,omitempty"`
	Jobs          []JobIR           `json:"jobs"`
	Layout        map[string]PosIR  `json:"layout,omitempty"`
}

type TriggerIR struct {
	Push             *BranchTriggerIR    `json:"push,omitempty"`
	PullRequest      *BranchTriggerIR    `json:"pull_request,omitempty"`
	Schedule         []ScheduleIR        `json:"schedule,omitempty"`
	WorkflowDispatch *WorkflowDispatchIR `json:"workflow_dispatch,omitempty"`
}

type BranchTriggerIR struct {
	Branches []string `json:"branches,omitempty"`
}

type ScheduleIR struct {
	Cron string `json:"cron"`
}

type WorkflowDispatchIR struct {
	Inputs map[string]DispatchInputIR `json:"inputs,omitempty"`
}

type DispatchInputIR struct {
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Default     string   `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"`
}

type ConcurrencyIR struct {
	Group            string `json:"group"`
	CancelInProgress bool   `json:"cancel_in_progress"`
}

type JobIR struct {
	ID             string            `json:"id"`
	Name           string            `json:"name,omitempty"`
	Kind           JobKind           `json:"kind"`
	Needs          []string          `json:"needs,omitempty"`
	If             string            `json:"if,omitempty"`
	RunsOn         string            `json:"runs_on,omitempty"`
	Permissions    map[string]string `json:"permissions,omitempty"`
	TimeoutMinutes int               `json:"timeout_minutes,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	Uses           string            `json:"uses,omitempty"`
	With           map[string]string `json:"with,omitempty"`
	Secrets        map[string]string `json:"secrets,omitempty"`
	Steps          []StepIR          `json:"steps,omitempty"`
}

type StepIR struct {
	ID               string            `json:"id,omitempty"`
	Name             string            `json:"name,omitempty"`
	If               string            `json:"if,omitempty"`
	Uses             string            `json:"uses,omitempty"`
	With             map[string]string `json:"with,omitempty"`
	Run              string            `json:"run,omitempty"`
	Shell            string            `json:"shell,omitempty"`
	WorkingDirectory string            `json:"working_directory,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
}

// PosIR holds canvas coordinates; excluded from semantic ir_hash so dragging
// nodes visually never causes workflow YAML drift.
type PosIR struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ParseIR decodes IR JSON strictly (rejecting unknown fields and trailing data).
func ParseIR(data []byte) (*WorkflowIR, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var ir WorkflowIR
	if err := dec.Decode(&ir); err != nil {
		return nil, fmt.Errorf("parse IR JSON: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("parse IR JSON: unexpected trailing data")
	}
	if ir.SchemaVersion != CurrentSchemaVersion {
		return nil, fmt.Errorf("unsupported schema_version %d (want %d)", ir.SchemaVersion, CurrentSchemaVersion)
	}
	return &ir, nil
}

// ComputeIRHash returns a deterministic "sha256:<hex>" digest of the semantic IR
// (excluding visual canvas layout coordinates).
func ComputeIRHash(ir *WorkflowIR) (string, error) {
	if ir == nil {
		return "", errors.New("compute IR hash: nil IR")
	}
	semantic := *ir
	semantic.Layout = nil

	canonical, err := json.Marshal(semantic)
	if err != nil {
		return "", fmt.Errorf("marshal canonical IR: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
