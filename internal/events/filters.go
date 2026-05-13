package events

import (
	"path"
	"strings"

	"forgelink/internal/config"
)

type MatchResult struct {
	Matched  bool
	Warnings []string
	Reason   string
}

func MatchRule(event NormalizedEvent, rule config.Rule) MatchResult {
	if !rule.IsEnabled() {
		return MatchResult{Reason: "rule_disabled"}
	}
	if !contains(rule.Events, event.EventName) {
		return MatchResult{Reason: "event_not_matched"}
	}
	if len(rule.ActorsInclude) > 0 && !contains(rule.ActorsInclude, event.Actor.Username) {
		return MatchResult{Reason: "actor_not_included"}
	}
	if contains(rule.ActorsExclude, event.Actor.Username) {
		return MatchResult{Reason: "actor_excluded"}
	}
	if (event.EventName == "push" || event.EventName == "pull_request") && len(rule.Branches) > 0 {
		branch := event.Branch
		if event.EventName == "pull_request" && event.PullRequest != nil {
			branch = event.PullRequest.BaseBranch
		}
		if !matchesAny(rule.Branches, branch) {
			return MatchResult{Reason: "branch_not_matched"}
		}
	}
	if event.EventName == "tag_push" && len(rule.Tags) > 0 && !matchesAny(rule.Tags, event.Tag) {
		return MatchResult{Reason: "tag_not_matched"}
	}
	if event.EventName == "push" {
		return matchPaths(event, rule)
	}
	return MatchResult{Matched: true}
}

func matchPaths(event NormalizedEvent, rule config.Rule) MatchResult {
	include := rule.PathsInclude
	if len(include) == 0 {
		include = []string{"**"}
	}
	exclude := rule.PathsExclude
	if !event.ChangedPathsKnown {
		warning := "changed_paths_unknown"
		if rule.PathsUnknownPolicy == "deny" {
			return MatchResult{Reason: "paths_unknown_denied", Warnings: []string{warning}}
		}
		return MatchResult{Matched: true, Warnings: []string{warning}}
	}
	if len(event.ChangedPaths) == 0 {
		return MatchResult{Reason: "no_changed_paths"}
	}
	for _, p := range event.ChangedPaths {
		if !matchesAny(include, p) {
			continue
		}
		if matchesAny(exclude, p) {
			continue
		}
		return MatchResult{Matched: true}
	}
	return MatchResult{Reason: "paths_not_matched"}
}

func matchesAny(patterns []string, value string) bool {
	for _, pattern := range patterns {
		if GlobMatch(pattern, value) {
			return true
		}
	}
	return false
}

func GlobMatch(pattern, value string) bool {
	return matchGlobSegments(strings.Split(pattern, "/"), strings.Split(value, "/"))
}

func matchGlobSegments(patterns, values []string) bool {
	if len(patterns) == 0 {
		return len(values) == 0
	}
	if patterns[0] == "**" {
		if matchGlobSegments(patterns[1:], values) {
			return true
		}
		for i := range values {
			if matchGlobSegments(patterns[1:], values[i+1:]) {
				return true
			}
		}
		return false
	}
	if len(values) == 0 {
		return false
	}
	ok, err := path.Match(patterns[0], values[0])
	return err == nil && ok && matchGlobSegments(patterns[1:], values[1:])
}

func contains(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}
