package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestGitHubActionsExampleWorkflowParsesAndReferencesHelper(t *testing.T) {
	workflowPath := filepath.Join("..", "..", "..", "docs", "examples", "github-actions", "pertaas.yml")
	raw, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatalf("read example workflow: %v", err)
	}
	var workflow map[string]any
	if err := yaml.Unmarshal(raw, &workflow); err != nil {
		t.Fatalf("parse example workflow YAML: %v", err)
	}

	trigger, ok := workflow["on"].(map[string]any)
	if !ok {
		t.Fatal("workflow must define event triggers")
	}
	dispatch, ok := trigger["workflow_dispatch"].(map[string]any)
	if !ok {
		t.Fatal("workflow must be manually triggerable")
	}
	inputs, ok := dispatch["inputs"].(map[string]any)
	if !ok || inputs["target_url"] == nil || inputs["virtual_users"] == nil || inputs["duration_seconds"] == nil {
		t.Fatal("workflow_dispatch must expose target_url, virtual_users, and duration_seconds inputs")
	}
	permissions, ok := workflow["permissions"].(map[string]any)
	if !ok || len(permissions) != 1 || permissions["contents"] != "read" {
		t.Fatalf("GITHUB_TOKEN permissions should be contents: read only, got %#v", workflow["permissions"])
	}

	jobs, ok := workflow["jobs"].(map[string]any)
	if !ok {
		t.Fatal("workflow must define jobs")
	}
	performance, ok := jobs["performance"].(map[string]any)
	if !ok {
		t.Fatal("workflow must define the performance job")
	}
	steps, ok := performance["steps"].([]any)
	if !ok {
		t.Fatal("performance job must define steps")
	}
	foundCheckout, foundHelper := false, false
	for _, item := range steps {
		step, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if step["uses"] == "actions/checkout@v6" {
			foundCheckout = true
		}
		if strings.Contains(asString(step["run"]), ".github/scripts/pertaas-ci.mjs") {
			foundHelper = true
		}
	}
	if !foundCheckout {
		t.Fatal("workflow must check out the repository using actions/checkout@v6")
	}
	if !foundHelper {
		t.Fatal("workflow must invoke the PerTaaS CI helper")
	}
	helperPath := filepath.Join("..", "..", "..", "docs", "examples", "github-actions", "pertaas-ci.mjs")
	if _, err := os.Stat(helperPath); err != nil {
		t.Fatalf("referenced CI helper is missing: %v", err)
	}
}

func asString(v any) string { s, _ := v.(string); return s }
