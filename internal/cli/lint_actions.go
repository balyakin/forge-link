package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"forgelink/internal/actionslint"
)

func lintActionsCommand() *cobra.Command {
	var path string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "lint-actions",
		Short: "Lint GitHub/Forgejo Actions workflow portability",
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := actionslint.Lint(path)
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(report)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "ForgeLink Actions Lint Report")
			if len(report.Workflows) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No workflows found.")
				return nil
			}
			for _, wf := range report.Workflows {
				fmt.Fprintf(cmd.OutOrStdout(), "\nWorkflow: %s\nStatus: %s\n", wf.Path, wf.Status)
				if len(wf.Blockers) > 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "Blockers:")
					for _, f := range wf.Blockers {
						fmt.Fprintln(cmd.OutOrStdout(), "-", f.Message)
					}
				}
				if len(wf.Warnings) > 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "Warnings:")
					for _, f := range wf.Warnings {
						fmt.Fprintln(cmd.OutOrStdout(), "-", f.Message)
					}
				}
				for _, suggestion := range wf.Suggestions {
					fmt.Fprintln(cmd.OutOrStdout(), "Suggested next step:", suggestion)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&path, "path", ".", "repository path")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}
