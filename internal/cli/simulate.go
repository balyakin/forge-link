package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"forgelink/internal/config"
	"forgelink/internal/events"
	"forgelink/internal/webhooks"
)

func simulateCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "simulate", Short: "Simulate Forgejo/Gitea webhook"}
	cmd.AddCommand(simulatePushCommand())
	return cmd
}

func simulatePushCommand() *cobra.Command {
	var repoID, payloadPath string
	var eventName string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Simulate a push webhook",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			cfg, _, err := loadConfig(true)
			if err != nil {
				return err
			}
			if dryRun {
				tmpDB := filepath.Join(os.TempDir(), "forgelink-simulate-"+events.NewID("db")+".sqlite")
				cfg.Storage.SQLitePath = tmpDB
				defer os.Remove(tmpDB)
				defer os.Remove(tmpDB + "-wal")
				defer os.Remove(tmpDB + "-shm")
			}
			repo, ok := config.FindRepo(cfg, repoID)
			if !ok {
				return fmt.Errorf("unknown repo %s", repoID)
			}
			raw, err := os.ReadFile(payloadPath)
			if err != nil {
				return err
			}
			a, cleanup, err := openApp(ctx, cfg)
			if err != nil {
				return err
			}
			defer cleanup()
			headers := http.Header{}
			headers.Set("Content-Type", "application/json")
			headers.Set("X-Forgejo-Event", eventName)
			headers.Set("X-Forgejo-Delivery", "simulate-"+repoID)
			if secret := os.Getenv(repo.WebhookSecretEnv); secret != "" {
				headers.Set("X-Forgejo-Signature", webhooks.Sign(raw, secret))
			}
			result, err := a.ProcessPayload(ctx, repoID, headers, raw, "127.0.0.1", "req_simulate")
			if err != nil {
				return err
			}
			if dryRun {
				fmt.Fprintln(cmd.OutOrStdout(), "dry-run: wrote only to a temporary simulation database; providers were not called")
			}
			return printJSON(result)
		},
	}
	cmd.Flags().StringVar(&repoID, "repo", "", "repository config id")
	cmd.Flags().StringVar(&payloadPath, "payload", "", "payload JSON path")
	cmd.Flags().StringVar(&eventName, "event", "push", "Forgejo event header value")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "do not run workers")
	_ = cmd.MarkFlagRequired("repo")
	_ = cmd.MarkFlagRequired("payload")
	return cmd
}
