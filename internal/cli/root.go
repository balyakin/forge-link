package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"forgelink/internal/app"
	"forgelink/internal/config"
	"forgelink/internal/db"
)

var (
	configPath string
	noColor    bool
	Version    = "dev"
)

func Execute() {
	root := rootCommand()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func rootCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "forgelink",
		Short:         "ForgeLink automation bridge for Forgejo/Gitea",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.PersistentFlags().StringVar(&configPath, "config", "", "path to forgelink.yml")
	cmd.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable ANSI colors")
	cmd.AddCommand(serveCommand())
	cmd.AddCommand(initCommand())
	cmd.AddCommand(configCommand())
	cmd.AddCommand(doctorCommand())
	cmd.AddCommand(simulateCommand())
	cmd.AddCommand(eventsCommand())
	cmd.AddCommand(deliveriesCommand())
	cmd.AddCommand(destinationsCommand())
	cmd.AddCommand(dbCommand())
	cmd.AddCommand(auditCommand())
	cmd.AddCommand(lintActionsCommand())
	cmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(cmd.OutOrStdout(), Version)
		},
	})
	return cmd
}

func loadConfig(validate bool) (*config.Config, string, error) {
	cfg, path, err := config.Load(configPath)
	if err != nil {
		return nil, "", err
	}
	if validate {
		if verr := config.Validate(cfg); verr != nil && verr.HasErrors() {
			return nil, "", verr
		}
	}
	return cfg, path, nil
}

func openStore(ctx context.Context, cfg *config.Config) (*db.Store, error) {
	return db.Open(ctx, cfg.Storage.SQLitePath)
}

func openApp(ctx context.Context, cfg *config.Config) (*app.App, func(), error) {
	store, err := openStore(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slogLevel(cfg.Server.LogLevel)}))
	a := app.New(cfg, store, logger)
	return a, func() { _ = store.Close() }, nil
}

func slogLevel(level string) slog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
