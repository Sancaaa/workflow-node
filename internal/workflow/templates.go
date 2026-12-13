package workflow

import (
	"encoding/json"
	"fmt"
	"strings"

	"workflow-node/internal/store"
)

// Built-in SHA-pinned Workflow IR templates (FN14, OD-59).
// Every third-party action uses a 40-char commit SHA, top-level permissions: {},
// and least-privilege per-job permissions.

const (
	CheckoutSHA         = "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683"
	SetupGoSHA          = "actions/setup-go@0aaccfd150d50cca658a8764bf76e95a43cb7733"
	SetupNodeSHA        = "actions/setup-node@49933ea5288caeca8642d1e84afbd3f7d6820020"
	SetupJavaSHA        = "actions/setup-java@c5195efecf7bdfc987ee8bae7a71cb8b1ff52100"
	DockerLoginSHA      = "docker/login-action@74a5d142397b4f367a81961eba4e8cd7edddf772"
	DockerMetaSHA       = "docker/metadata-action@902fa8ec7d6ecbf8d84d53820b23c9d804628345"
	DockerBuildSHA      = "docker/build-push-action@14487ce63c7a62a4a324b0b37086c9586a195870"
	DefaultPipelinesSHA = "3f9c2ab0123456789abcdef0123456789abcdef0"
)

type TemplateSpec struct {
	Slug             string                `json:"slug"`
	Name             string                `json:"name"`
	Description      string                `json:"description"`
	DefaultFile      string                `json:"default_file"`
	BuiltIn          bool                  `json:"built_in"`
	UsesPipelinesSHA bool                  `json:"uses_pipelines_sha"`
	Params           []store.TemplateParam `json:"params"`
	IRJSON           string                `json:"ir_json"`
}

func marshalTemplateIR(ir WorkflowIR) string {
	b, _ := json.MarshalIndent(ir, "", "  ")
	return string(b)
}

// BuiltInTemplates returns the 7 standard parameterized IR templates.
func BuiltInTemplates() []TemplateSpec {
	return []TemplateSpec{
		{
			Slug:        "ci-go",
			Name:        "Go CI (vet & race tests)",
			Description: "Runs go vet and go test -race on push, PR, and manual dispatch.",
			DefaultFile: "ci-go.yml",
			BuiltIn:     true,
			Params: []store.TemplateParam{
				{Name: "go_version", Label: "Go version", Default: "1.24"},
			},
			IRJSON: marshalTemplateIR(WorkflowIR{
				SchemaVersion: CurrentSchemaVersion,
				Name:          "Go CI",
				ButtonReady:   true,
				Permissions:   map[string]string{},
				On: TriggerIR{
					Push:        &BranchTriggerIR{Branches: []string{"main"}},
					PullRequest: &BranchTriggerIR{Branches: []string{"main"}},
				},
				Jobs: []JobIR{
					{
						ID:          "test",
						Name:        "Vet & Test",
						Kind:        JobKindSteps,
						RunsOn:      "ubuntu-latest",
						Permissions: map[string]string{"contents": "read"},
						Steps: []StepIR{
							{Name: "Checkout", Uses: CheckoutSHA},
							{Name: "Setup Go", Uses: SetupGoSHA, With: map[string]string{"go-version": "{{param.go_version}}"}},
							{Name: "Vet & Test", Run: "go vet ./... && go test -race ./..."},
						},
					},
				},
			}),
		},
		{
			Slug:        "ci-node",
			Name:        "Node / Vite CI",
			Description: "Installs npm dependencies and builds static assets cleanly.",
			DefaultFile: "ci-node.yml",
			BuiltIn:     true,
			Params: []store.TemplateParam{
				{Name: "node_version", Label: "Node version", Default: "22"},
				{Name: "build_cmd", Label: "Build command", Default: "npm run build"},
			},
			IRJSON: marshalTemplateIR(WorkflowIR{
				SchemaVersion: CurrentSchemaVersion,
				Name:          "Node CI",
				ButtonReady:   true,
				Permissions:   map[string]string{},
				On: TriggerIR{
					Push:        &BranchTriggerIR{Branches: []string{"main"}},
					PullRequest: &BranchTriggerIR{Branches: []string{"main"}},
				},
				Jobs: []JobIR{
					{
						ID:          "build",
						Name:        "Install & Build",
						Kind:        JobKindSteps,
						RunsOn:      "ubuntu-latest",
						Permissions: map[string]string{"contents": "read"},
						Steps: []StepIR{
							{Name: "Checkout", Uses: CheckoutSHA},
							{Name: "Setup Node", Uses: SetupNodeSHA, With: map[string]string{"node-version": "{{param.node_version}}"}},
							{Name: "Install & Build", Run: "npm ci && {{param.build_cmd}}"},
						},
					},
				},
			}),
		},
		{
			Slug:        "ci-android",
			Name:        "Android CI",
			Description: "Runs Gradle unit tests and Android lint with JDK 17.",
			DefaultFile: "ci-android.yml",
			BuiltIn:     true,
			Params: []store.TemplateParam{
				{Name: "java_version", Label: "Java version", Default: "17"},
				{Name: "gradle_task", Label: "Gradle task", Default: "testDebugUnitTest lintDebug"},
			},
			IRJSON: marshalTemplateIR(WorkflowIR{
				SchemaVersion: CurrentSchemaVersion,
				Name:          "Android CI",
				ButtonReady:   true,
				Permissions:   map[string]string{},
				On: TriggerIR{
					Push:        &BranchTriggerIR{Branches: []string{"main"}},
					PullRequest: &BranchTriggerIR{Branches: []string{"main"}},
				},
				Jobs: []JobIR{
					{
						ID:          "android",
						Name:        "Gradle Test & Lint",
						Kind:        JobKindSteps,
						RunsOn:      "ubuntu-latest",
						Permissions: map[string]string{"contents": "read"},
						Steps: []StepIR{
							{Name: "Checkout", Uses: CheckoutSHA},
							{Name: "Setup JDK", Uses: SetupJavaSHA, With: map[string]string{"distribution": "temurin", "java-version": "{{param.java_version}}"}},
							{Name: "Gradle", Run: "./gradlew {{param.gradle_task}}"},
						},
					},
				},
			}),
		},
		{
			Slug:        "container-build-push",
			Name:        "Container Build & Push (GHCR)",
			Description: "Builds and pushes a multi-platform OCI image to ghcr.io with packages: write.",
			DefaultFile: "container.yml",
			BuiltIn:     true,
			Params: []store.TemplateParam{
				{Name: "registry", Label: "Registry", Default: "ghcr.io"},
			},
			IRJSON: marshalTemplateIR(WorkflowIR{
				SchemaVersion: CurrentSchemaVersion,
				Name:          "Container Build",
				ButtonReady:   true,
				Permissions:   map[string]string{},
				On: TriggerIR{
					Push: &BranchTriggerIR{Branches: []string{"main"}},
				},
				Jobs: []JobIR{
					{
						ID:          "container",
						Name:        "Build & Push Image",
						Kind:        JobKindSteps,
						RunsOn:      "ubuntu-latest",
						Permissions: map[string]string{"contents": "read", "packages": "write"},
						Steps: []StepIR{
							{Name: "Checkout", Uses: CheckoutSHA},
							{
								Name: "Login",
								Uses: DockerLoginSHA,
								With: map[string]string{
									"registry": "{{param.registry}}",
									"username": "${{ github.actor }}",
									"password": "${{ secrets.GITHUB_TOKEN }}", // #nosec G101 -- GitHub Actions expression placeholder, not a credential
								},
							},
							{
								ID:   "meta",
								Name: "Docker metadata",
								Uses: DockerMetaSHA,
								With: map[string]string{"images": "{{param.registry}}/${{ github.repository }}"},
							},
							{
								Name: "Build and push",
								Uses: DockerBuildSHA,
								With: map[string]string{
									"context": ".",
									"push":    "true",
									"tags":    "${{ steps.meta.outputs.tags }}",
								},
							},
						},
					},
				},
			}),
		},
		{
			Slug:        "deploy-oidc",
			Name:        "Button-Ready Deploy (OIDC)",
			Description: "Manual/button deployment workflow with id-token: write and environment tracking.",
			DefaultFile: "deploy.yml",
			BuiltIn:     true,
			Params: []store.TemplateParam{
				{Name: "deploy_cmd", Label: "Deploy command", Default: "echo deploying ${{ inputs.environment }}"},
			},
			IRJSON: marshalTemplateIR(WorkflowIR{
				SchemaVersion: CurrentSchemaVersion,
				Name:          "Deploy",
				RunName:       "deploy ${{ inputs.environment }} ${{ inputs.version }} ${{ inputs.request_id }}",
				ButtonReady:   true,
				Permissions:   map[string]string{},
				On: TriggerIR{
					WorkflowDispatch: &WorkflowDispatchIR{
						Inputs: map[string]DispatchInputIR{
							"environment": {Type: "choice", Required: true, Default: "staging", Options: []string{"staging", "production"}},
							"version":     {Type: "string", Required: true, Default: "v0.1.0"},
						},
					},
				},
				Jobs: []JobIR{
					{
						ID:          "deploy",
						Name:        "Deploy Service",
						Kind:        JobKindSteps,
						RunsOn:      "ubuntu-latest",
						Permissions: map[string]string{"contents": "read", "id-token": "write"},
						Steps: []StepIR{
							{Name: "Checkout", Uses: CheckoutSHA},
							{Name: "Deploy", Run: "{{param.deploy_cmd}}"},
						},
					},
				},
			}),
		},
		{
			Slug:             "pipelines-security",
			Name:             "Sancaaa/pipelines Security Caller",
			Description:      "Thin reusable caller pinned to the latest Sancaaa/pipelines release SHA.",
			DefaultFile:      "security.yml",
			BuiltIn:          true,
			UsesPipelinesSHA: true,
			Params: []store.TemplateParam{
				{Name: "target", Label: "Target profile", Default: "server"},
			},
			IRJSON: marshalTemplateIR(WorkflowIR{
				SchemaVersion: CurrentSchemaVersion,
				Name:          "Security",
				Permissions:   map[string]string{},
				On: TriggerIR{
					Push:        &BranchTriggerIR{Branches: []string{"main"}},
					PullRequest: &BranchTriggerIR{Branches: []string{"main"}},
					Schedule:    []ScheduleIR{{Cron: "0 2 * * *"}},
				},
				Jobs: []JobIR{
					{
						ID:          "security",
						Name:        "Shared Security Scan",
						Kind:        JobKindReusableCaller,
						Permissions: map[string]string{"contents": "read", "security-events": "write"},
						Uses:        "Sancaaa/pipelines/.github/workflows/security.yml@{{pipelines_sha}}",
						With:        map[string]string{"target": "{{param.target}}"},
					},
				},
			}),
		},
		{
			Slug:             "pipelines-release-android",
			Name:             "Sancaaa/pipelines Android Release Caller",
			Description:      "Thin reusable Android release caller pinned to the latest Sancaaa/pipelines release SHA.",
			DefaultFile:      "release-android.yml",
			BuiltIn:          true,
			UsesPipelinesSHA: true,
			Params: []store.TemplateParam{
				{Name: "version", Label: "Default version", Default: "v1.0.0"},
			},
			IRJSON: marshalTemplateIR(WorkflowIR{
				SchemaVersion: CurrentSchemaVersion,
				Name:          "Release Android",
				RunName:       "release ${{ inputs.version }} ${{ inputs.request_id }}",
				ButtonReady:   true,
				Permissions:   map[string]string{},
				On: TriggerIR{
					WorkflowDispatch: &WorkflowDispatchIR{
						Inputs: map[string]DispatchInputIR{
							"version": {Type: "string", Required: true, Default: "{{param.version}}"},
						},
					},
				},
				Jobs: []JobIR{
					{
						ID:          "release",
						Name:        "Android Release",
						Kind:        JobKindReusableCaller,
						Permissions: map[string]string{"contents": "write"},
						Uses:        "Sancaaa/pipelines/.github/workflows/release-android.yml@{{pipelines_sha}}",
						With:        map[string]string{"version": "${{ inputs.version }}"},
						Secrets: map[string]string{
							"ANDROID_KEYSTORE_BASE64": "${{ secrets.ANDROID_KEYSTORE_BASE64 }}",
						},
					},
				},
			}),
		},
	}
}

// FindBuiltInTemplate returns one of the built-in templates by slug.
func FindBuiltInTemplate(slug string) (TemplateSpec, bool) {
	for _, t := range BuiltInTemplates() {
		if t.Slug == slug {
			return t, true
		}
	}
	return TemplateSpec{}, false
}

// RenderTemplateIR renders declared parameters and resolved Sancaaa/pipelines SHA
// cleanly into a parsed WorkflowIR. Parameter values are JSON-escaped to prevent
// structural JSON injection.
func RenderTemplateIR(tpl TemplateSpec, values map[string]string, pipelinesSHA string) (*WorkflowIR, error) {
	raw := tpl.IRJSON
	sha := strings.TrimSpace(pipelinesSHA)
	if !SHAPinnedUsesRe.MatchString("x/y@" + sha) {
		sha = DefaultPipelinesSHA
	}
	raw = strings.ReplaceAll(raw, "{{pipelines_sha}}", sha)

	for _, p := range tpl.Params {
		val := p.Default
		if v, ok := values[p.Name]; ok && strings.TrimSpace(v) != "" {
			val = v
		}
		if strings.ContainsAny(val, "\r\n") {
			return nil, fmt.Errorf("parameter %q cannot contain newlines", p.Name)
		}
		// Safely escape string content for insertion inside an existing JSON string literal.
		escapedBytes, err := json.Marshal(val)
		if err != nil {
			return nil, err
		}
		escapedInner := string(escapedBytes[1 : len(escapedBytes)-1])
		raw = strings.ReplaceAll(raw, "{{param."+p.Name+"}}", escapedInner)
	}
	return ParseIR([]byte(raw))
}
