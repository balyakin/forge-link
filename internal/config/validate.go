package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var KnownAdapters = map[string]bool{
	"generic_webhook":             true,
	"vercel_deploy_hook":          true,
	"netlify_build_hook":          true,
	"digitalocean_app_platform":   true,
	"fake":                        true,
}

var KnownEvents = map[string]bool{
	"push":         true,
	"tag_push":     true,
	"pull_request": true,
	"ping":         true,
}

type ValidationError struct {
	Errors   []string
	Warnings []string
}

func (e *ValidationError) Error() string {
	if e == nil || len(e.Errors) == 0 {
		return ""
	}
	return strings.Join(e.Errors, "\n")
}

func (e *ValidationError) HasErrors() bool {
	return e != nil && len(e.Errors) > 0
}

func Validate(cfg *Config) *ValidationError {
	v := &ValidationError{}
	if cfg.Server.Listen == "" {
		v.Errors = append(v.Errors, "server.listen is required")
	}
	if !oneOf(cfg.Server.LogLevel, "debug", "info", "warn", "error") {
		v.Errors = append(v.Errors, "server.log_level must be one of debug, info, warn, error")
	}
	if cfg.Storage.SQLitePath == "" {
		v.Errors = append(v.Errors, "storage.sqlite_path is required")
	}
	retentionDays := cfg.Storage.RetentionDaysValue()
	if retentionDays > 0 && retentionDays < 7 {
		v.Errors = append(v.Errors, "storage.retention_days must be 0 or at least 7")
	}
	rateLimitRPM := cfg.Security.RateLimitRPMValue()
	if rateLimitRPM > 0 && rateLimitRPM < 10 {
		v.Errors = append(v.Errors, "security.rate_limit_rpm must be 0 or at least 10")
	}
	if cfg.Queue.WorkerConcurrency < 1 {
		v.Errors = append(v.Errors, "queue.worker_concurrency must be at least 1")
	}
	if cfg.Queue.WorkerMaxDeliverySeconds < 30 {
		v.Errors = append(v.Errors, "queue.worker_max_delivery_seconds must be at least 30")
	}
	for _, cidr := range append(cfg.Server.TrustedProxyCIDRs, cfg.Security.AllowedSourceCIDRs...) {
		if err := validateCIDROrIP(cidr); err != nil {
			v.Errors = append(v.Errors, err.Error())
		}
	}
	if cfg.Notifications.DeadLetterWebhookURLEnv != "" {
		if os.Getenv(cfg.Notifications.DeadLetterWebhookURLEnv) == "" {
			v.Errors = append(v.Errors, fmt.Sprintf("notifications.dead_letter_webhook_url_env references missing environment variable %s", cfg.Notifications.DeadLetterWebhookURLEnv))
		}
	}
	statusesEnabled := false
	statusAccounts := map[string]bool{}
	for _, repo := range cfg.Repositories {
		for _, rule := range repo.Rules {
			for _, dest := range rule.Destinations {
				if dest.IsEnabled() && dest.SetCommitStatus {
					statusesEnabled = true
					statusAccounts[repo.ForgeAccountID] = true
				}
			}
		}
	}
	if statusesEnabled {
		if _, err := url.ParseRequestURI(cfg.Server.PublicBaseURL); cfg.Server.PublicBaseURL == "" || err != nil {
			v.Errors = append(v.Errors, "server.public_base_url must be a valid URL when commit statuses are enabled")
		}
	}
	if cfg.Server.DashboardAuth.Enabled {
		if cfg.Server.DashboardAuth.Username == "" {
			v.Errors = append(v.Errors, "server.dashboard_auth.username is required when dashboard auth is enabled")
		}
		if cfg.Server.DashboardAuth.PasswordEnv == "" {
			v.Errors = append(v.Errors, "server.dashboard_auth.password_env is required when dashboard auth is enabled")
		} else if os.Getenv(cfg.Server.DashboardAuth.PasswordEnv) == "" {
			v.Errors = append(v.Errors, fmt.Sprintf("server.dashboard_auth.password_env references missing environment variable %s", cfg.Server.DashboardAuth.PasswordEnv))
		}
	}
	if cfg.Server.DashboardEnabled && !cfg.Server.DashboardAuth.Enabled && !listenLooksLoopbackOnly(cfg.Server.Listen) {
		v.Errors = append(v.Errors, "dashboard auth must be enabled when dashboard is exposed on a non-loopback listen address")
	}

	accounts := map[string]bool{}
	for _, account := range cfg.ForgeAccounts {
		if account.ID == "" {
			v.Errors = append(v.Errors, "forge_accounts[].id is required")
			continue
		}
		if accounts[account.ID] {
			v.Errors = append(v.Errors, fmt.Sprintf("duplicate forge account id %s", account.ID))
		}
		accounts[account.ID] = true
		if account.Type != "forgejo" && account.Type != "gitea" {
			v.Errors = append(v.Errors, fmt.Sprintf("forge account %s type must be forgejo or gitea", account.ID))
		}
		if _, err := url.ParseRequestURI(account.BaseURL); account.BaseURL == "" || err != nil {
			v.Errors = append(v.Errors, fmt.Sprintf("forge account %s base_url must be a valid URL", account.ID))
		}
		if statusAccounts[account.ID] && account.TokenEnv == "" {
			v.Errors = append(v.Errors, fmt.Sprintf("forge account %s token_env is required when commit statuses are enabled", account.ID))
		} else if account.TokenEnv != "" && os.Getenv(account.TokenEnv) == "" && statusAccounts[account.ID] {
			v.Errors = append(v.Errors, fmt.Sprintf("forge account %s token_env %s is not set but commit statuses are enabled", account.ID, account.TokenEnv))
		} else if account.TokenEnv != "" && os.Getenv(account.TokenEnv) == "" {
			v.Warnings = append(v.Warnings, fmt.Sprintf("forge account %s token_env %s is not set; commit status reporting will fail if used", account.ID, account.TokenEnv))
		}
	}

	repos := map[string]bool{}
	for _, repo := range cfg.Repositories {
		if repo.ID == "" {
			v.Errors = append(v.Errors, "repositories[].id is required")
			continue
		}
		if repos[repo.ID] {
			v.Errors = append(v.Errors, fmt.Sprintf("duplicate repository id %s", repo.ID))
		}
		repos[repo.ID] = true
		if !accounts[repo.ForgeAccountID] {
			v.Errors = append(v.Errors, fmt.Sprintf("repository %s references unknown forge_account_id %s", repo.ID, repo.ForgeAccountID))
		}
		if repo.Owner == "" || repo.Name == "" {
			v.Errors = append(v.Errors, fmt.Sprintf("repository %s owner and name are required", repo.ID))
		}
		if cfg.Security.SignaturesRequired() {
			if repo.WebhookSecretEnv == "" {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s webhook_secret_env is required when signatures are required", repo.ID))
			} else if os.Getenv(repo.WebhookSecretEnv) == "" {
				v.Errors = append(v.Errors, fmt.Sprintf("missing required environment variable %s for repository %s", repo.WebhookSecretEnv, repo.ID))
			}
			if repo.WebhookSecretOldEnv != "" && os.Getenv(repo.WebhookSecretOldEnv) == "" {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s webhook_secret_old_env references missing environment variable %s", repo.ID, repo.WebhookSecretOldEnv))
			}
		}
		validateRules(v, repo)
	}
	if len(v.Errors) == 0 && len(v.Warnings) == 0 {
		return nil
	}
	return v
}

func validateRules(v *ValidationError, repo Repository) {
	ruleIDs := map[string]bool{}
	destIDs := map[string]bool{}
	for _, rule := range repo.Rules {
		if rule.ID == "" {
			v.Errors = append(v.Errors, fmt.Sprintf("repository %s has rule without id", repo.ID))
			continue
		}
		if ruleIDs[rule.ID] {
			v.Errors = append(v.Errors, fmt.Sprintf("repository %s has duplicate rule id %s", repo.ID, rule.ID))
		}
		ruleIDs[rule.ID] = true
		if len(rule.Events) == 0 {
			v.Errors = append(v.Errors, fmt.Sprintf("repository %s rule %s must list at least one event", repo.ID, rule.ID))
		}
		for _, event := range rule.Events {
			if !KnownEvents[event] {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s rule %s has unknown event %s", repo.ID, rule.ID, event))
			}
			if event == "tag_push" && len(rule.Branches) > 0 {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s rule %s uses branches with tag_push; use tags instead", repo.ID, rule.ID))
			}
		}
		if rule.PathsUnknownPolicy != "" && rule.PathsUnknownPolicy != "allow" && rule.PathsUnknownPolicy != "deny" {
			v.Errors = append(v.Errors, fmt.Sprintf("repository %s rule %s paths_unknown_policy must be allow or deny", repo.ID, rule.ID))
		}
		for _, dest := range rule.Destinations {
			if dest.ID == "" {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s rule %s has destination without id", repo.ID, rule.ID))
				continue
			}
			if destIDs[dest.ID] {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s has duplicate destination id %s", repo.ID, dest.ID))
			}
			destIDs[dest.ID] = true
			if !KnownAdapters[dest.Adapter] {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s destination %s has unknown adapter %s", repo.ID, dest.ID, dest.Adapter))
			}
			if dest.MaxAttempts < 1 {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s destination %s max_attempts must be at least 1", repo.ID, dest.ID))
			}
			if dest.RetryJitterPercent < 0 || dest.RetryJitterPercent > 100 {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s destination %s retry_jitter_percent must be between 0 and 100", repo.ID, dest.ID))
			}
			if _, err := dest.RetryDelayDurations(); err != nil {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s destination %s has invalid retry_delays: %v", repo.ID, dest.ID, err))
			}
			if dest.TimeoutSeconds < 1 {
				v.Errors = append(v.Errors, fmt.Sprintf("repository %s destination %s timeout_seconds must be at least 1", repo.ID, dest.ID))
			}
			if dest.IsEnabled() {
				validateDestinationEnv(v, repo.ID, dest)
			}
		}
	}
}

func validateDestinationEnv(v *ValidationError, repoID string, dest Destination) {
	required := []string{}
	switch dest.Adapter {
	case "generic_webhook":
		required = append(required, dest.URLEnv)
	case "vercel_deploy_hook", "netlify_build_hook":
		required = append(required, dest.HookURLEnv)
	case "digitalocean_app_platform":
		required = append(required, dest.AppIDEnv, dest.TokenEnv)
	}
	for _, envName := range required {
		if envName == "" {
			v.Errors = append(v.Errors, fmt.Sprintf("repository %s destination %s is missing a required *_env field", repoID, dest.ID))
			continue
		}
		if os.Getenv(envName) == "" {
			v.Errors = append(v.Errors, fmt.Sprintf("repository %s destination %s references missing environment variable %s", repoID, dest.ID, envName))
		}
	}
}

func ValidateStoragePath(path string) error {
	if path == "" {
		return errors.New("storage.sqlite_path is required")
	}
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		dir = "."
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	return nil
}

func FindRepo(cfg *Config, id string) (*Repository, bool) {
	for i := range cfg.Repositories {
		if cfg.Repositories[i].ID == id {
			return &cfg.Repositories[i], true
		}
	}
	return nil, false
}

func FindForgeAccount(cfg *Config, id string) (*ForgeAccount, bool) {
	for i := range cfg.ForgeAccounts {
		if cfg.ForgeAccounts[i].ID == id {
			return &cfg.ForgeAccounts[i], true
		}
	}
	return nil, false
}

func FindDestination(repo Repository, destinationID string) (*Rule, *Destination, bool) {
	for ri := range repo.Rules {
		for di := range repo.Rules[ri].Destinations {
			if repo.Rules[ri].Destinations[di].ID == destinationID {
				return &repo.Rules[ri], &repo.Rules[ri].Destinations[di], true
			}
		}
	}
	return nil, nil, false
}

func oneOf(v string, allowed ...string) bool {
	for _, candidate := range allowed {
		if v == candidate {
			return true
		}
	}
	return false
}

func validateCIDROrIP(value string) error {
	if value == "" {
		return nil
	}
	if ip := net.ParseIP(value); ip != nil {
		return nil
	}
	if _, _, err := net.ParseCIDR(value); err == nil {
		return nil
	}
	return fmt.Errorf("invalid CIDR or IP address %q", value)
}

func listenLooksLoopbackOnly(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		if strings.HasPrefix(listen, "localhost:") || strings.HasPrefix(listen, "127.0.0.1:") || strings.HasPrefix(listen, "[::1]:") {
			return true
		}
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
