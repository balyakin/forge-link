package events

import (
	"testing"

	"forgelink/internal/config"
)

func TestMatchRuleBranchActorPath(t *testing.T) {
	rule := config.Rule{
		Enabled:       boolPtr(true),
		Events:        []string{"push"},
		Branches:      []string{"main"},
		ActorsExclude: []string{"renovate[bot]"},
		PathsInclude:  []string{"**"},
		PathsExclude:  []string{"docs/**"},
	}
	ev := NormalizedEvent{
		EventName:         "push",
		Branch:            "main",
		Actor:             Actor{Username: "alice"},
		ChangedPathsKnown: true,
		ChangedPaths:      []string{"internal/app.go"},
	}
	if !MatchRule(ev, rule).Matched {
		t.Fatal("expected match")
	}
	ev.Actor.Username = "renovate[bot]"
	if MatchRule(ev, rule).Matched {
		t.Fatal("expected actor exclude")
	}
}

func TestGlobMatchDoubleStar(t *testing.T) {
	if !GlobMatch("docs/**", "docs/a/b.md") {
		t.Fatal("docs/** should match nested path")
	}
	if !GlobMatch("**", "anything") {
		t.Fatal("** should match everything")
	}
	if !GlobMatch("src/**/deploy.yml", "src/a/b/deploy.yml") {
		t.Fatal("src/**/deploy.yml should match nested path under src")
	}
	if !GlobMatch("src/**/deploy.yml", "src/deploy.yml") {
		t.Fatal("src/**/deploy.yml should match direct path under src")
	}
	if !GlobMatch("src/**/pipelines/deploy.yml", "src/a/b/pipelines/deploy.yml") {
		t.Fatal("src/**/pipelines/deploy.yml should match nested directory suffix")
	}
	if GlobMatch("src/**/deploy.yml", "other/a/deploy.yml") {
		t.Fatal("src/**/deploy.yml must not ignore its prefix")
	}
}

func boolPtr(v bool) *bool {
	return &v
}
