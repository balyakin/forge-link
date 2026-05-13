package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func initCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create starter forgelink.yml and .env.example",
		RunE: func(cmd *cobra.Command, args []string) error {
			files := map[string]string{
				"forgelink.yml":             initConfigYAML,
				".env.example":              initEnvExample,
				"FORGEJO_WEBHOOK_SETUP.md":  initWebhookSetup,
			}
			for path, content := range files {
				if _, err := os.Stat(path); err == nil && !force {
					return fmt.Errorf("%s already exists; pass --force to overwrite", path)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "created %s\n", path)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Forgejo webhook URL: http://localhost:8080/hooks/forgejo/site")
			fmt.Fprintln(cmd.OutOrStdout(), "Webhook setup instructions: FORGEJO_WEBHOOK_SETUP.md")
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing files")
	return cmd
}

const initConfigYAML = `# yaml-language-server: $schema=./schema/forgelink.schema.json
server:
  listen: "127.0.0.1:8080"
  public_base_url: "http://localhost:8080"
  dashboard_enabled: true
  log_level: "info"
  trusted_proxy_cidrs: []
  dashboard_auth:
    enabled: true
    username: "admin"
    password_env: "FORGELINK_DASHBOARD_PASSWORD"

storage:
  sqlite_path: "./data/forgelink.db"
  retention_days: 90

security:
  max_body_bytes: 2097152
  require_signature: true
  allowed_source_cidrs: []
  rate_limit_rpm: 120
  store_raw_payloads: true

queue:
  worker_concurrency: 2
  worker_max_delivery_seconds: 300

notifications:
  dead_letter_webhook_url_env: ""

forge_accounts:
  - id: "home-forgejo"
    type: "forgejo"
    base_url: "http://localhost:3000"
    token_env: "FORGEJO_TOKEN_HOME"

repositories:
  - id: "site"
    forge_account_id: "home-forgejo"
    owner: "acme"
    name: "site"
    default_branch: "main"
    webhook_secret_env: "FORGELINK_SITE_WEBHOOK_SECRET"
    rules:
      - id: "deploy-main"
        enabled: true
        events: ["push"]
        branches: ["main"]
        actors_exclude: ["renovate[bot]", "dependabot[bot]"]
        paths_include: ["**"]
        paths_exclude: ["docs/**", "README.md"]
        destinations:
          - id: "generic-ci"
            adapter: "generic_webhook"
            enabled: true
            url_env: "GENERIC_CI_WEBHOOK_URL"
            method: "POST"
            set_commit_status: false
            status_context: "deploy/generic"
`

const initEnvExample = `FORGELINK_DASHBOARD_PASSWORD=change-me
FORGELINK_SITE_WEBHOOK_SECRET=change-me
FORGEJO_TOKEN_HOME=
GENERIC_CI_WEBHOOK_URL=http://localhost:9090/build
`

const initWebhookSetup = `# Forgejo Webhook Setup

1. Open the repository in Forgejo or Gitea.
2. Go to Settings -> Webhooks -> Add Webhook.
3. Choose Gitea/Forgejo webhook and set Content Type to application/json.
4. Set Target URL to:

   http://localhost:8080/hooks/forgejo/site

5. Set Secret to the value of FORGELINK_SITE_WEBHOOK_SECRET.
6. Enable push events. Add tag push or pull request events only when matching rules are configured.
7. Save the webhook and use Test Delivery/Ping.

ForgeLink expects X-Forgejo-Signature or X-Gitea-Signature to be an HMAC SHA-256 hex digest of the raw JSON payload.
`
