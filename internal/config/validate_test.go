package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateExampleLikeConfig(t *testing.T) {
	requireSignature := false
	storeRaw := true
	retentionDays := 90
	rateLimitRPM := 120
	cfg := &Config{
		Server: ServerConfig{
			Listen:           "127.0.0.1:8080",
			PublicBaseURL:    "http://localhost:8080",
			DashboardEnabled: true,
			LogLevel:         "info",
		},
		Storage:  StorageConfig{SQLitePath: "./data/test.db", RetentionDays: &retentionDays},
		Security: SecurityConfig{RequireSignature: &requireSignature, StoreRawPayloads: &storeRaw, RateLimitRPM: &rateLimitRPM, MaxBodyBytes: 1024},
		Queue:    QueueConfig{WorkerConcurrency: 1, WorkerMaxDeliverySeconds: 30},
		ForgeAccounts: []ForgeAccount{{
			ID:      "home",
			Type:    "forgejo",
			BaseURL: "http://localhost:3000",
		}},
		Repositories: []Repository{{
			ID:             "site",
			ForgeAccountID: "home",
			Owner:          "acme",
			Name:           "site",
			Rules: []Rule{{
				ID:      "deploy",
				Events:  []string{"push"},
				Enabled: &storeRaw,
				Destinations: []Destination{{
					ID:      "generic",
					Adapter: "generic_webhook",
					Enabled: &requireSignature,
					URLEnv:  "GENERIC_URL",
				}},
			}},
		}},
	}
	ApplyDefaults(cfg)
	if err := Validate(cfg); err != nil && err.HasErrors() {
		t.Fatal(err)
	}
}

func TestApplyDefaultsPreservesExplicitZeroDisables(t *testing.T) {
	retentionDays := 0
	rateLimitRPM := 0
	cfg := &Config{
		Storage:  StorageConfig{RetentionDays: &retentionDays},
		Security: SecurityConfig{RateLimitRPM: &rateLimitRPM},
	}
	ApplyDefaults(cfg)
	if got := cfg.Storage.RetentionDaysValue(); got != 0 {
		t.Fatalf("retention_days explicit zero was overwritten: %d", got)
	}
	if got := cfg.Security.RateLimitRPMValue(); got != 0 {
		t.Fatalf("rate_limit_rpm explicit zero was overwritten: %d", got)
	}
}

func TestLoadFileRejectsExplicitZeroDestinationDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forgelink.yml")
	raw := []byte(`
server:
  listen: "127.0.0.1:8080"
storage:
  sqlite_path: "./data/test.db"
security:
  require_signature: false
forge_accounts: []
repositories:
  - id: site
    forge_account_id: home
    owner: acme
    name: site
    rules:
      - id: deploy
        events: [push]
        destinations:
          - id: generic
            adapter: generic_webhook
            max_attempts: 0
`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "max_attempts must be at least 1") {
		t.Fatalf("expected explicit zero validation error, got %v", err)
	}
}

func TestRedactedSummaryMasksEnvNames(t *testing.T) {
	cfg := &Config{
		Server: ServerConfig{DashboardAuth: DashboardAuthConfig{PasswordEnv: "FORGELINK_DASHBOARD_PASSWORD"}},
		Notifications: NotificationsConfig{DeadLetterWebhookURLEnv: "FORGELINK_DEAD_LETTER_URL"},
		ForgeAccounts: []ForgeAccount{{ID: "home", TokenEnv: "FORGEJO_TOKEN_HOME"}},
		Repositories: []Repository{{
			ID:               "site",
			WebhookSecretEnv: "FORGELINK_SITE_SECRET",
			Rules: []Rule{{
				ID: "deploy",
				Destinations: []Destination{{
					ID:      "generic",
					URLEnv:  "GENERIC_CI_WEBHOOK_URL",
					TokenEnv: "GENERIC_TOKEN",
				}},
			}},
		}},
	}
	summary := RedactedSummary(cfg)
	raw := mustMarshalSummary(t, summary)
	for _, leaked := range []string{"FORGELINK_DASHBOARD_PASSWORD", "FORGELINK_DEAD_LETTER_URL", "FORGEJO_TOKEN_HOME", "FORGELINK_SITE_SECRET", "GENERIC_CI_WEBHOOK_URL", "GENERIC_TOKEN"} {
		if strings.Contains(raw, leaked) {
			t.Fatalf("summary leaked env variable name %s: %s", leaked, raw)
		}
	}
	if !strings.Contains(raw, "[redacted_env]") {
		t.Fatalf("summary did not include redaction marker: %s", raw)
	}
}

func mustMarshalSummary(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
