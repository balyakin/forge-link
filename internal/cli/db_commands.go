package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

func dbCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "db", Short: "Database operations"}
	cmd.AddCommand(dbPruneCommand())
	cmd.AddCommand(dbBackupCommand())
	return cmd
}

func dbPruneCommand() *cobra.Command {
	var dryRun, confirm bool
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Prune old events according to retention_days",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := loadConfig(false)
			if err != nil {
				return err
			}
			store, err := openStore(context.Background(), cfg)
			if err != nil {
				return err
			}
			defer store.Close()
			retentionDays := cfg.Storage.RetentionDaysValue()
			if retentionDays == 0 {
				return fmt.Errorf("retention_days is 0; pruning is disabled")
			}
			run := confirm && !dryRun
			counts, err := store.Prune(context.Background(), time.Now().UTC().AddDate(0, 0, -retentionDays), !run)
			if err != nil {
				return err
			}
			return printJSON(map[string]any{"dry_run": !run, "counts": counts})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", true, "show counts without deleting")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "perform deletion")
	return cmd
}

func dbBackupCommand() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Create SQLite backup",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := loadConfig(false)
			if err != nil {
				return err
			}
			store, err := openStore(context.Background(), cfg)
			if err != nil {
				return err
			}
			defer store.Close()
			if err := store.Backup(context.Background(), output); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), output)
			return nil
		},
	}
	cmd.Flags().StringVar(&output, "output", "", "backup DB path")
	_ = cmd.MarkFlagRequired("output")
	return cmd
}
