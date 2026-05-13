package config

import (
	"encoding/json"
)

func RedactedSummary(cfg *Config) map[string]any {
	var copied Config
	raw, _ := json.Marshal(cfg)
	_ = json.Unmarshal(raw, &copied)
	for ai := range copied.ForgeAccounts {
		if copied.ForgeAccounts[ai].TokenEnv != "" {
			copied.ForgeAccounts[ai].TokenEnv = redactEnvName(copied.ForgeAccounts[ai].TokenEnv)
		}
	}
	for ri := range copied.Repositories {
		if copied.Repositories[ri].WebhookSecretEnv != "" {
			copied.Repositories[ri].WebhookSecretEnv = redactEnvName(copied.Repositories[ri].WebhookSecretEnv)
		}
		if copied.Repositories[ri].WebhookSecretOldEnv != "" {
			copied.Repositories[ri].WebhookSecretOldEnv = redactEnvName(copied.Repositories[ri].WebhookSecretOldEnv)
		}
		for rj := range copied.Repositories[ri].Rules {
			for dk := range copied.Repositories[ri].Rules[rj].Destinations {
				d := &copied.Repositories[ri].Rules[rj].Destinations[dk]
				d.URLEnv = redactEnvName(d.URLEnv)
				d.HookURLEnv = redactEnvName(d.HookURLEnv)
				d.AppIDEnv = redactEnvName(d.AppIDEnv)
				d.TokenEnv = redactEnvName(d.TokenEnv)
			}
		}
	}
	if copied.Server.DashboardAuth.PasswordEnv != "" {
		copied.Server.DashboardAuth.PasswordEnv = redactEnvName(copied.Server.DashboardAuth.PasswordEnv)
	}
	if copied.Notifications.DeadLetterWebhookURLEnv != "" {
		copied.Notifications.DeadLetterWebhookURLEnv = redactEnvName(copied.Notifications.DeadLetterWebhookURLEnv)
	}
	var out map[string]any
	raw, _ = json.Marshal(copied)
	_ = json.Unmarshal(raw, &out)
	return out
}

func redactEnvName(value string) string {
	if value == "" {
		return ""
	}
	return "[redacted_env]"
}
