package config

import "time"

const DefaultConfigPath = "forgelink.yml"

type Config struct {
	Server        ServerConfig        `yaml:"server" json:"server"`
	Storage       StorageConfig       `yaml:"storage" json:"storage"`
	Security      SecurityConfig      `yaml:"security" json:"security"`
	Queue         QueueConfig         `yaml:"queue" json:"queue"`
	Notifications NotificationsConfig `yaml:"notifications" json:"notifications"`
	ForgeAccounts []ForgeAccount      `yaml:"forge_accounts" json:"forge_accounts"`
	Repositories  []Repository        `yaml:"repositories" json:"repositories"`
}

type ServerConfig struct {
	Listen            string              `yaml:"listen" json:"listen"`
	PublicBaseURL     string              `yaml:"public_base_url" json:"public_base_url"`
	DashboardEnabled  bool                `yaml:"dashboard_enabled" json:"dashboard_enabled"`
	LogLevel          string              `yaml:"log_level" json:"log_level"`
	TrustedProxyCIDRs []string            `yaml:"trusted_proxy_cidrs" json:"trusted_proxy_cidrs"`
	DashboardAuth     DashboardAuthConfig `yaml:"dashboard_auth" json:"dashboard_auth"`
}

type DashboardAuthConfig struct {
	Enabled     bool   `yaml:"enabled" json:"enabled"`
	Username    string `yaml:"username" json:"username"`
	PasswordEnv string `yaml:"password_env" json:"password_env"`
}

type StorageConfig struct {
	SQLitePath    string `yaml:"sqlite_path" json:"sqlite_path"`
	RetentionDays *int   `yaml:"retention_days" json:"retention_days"`
}

type SecurityConfig struct {
	MaxBodyBytes           int64    `yaml:"max_body_bytes" json:"max_body_bytes"`
	RequireSignature       *bool    `yaml:"require_signature" json:"require_signature"`
	AllowedClockSkewSecond int      `yaml:"allowed_clock_skew_seconds" json:"allowed_clock_skew_seconds"`
	AllowedSourceCIDRs     []string `yaml:"allowed_source_cidrs" json:"allowed_source_cidrs"`
	RateLimitRPM           *int     `yaml:"rate_limit_rpm" json:"rate_limit_rpm"`
	StoreRawPayloads       *bool    `yaml:"store_raw_payloads" json:"store_raw_payloads"`
}

type QueueConfig struct {
	WorkerConcurrency         int `yaml:"worker_concurrency" json:"worker_concurrency"`
	WorkerMaxDeliverySeconds  int `yaml:"worker_max_delivery_seconds" json:"worker_max_delivery_seconds"`
}

type NotificationsConfig struct {
	DeadLetterWebhookURLEnv string `yaml:"dead_letter_webhook_url_env" json:"dead_letter_webhook_url_env"`
}

type ForgeAccount struct {
	ID       string `yaml:"id" json:"id"`
	Type     string `yaml:"type" json:"type"`
	BaseURL  string `yaml:"base_url" json:"base_url"`
	TokenEnv string `yaml:"token_env" json:"token_env"`
}

type Repository struct {
	ID                  string `yaml:"id" json:"id"`
	ForgeAccountID      string `yaml:"forge_account_id" json:"forge_account_id"`
	Owner               string `yaml:"owner" json:"owner"`
	Name                string `yaml:"name" json:"name"`
	DefaultBranch       string `yaml:"default_branch" json:"default_branch"`
	WebhookSecretEnv    string `yaml:"webhook_secret_env" json:"webhook_secret_env"`
	WebhookSecretOldEnv string `yaml:"webhook_secret_old_env" json:"webhook_secret_old_env,omitempty"`
	Rules               []Rule `yaml:"rules" json:"rules"`
}

type Rule struct {
	ID                 string        `yaml:"id" json:"id"`
	Enabled            *bool         `yaml:"enabled" json:"enabled"`
	Events             []string      `yaml:"events" json:"events"`
	Branches           []string      `yaml:"branches" json:"branches,omitempty"`
	Tags               []string      `yaml:"tags" json:"tags,omitempty"`
	ActorsInclude      []string      `yaml:"actors_include" json:"actors_include,omitempty"`
	ActorsExclude      []string      `yaml:"actors_exclude" json:"actors_exclude,omitempty"`
	PathsInclude       []string      `yaml:"paths_include" json:"paths_include,omitempty"`
	PathsExclude       []string      `yaml:"paths_exclude" json:"paths_exclude,omitempty"`
	PathsUnknownPolicy string        `yaml:"paths_unknown_policy" json:"paths_unknown_policy,omitempty"`
	Destinations       []Destination `yaml:"destinations" json:"destinations"`
}

type Destination struct {
	ID                 string            `yaml:"id" json:"id"`
	Adapter            string            `yaml:"adapter" json:"adapter"`
	Enabled            *bool             `yaml:"enabled" json:"enabled"`
	URLEnv             string            `yaml:"url_env" json:"url_env,omitempty"`
	HookURLEnv         string            `yaml:"hook_url_env" json:"hook_url_env,omitempty"`
	AppIDEnv           string            `yaml:"app_id_env" json:"app_id_env,omitempty"`
	TokenEnv           string            `yaml:"token_env" json:"token_env,omitempty"`
	ForceBuild         bool              `yaml:"force_build" json:"force_build"`
	Poll               bool              `yaml:"poll" json:"poll"`
	PollIntervalSecond int               `yaml:"poll_interval_seconds" json:"poll_interval_seconds,omitempty"`
	PollTimeoutSecond  int               `yaml:"poll_timeout_seconds" json:"poll_timeout_seconds,omitempty"`
	Method             string            `yaml:"method" json:"method,omitempty"`
	Headers            map[string]string `yaml:"headers" json:"headers,omitempty"`
	MaxAttempts        int               `yaml:"max_attempts" json:"max_attempts,omitempty"`
	RetryDelays        []string          `yaml:"retry_delays" json:"retry_delays,omitempty"`
	RetryJitterPercent int               `yaml:"retry_jitter_percent" json:"retry_jitter_percent,omitempty"`
	TimeoutSeconds     int               `yaml:"timeout_seconds" json:"timeout_seconds,omitempty"`
	SetCommitStatus    bool              `yaml:"set_commit_status" json:"set_commit_status"`
	StatusContext      string            `yaml:"status_context" json:"status_context,omitempty"`
}

func BoolValue(v *bool, fallback bool) bool {
	if v == nil {
		return fallback
	}
	return *v
}

func IntValue(v *int, fallback int) int {
	if v == nil {
		return fallback
	}
	return *v
}

func IntPtr(v int) *int {
	return &v
}

func (r Rule) IsEnabled() bool {
	return BoolValue(r.Enabled, true)
}

func (d Destination) IsEnabled() bool {
	return BoolValue(d.Enabled, true)
}

func (s SecurityConfig) SignaturesRequired() bool {
	return BoolValue(s.RequireSignature, true)
}

func (s SecurityConfig) RawPayloadsStored() bool {
	return BoolValue(s.StoreRawPayloads, true)
}

func (s SecurityConfig) RateLimitRPMValue() int {
	return IntValue(s.RateLimitRPM, 120)
}

func (s StorageConfig) RetentionDaysValue() int {
	return IntValue(s.RetentionDays, 90)
}

func (d Destination) RetryDelayDurations() ([]time.Duration, error) {
	if len(d.RetryDelays) == 0 {
		return nil, nil
	}
	out := make([]time.Duration, 0, len(d.RetryDelays))
	for _, raw := range d.RetryDelays {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, parsed)
	}
	return out, nil
}
