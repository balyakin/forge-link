package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"forgelink/internal/adapters"
	"forgelink/internal/config"
	"forgelink/internal/events"
)

func destinationsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "destinations", Short: "Destination operations"}
	var dryRun, confirm bool
	test := &cobra.Command{
		Use:   "test <repo_config_id> <destination_id>",
		Short: "Trigger a destination with a synthetic event",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := loadConfig(true)
			if err != nil {
				return err
			}
			repo, ok := config.FindRepo(cfg, args[0])
			if !ok {
				return fmt.Errorf("unknown repo %s", args[0])
			}
			_, dest, ok := config.FindDestination(*repo, args[1])
			if !ok {
				return fmt.Errorf("unknown destination %s", args[1])
			}
			event := events.NormalizedEvent{
				ID:        events.NewID("evt"),
				Provider:  "forgelink",
				EventName: "push",
				Repo:      events.RepoRef{Owner: repo.Owner, Name: repo.Name, FullName: repo.Owner + "/" + repo.Name, DefaultBranch: repo.DefaultBranch},
				Actor:     events.Actor{Username: "forgelink-cli"},
				Branch:    repo.DefaultBranch,
				CommitSHA: "0000000000000000000000000000000000000000",
			}
			if dryRun {
				return printJSON(map[string]any{"dry_run": true, "destination": dest.ID, "adapter": dest.Adapter})
			}
			if !confirm {
				return fmt.Errorf("destination test requires --confirm unless --dry-run is used")
			}
			reg := adapters.NewRegistry()
			adapter, ok := reg.Get(dest.Adapter)
			if !ok {
				return fmt.Errorf("adapter %s not registered", dest.Adapter)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(dest.TimeoutSeconds)*time.Second)
			defer cancel()
			result, err := adapter.Trigger(ctx, adapters.TriggerInput{Event: event, Destination: *dest, PublicBaseURL: cfg.Server.PublicBaseURL})
			if err != nil {
				return err
			}
			return printJSON(result)
		},
	}
	test.Flags().BoolVar(&dryRun, "dry-run", false, "show request without calling provider")
	test.Flags().BoolVar(&confirm, "confirm", false, "confirm provider call")
	cmd.AddCommand(test)
	return cmd
}
