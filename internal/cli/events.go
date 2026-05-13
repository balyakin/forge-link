package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"forgelink/internal/app"
	"forgelink/internal/db"
)

func eventsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "events", Short: "Inspect events"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List events",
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
			page, err := store.ListEvents(context.Background(), db.EventFilter{}, db.Pagination{Page: 1, Limit: 50})
			if err != nil {
				return err
			}
			for _, ev := range page.Items {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\t%s\t%s\n", ev.ID, ev.RepoConfigID, ev.EventName, ev.Status, ev.Normalized.CommitSHA)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "show <event_id>",
		Short: "Show event as JSON",
		Args:  cobra.ExactArgs(1),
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
			ev, err := store.GetEvent(context.Background(), args[0])
			if err != nil {
				return err
			}
			deliveries, _ := store.ListDeliveries(context.Background(), db.DeliveryFilter{EventID: ev.ID}, db.Pagination{Page: 1, Limit: 200})
			statusReports, _ := store.ListStatusReportsByEvent(context.Background(), ev.ID)
			return printJSON(map[string]any{
				"event":          ev,
				"deliveries":     deliveries.Items,
				"status_reports": statusReports,
			})
		},
	})
	return cmd
}

func deliveriesCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "deliveries", Short: "Delivery operations"}
	var dryRun, confirm bool
	replay := &cobra.Command{
		Use:   "replay <delivery_id>",
		Short: "Replay delivery",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := loadConfig(true)
			if err != nil {
				return err
			}
			a, cleanup, err := openApp(context.Background(), cfg)
			if err != nil {
				return err
			}
			defer cleanup()
			if dryRun {
				d, err := a.Store.GetDelivery(context.Background(), args[0])
				if err != nil {
					return err
				}
				return printJSON(map[string]any{"dry_run": true, "would_replay": d.ID})
			}
			d, err := a.TriggerManualReplay(context.Background(), args[0], appActorCLI(), confirm)
			if err != nil {
				return err
			}
			return printJSON(d)
		},
	}
	replay.Flags().BoolVar(&dryRun, "dry-run", false, "show replay without creating it")
	replay.Flags().BoolVar(&confirm, "confirm", false, "confirm replay")
	cmd.AddCommand(replay)
	return cmd
}

func appActorCLI() app.AuditActor {
	return app.AuditActor{Type: "cli", ID: "cli"}
}
