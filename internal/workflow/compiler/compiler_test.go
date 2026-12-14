package compiler

import (
	"bytes"
	"strings"
	"testing"

	"workflow-node/internal/workflow"
)

const (
	testCheckoutSHA = "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683"
	testSecuritySHA = "Sancaaa/pipelines/.github/workflows/security.yml@3f9c2ab0123456789abcdef0123456789abcdef0"
)

func sampleValidIR() *workflow.WorkflowIR {
	return &workflow.WorkflowIR{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          "CI & Security",
		ButtonReady:   true,
		Permissions:   map[string]string{},
		On: workflow.TriggerIR{
			Push: &workflow.BranchTriggerIR{Branches: []string{"main"}},
			WorkflowDispatch: &workflow.WorkflowDispatchIR{
				Inputs: map[string]workflow.DispatchInputIR{
					"environment": {
						Description: "Target environment",
						Type:        "choice",
						Required:    true,
						Default:     "staging",
						Options:     []string{"staging", "production"},
					},
				},
			},
		},
		Jobs: []workflow.JobIR{
			{
				ID:          "security",
				Name:        "Shared Security Scan",
				Kind:        workflow.JobKindReusableCaller,
				Permissions: map[string]string{"contents": "read", "security-events": "write"},
				Uses:        testSecuritySHA,
				With:        map[string]string{"target": "api"},
			},
			{
				ID:             "build",
				Name:           "Build & Test",
				Kind:           workflow.JobKindSteps,
				Needs:          []string{"security"},
				RunsOn:         "ubuntu-latest",
				Permissions:    map[string]string{"contents": "read"},
				TimeoutMinutes: 15,
				Steps: []workflow.StepIR{
					{Name: "Checkout", Uses: testCheckoutSHA},
					{Name: "Test", Run: "go test ./..."},
				},
			},
		},
	}
}

func TestCompileDeterministicAndDriftDetection(t *testing.T) {
	t.Parallel()
	ir1 := sampleValidIR()
	ir2 := sampleValidIR()
	ir2.Layout = map[string]workflow.PosIR{"build": {X: 300, Y: 100}}

	res1, err := Compile(ir1)
	if err != nil {
		t.Fatalf("Compile 1: %v", err)
	}
	res2, err := Compile(ir2)
	if err != nil {
		t.Fatalf("Compile 2: %v", err)
	}
	if res1.IRHash != res2.IRHash || !bytes.Equal(res1.YAML, res2.YAML) {
		t.Fatal("expected deterministic compile regardless of layout coordinates")
	}
	if !strings.Contains(res1.YAMLText, "permissions: {}") || !strings.Contains(res1.YAMLText, "request_id:") {
		t.Fatalf("missing permissions: {} or request_id injection:\n%s", res1.YAMLText)
	}

	// Drift check passes on identical YAML.
	cleanDrift, err := DetectManualDrift(".github/workflows/ci.yml", ir1, res1.YAML)
	if err != nil || cleanDrift.Drifted {
		t.Fatalf("unexpected drift: %+v, err=%v", cleanDrift, err)
	}

	// Manual edit triggers drifted=true + unified diff.
	edited := strings.Replace(res1.YAMLText, "go test ./...", "go test -race ./...", 1)
	manualDrift, err := DetectManualDrift(".github/workflows/ci.yml", ir1, []byte(edited))
	if err != nil || !manualDrift.Drifted || !strings.Contains(manualDrift.Diff, "-        run: go test -race ./...") {
		t.Fatalf("expected manual drift diff, got: %+v err=%v", manualDrift, err)
	}
}

func TestCompileRejectsUnsafeConstructs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*workflow.WorkflowIR)
	}{
		{
			name: "mutable tag",
			mutate: func(ir *workflow.WorkflowIR) {
				ir.Jobs[1].Steps[0].Uses = "actions/checkout@v4"
			},
		},
		{
			name: "top-level write-all",
			mutate: func(ir *workflow.WorkflowIR) {
				ir.Permissions = map[string]string{"write-all": "write-all"}
			},
		},
		{
			name: "job write-all",
			mutate: func(ir *workflow.WorkflowIR) {
				ir.Jobs[1].Permissions = map[string]string{"write-all": "write-all"}
			},
		},
		{
			name: "script injection",
			mutate: func(ir *workflow.WorkflowIR) {
				ir.Jobs[1].Steps[1].Run = "echo ${{ github.event.issue.title }}"
			},
		},
		{
			name: "secrets inherit",
			mutate: func(ir *workflow.WorkflowIR) {
				ir.Jobs[0].Secrets = map[string]string{"inherit": "inherit"}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir := sampleValidIR()
			tc.mutate(ir)
			if _, err := Compile(ir); err == nil {
				t.Errorf("%s: expected Compile error, got nil", tc.name)
			}
		})
	}
}

func TestGuardrailsAndLegacyInspection(t *testing.T) {
	t.Parallel()
	r1 := workflow.BuildReadinessReport("main", false, 0, "", false)
	if r1.Ready || len(r1.Warnings) != 2 {
		t.Fatalf("unexpected readiness report: %+v", r1)
	}
	co := workflow.BootstrapCodeownersContent("Sancaaa")
	r2 := workflow.BuildReadinessReport("main", true, 1, co, true)
	if !r2.Ready || len(r2.Warnings) != 0 {
		t.Fatalf("expected ready report with bootstrapped CODEOWNERS, got: %+v", r2)
	}

	legacyYAML := []byte("name: Legacy\non: [push]\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n")
	insp, err := workflow.InspectLegacyWorkflow("legacy.yml", legacyYAML, "")
	if err != nil {
		t.Fatal(err)
	}
	if insp.Managed || insp.JobsCount != 1 || len(insp.Findings) == 0 {
		t.Fatalf("expected unpinned finding on legacy YAML, got: %+v", insp)
	}
}
