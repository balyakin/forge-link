package events

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

const (
	StatusReceived    = "received"
	StatusIgnored     = "ignored"
	StatusDispatching = "dispatching"
	StatusCompleted   = "completed"
	StatusFailed      = "failed"
)

type Event struct {
	ID                 string
	RepoConfigID       string
	ForgeAccountID     string
	Provider           string
	ProviderDeliveryID string
	EventName          string
	ReceivedAt         time.Time
	Normalized         NormalizedEvent
	RawHeaders         map[string][]string
	RawPayload         []byte
	Status             string
}

type NormalizedEvent struct {
	ID                 string            `json:"id"`
	Provider           string            `json:"provider"`
	ProviderDeliveryID string            `json:"provider_delivery_id"`
	EventName          string            `json:"event_name"`
	Repo               RepoRef           `json:"repo"`
	Actor              Actor             `json:"actor"`
	Ref                string            `json:"ref,omitempty"`
	Branch             string            `json:"branch,omitempty"`
	Tag                string            `json:"tag,omitempty"`
	BeforeSHA          string            `json:"before_sha,omitempty"`
	AfterSHA           string            `json:"after_sha,omitempty"`
	CommitSHA          string            `json:"commit_sha,omitempty"`
	ChangedPaths       []string          `json:"changed_paths,omitempty"`
	ChangedPathsKnown  bool              `json:"changed_paths_known"`
	PullRequest        *PullRequestInfo  `json:"pull_request,omitempty"`
	RawLinks           map[string]string `json:"raw_links,omitempty"`
}

type RepoRef struct {
	Owner         string `json:"owner"`
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
}

type Actor struct {
	Username string `json:"username"`
	Email    string `json:"email,omitempty"`
}

type PullRequestInfo struct {
	Number     int64  `json:"number"`
	Title      string `json:"title"`
	State      string `json:"state"`
	HeadSHA    string `json:"head_sha"`
	HeadBranch string `json:"head_branch"`
	BaseBranch string `json:"base_branch"`
	HTMLURL    string `json:"html_url"`
}

func NewID(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return prefix + "_" + time.Now().UTC().Format("20060102150405.000000000")
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

func FormatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func ParseTime(raw string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, raw)
}
