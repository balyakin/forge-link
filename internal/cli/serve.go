package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"forgelink/internal/server"
)

func serveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run HTTP daemon and delivery workers",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, path, err := loadConfig(true)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			a, cleanup, err := openApp(ctx, cfg)
			if err != nil {
				return err
			}
			defer cleanup()
			server.Version = Version
			srv, err := server.New(a)
			if err != nil {
				return err
			}
			errCh := make(chan error, 2)
			go func() { errCh <- a.Run(ctx) }()
			go func() { errCh <- srv.Serve(ctx) }()
			fmt.Fprintf(cmd.ErrOrStderr(), "ForgeLink serving %s with config %s\n", cfg.Server.Listen, path)
			err = <-errCh
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}
}
