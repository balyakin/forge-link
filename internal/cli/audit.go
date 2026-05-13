package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"forgelink/internal/db"
)

func auditCommand() *cobra.Command {
	var format string
	cmd := &cobra.Command{Use: "audit", Short: "Audit log operations"}
	cmd.AddCommand(&cobra.Command{
		Use:   "export",
		Short: "Export audit log",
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
			items := []any{}
			for page := 1; ; page++ {
				chunk, err := store.ListAudit(context.Background(), db.Pagination{Page: page, Limit: 200})
				if err != nil {
					return err
				}
				if len(chunk) == 0 {
					break
				}
				for _, item := range chunk {
					items = append(items, item)
				}
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			if format == "ndjson" {
				for _, item := range items {
					if err := enc.Encode(item); err != nil {
						return err
					}
				}
				return nil
			}
			if format != "json" {
				return fmt.Errorf("format must be json or ndjson")
			}
			enc.SetIndent("", "  ")
			return enc.Encode(items)
		},
	})
	cmd.PersistentFlags().StringVar(&format, "format", "json", "json or ndjson")
	return cmd
}
