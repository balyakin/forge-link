package actionslint

import (
	"strings"

	"gopkg.in/yaml.v3"
)

func analyzeContent(path, content string) WorkflowReport {
	report := WorkflowReport{Path: path, Status: "likely-portable"}
	seen := map[string]bool{}
	addWarning := func(sev, msg string) {
		key := sev + ":" + msg
		if seen[key] {
			return
		}
		seen[key] = true
		f := Finding{Severity: sev, Message: msg}
		if sev == "blocker" {
			report.Blockers = append(report.Blockers, f)
		} else {
			report.Warnings = append(report.Warnings, f)
		}
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(content), &root); err == nil && len(root.Content) > 0 {
		inspectNode(root.Content[0], addWarning)
	} else {
		inspectScalar(content, addWarning)
	}
	if len(report.Blockers) > 0 {
		report.Status = "blocked-by-github-specific-dependency"
	} else if len(report.Warnings) > 0 {
		report.Status = "needs-review"
	}
	if report.Status != "likely-portable" {
		report.Suggestions = append(report.Suggestions, "Copy workflow to .forgejo/workflows only after checking warnings.")
	}
	return report
}

func inspectNode(node *yaml.Node, addWarning func(string, string)) {
	if node == nil {
		return
	}
	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i].Value
			value := node.Content[i+1]
			switch key {
			case "on":
				inspectWorkflowEvents(value, addWarning)
			case "permissions":
				addWarning("needs-review", "uses permissions; verify Forgejo token permissions")
				inspectNode(value, addWarning)
			case "uses":
				inspectUses(value.Value, addWarning)
			default:
				inspectScalar(key, addWarning)
				inspectNode(value, addWarning)
			}
		}
	case yaml.SequenceNode:
		for _, child := range node.Content {
			inspectNode(child, addWarning)
		}
	case yaml.ScalarNode:
		inspectScalar(node.Value, addWarning)
	}
}

func inspectWorkflowEvents(node *yaml.Node, addWarning func(string, string)) {
	switch node.Kind {
	case yaml.ScalarNode:
		inspectWorkflowEvent(node.Value, addWarning)
	case yaml.SequenceNode:
		for _, child := range node.Content {
			inspectWorkflowEvent(child.Value, addWarning)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			inspectWorkflowEvent(node.Content[i].Value, addWarning)
			inspectNode(node.Content[i+1], addWarning)
		}
	}
}

func inspectWorkflowEvent(event string, addWarning func(string, string)) {
	switch event {
	case "pull_request":
		addWarning("warning", "uses pull_request; verify Forgejo runner behavior for PR workflows")
	case "pull_request_target":
		addWarning("blocker", "uses pull_request_target, which is blocked for v1 portability review")
	case "repository_dispatch":
		addWarning("needs-review", "uses repository_dispatch; verify Forgejo Actions support")
	case "workflow_call":
		addWarning("needs-review", "uses workflow_call; verify reusable workflow behavior")
	case "workflow_dispatch":
		addWarning("warning", "uses workflow_dispatch; verify manual dispatch support")
	}
}

func inspectUses(value string, addWarning func(string, string)) {
	if strings.HasPrefix(value, "actions/") {
		addWarning("warning", "uses actions/*; verify availability on Forgejo runner")
	}
	if strings.HasPrefix(value, "actions/cache") || strings.HasPrefix(value, "actions/upload-artifact") || strings.HasPrefix(value, "actions/download-artifact") {
		addWarning("warning", "uses artifact/cache action; verify runner support")
	}
	if value != "" && !strings.HasPrefix(value, "./") && !strings.HasPrefix(value, ".github/") && strings.Contains(value, "/") {
		addWarning("warning", "uses GitHub Marketplace action; verify availability on Forgejo runner")
	}
	inspectScalar(value, addWarning)
}

func inspectScalar(value string, addWarning func(string, string)) {
	if strings.Contains(value, "github.") {
		addWarning("warning", "uses GitHub context; verify Forgejo context compatibility")
	}
	if strings.Contains(value, "secrets.GITHUB_TOKEN") {
		addWarning("needs-review", "uses GITHUB_TOKEN; verify Forgejo token permissions")
	}
	if strings.Contains(value, "api.github.com") {
		addWarning("blocker", "calls api.github.com directly")
	}
	if strings.Contains(value, "gh ") {
		addWarning("needs-review", "uses gh CLI; verify it does not call GitHub-only APIs")
	}
	if strings.Contains(value, "id-token:") {
		addWarning("needs-review", "uses OIDC permissions; verify Forgejo runner support")
	}
}
