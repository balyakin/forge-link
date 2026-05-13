package events

import (
	"encoding/json"
	"fmt"
	"strings"
)

type forgePayload struct {
	Repository struct {
		FullName      string `json:"full_name"`
		HTMLURL       string `json:"html_url"`
		DefaultBranch string `json:"default_branch"`
		Name          string `json:"name"`
		Owner         struct {
			Username string `json:"username"`
			Login    string `json:"login"`
		} `json:"owner"`
	} `json:"repository"`
	Ref     string `json:"ref"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Sender  struct {
		Login    string `json:"login"`
		Username string `json:"username"`
		Email    string `json:"email"`
	} `json:"sender"`
	Commits []struct {
		Added    []string `json:"added"`
		Removed  []string `json:"removed"`
		Modified []string `json:"modified"`
	} `json:"commits"`
	PullRequest struct {
		Number  int64  `json:"number"`
		Title   string `json:"title"`
		State   string `json:"state"`
		HTMLURL string `json:"html_url"`
		Head    struct {
			SHA string `json:"sha"`
			Ref string `json:"ref"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	} `json:"pull_request"`
}

func Normalize(provider, deliveryID, headerEvent string, raw []byte, eventID string) (NormalizedEvent, []string, error) {
	var payload forgePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return NormalizedEvent{}, nil, fmt.Errorf("malformed JSON payload: %w", err)
	}
	repo, err := repoRef(payload)
	if err != nil {
		return NormalizedEvent{}, nil, err
	}
	actor := Actor{Username: payload.Sender.Login, Email: payload.Sender.Email}
	if actor.Username == "" {
		actor.Username = payload.Sender.Username
	}
	eventName := headerEvent
	if eventName == "push" && strings.HasPrefix(payload.Ref, "refs/tags/") {
		eventName = "tag_push"
	}
	if eventName == "" {
		if strings.HasPrefix(payload.Ref, "refs/heads/") {
			eventName = "push"
		} else if strings.HasPrefix(payload.Ref, "refs/tags/") {
			eventName = "tag_push"
		}
	}
	normalized := NormalizedEvent{
		ID:                 eventID,
		Provider:           provider,
		ProviderDeliveryID: deliveryID,
		EventName:          eventName,
		Repo:               repo,
		Actor:              actor,
		Ref:                payload.Ref,
		BeforeSHA:          payload.Before,
		AfterSHA:           payload.After,
		RawLinks:           map[string]string{},
	}
	if repo.HTMLURL != "" {
		normalized.RawLinks["repository"] = repo.HTMLURL
	}
	switch eventName {
	case "push":
		if strings.HasPrefix(payload.Ref, "refs/heads/") {
			normalized.Branch = strings.TrimPrefix(payload.Ref, "refs/heads/")
		}
		normalized.CommitSHA = payload.After
		normalized.ChangedPaths, normalized.ChangedPathsKnown = changedPaths(payload)
	case "tag_push":
		if strings.HasPrefix(payload.Ref, "refs/tags/") {
			normalized.Tag = strings.TrimPrefix(payload.Ref, "refs/tags/")
		}
		normalized.CommitSHA = payload.After
	case "pull_request":
		pr := payload.PullRequest
		normalized.CommitSHA = pr.Head.SHA
		normalized.Branch = pr.Head.Ref
		normalized.PullRequest = &PullRequestInfo{
			Number:     pr.Number,
			Title:      pr.Title,
			State:      pr.State,
			HeadSHA:    pr.Head.SHA,
			HeadBranch: pr.Head.Ref,
			BaseBranch: pr.Base.Ref,
			HTMLURL:    pr.HTMLURL,
		}
		if pr.HTMLURL != "" {
			normalized.RawLinks["pull_request"] = pr.HTMLURL
		}
	case "ping":
		normalized.CommitSHA = payload.After
	default:
		return normalized, []string{"unknown_event_type"}, nil
	}
	return normalized, nil, nil
}

func repoRef(payload forgePayload) (RepoRef, error) {
	full := payload.Repository.FullName
	owner := ""
	name := ""
	if full != "" {
		parts := strings.SplitN(full, "/", 2)
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			owner, name = parts[0], parts[1]
		}
	}
	if owner == "" || name == "" {
		owner = payload.Repository.Owner.Username
		if owner == "" {
			owner = payload.Repository.Owner.Login
		}
		name = payload.Repository.Name
	}
	if owner == "" || name == "" {
		return RepoRef{}, fmt.Errorf("invalid_request: repository owner/name cannot be determined")
	}
	if full == "" {
		full = owner + "/" + name
	}
	return RepoRef{
		Owner:         owner,
		Name:          name,
		FullName:      full,
		HTMLURL:       payload.Repository.HTMLURL,
		DefaultBranch: payload.Repository.DefaultBranch,
	}, nil
}

func changedPaths(payload forgePayload) ([]string, bool) {
	seen := map[string]bool{}
	out := []string{}
	known := false
	for _, commit := range payload.Commits {
		groups := [][]string{commit.Added, commit.Removed, commit.Modified}
		for _, group := range groups {
			if group != nil {
				known = true
			}
			for _, p := range group {
				if p == "" || seen[p] {
					continue
				}
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out, known
}
