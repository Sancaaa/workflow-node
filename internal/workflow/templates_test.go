package workflow_test

import (
	"testing"

	"workflow-node/internal/workflow"
	"workflow-node/internal/workflow/compiler"
)

func TestAllBuiltInTemplatesCompileWithActionlintAndSecurityRules(t *testing.T) {
	t.Parallel()
	tpls := workflow.BuiltInTemplates()
	if len(tpls) < 7 {
		t.Fatalf("BuiltInTemplates() returned %d templates, want >= 7", len(tpls))
	}

	const sampleSHA = "abcdef0123456789abcdef0123456789abcdef01"
	for _, tpl := range tpls {
		t.Run(tpl.Slug, func(t *testing.T) {
			ir, err := workflow.RenderTemplateIR(tpl, map[string]string{}, sampleSHA)
			if err != nil {
				t.Fatalf("RenderTemplateIR(%s): %v", tpl.Slug, err)
			}
			res, err := compiler.Compile(ir)
			if err != nil {
				t.Fatalf("Compile(%s) failed: %v\nYAML:\n%s", tpl.Slug, err, func() string {
					if res != nil {
						return res.YAMLText
					}
					return ""
				}())
			}
			if tpl.UsesPipelinesSHA && res != nil {
				if !containsStr(res.YAMLText, sampleSHA) {
					t.Errorf("%s did not embed resolved pipelines SHA %s", tpl.Slug, sampleSHA)
				}
			}
		})
	}
}

func containsStr(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && (func() bool {
		for i := 0; i <= len(haystack)-len(needle); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
