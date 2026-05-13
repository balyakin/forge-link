package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"forgelink/internal/actionslint"
	"forgelink/internal/assets"
	"forgelink/internal/config"
)

func doctorCommand() *cobra.Command {
	var diffFrom string
	var diffUsername string
	var diffPasswordEnv string
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Run operational checks",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, path, err := config.Load(configPath)
			status := "OK"
			if err != nil {
				fmt.Fprintln(cmd.OutOrStdout(), "FAIL config parse:", err)
				fmt.Fprintln(cmd.OutOrStdout(), "FAIL: ForgeLink cannot run. Fix the errors above.")
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "OK   config parsed:", path)
			if verr := config.Validate(cfg); verr != nil {
				for _, e := range verr.Errors {
					fmt.Fprintln(cmd.OutOrStdout(), "FAIL", e)
				}
				for _, w := range verr.Warnings {
					fmt.Fprintln(cmd.OutOrStdout(), "WARN", w)
				}
				if verr.HasErrors() {
					status = "FAIL"
				} else if len(verr.Warnings) > 0 {
					status = "WARN"
				}
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), "OK   config validation")
			}
			if err := config.ValidateStoragePath(cfg.Storage.SQLitePath); err != nil {
				fmt.Fprintln(cmd.OutOrStdout(), "FAIL sqlite path:", err)
				status = "FAIL"
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), "OK   sqlite path writable")
			}
			if warn := doctorProviderURLs(cmd, cfg); warn && status == "OK" {
				status = "WARN"
			}
			if warn := doctorForgeReachability(cmd, cfg); warn && status == "OK" {
				status = "WARN"
			}
			report, _ := actionslint.Lint(".")
			blockers, warnings := lintCounts(report)
			fmt.Fprintf(cmd.OutOrStdout(), "OK   actions workflows scanned: %d, warnings: %d, blockers: %d\n", len(report.Workflows), warnings, blockers)
			if blockers > 0 && status == "OK" {
				status = "WARN"
			}
			if diffFrom != "" {
				if warn, err := doctorDiff(diffFrom, cfg, diffUsername, diffPasswordEnv); err != nil {
					fmt.Fprintln(cmd.OutOrStdout(), "FAIL config diff:", err)
					status = "FAIL"
				} else if warn {
					fmt.Fprintln(cmd.OutOrStdout(), "WARN config differs from running instance")
					if status == "OK" {
						status = "WARN"
					}
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), "OK   config matches running instance")
				}
			}
			switch status {
			case "FAIL":
				fmt.Fprintln(cmd.OutOrStdout(), "FAIL: ForgeLink cannot run. Fix the errors above.")
				return fmt.Errorf("doctor failed")
			case "WARN":
				fmt.Fprintln(cmd.OutOrStdout(), "WARN: ForgeLink can run, but some checks need attention.")
			default:
				fmt.Fprintln(cmd.OutOrStdout(), "OK: ForgeLink is ready.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&diffFrom, "diff-from", "", "compare with running ForgeLink base URL")
	cmd.Flags().StringVar(&diffUsername, "diff-username", "", "Basic Auth username for --diff-from")
	cmd.Flags().StringVar(&diffPasswordEnv, "diff-password-env", "", "environment variable containing Basic Auth password for --diff-from")
	return cmd
}

func doctorDiff(base string, cfg *config.Config, username, passwordEnv string) (bool, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(base, "/")+"/api/v1/config/summary", nil)
	if err != nil {
		return false, err
	}
	if username != "" || passwordEnv != "" {
		if username == "" || passwordEnv == "" {
			return false, fmt.Errorf("pass both --diff-username and --diff-password-env")
		}
		password := os.Getenv(passwordEnv)
		if password == "" {
			return false, fmt.Errorf("environment variable %s is empty", passwordEnv)
		}
		req.SetBasicAuth(username, password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return false, fmt.Errorf("running instance requires credentials; pass --diff-username and --diff-password-env")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("running instance returned HTTP %d", resp.StatusCode)
	}
	var current any
	if err := json.NewDecoder(resp.Body).Decode(&current); err != nil {
		return false, err
	}
	next := config.RedactedSummary(cfg)
	rawCurrent, _ := json.Marshal(current)
	rawNext, _ := json.Marshal(next)
	return !reflect.DeepEqual(bytes.TrimSpace(rawCurrent), bytes.TrimSpace(rawNext)), nil
}

func lintCounts(report actionslint.Report) (int, int) {
	blockers := 0
	warnings := 0
	for _, workflow := range report.Workflows {
		blockers += len(workflow.Blockers)
		warnings += len(workflow.Warnings)
	}
	return blockers, warnings
}

func doctorProviderURLs(cmd *cobra.Command, cfg *config.Config) bool {
	warn := false
	for _, repo := range cfg.Repositories {
		for _, rule := range repo.Rules {
			for _, dest := range rule.Destinations {
				if !dest.IsEnabled() {
					continue
				}
				envName := ""
				switch dest.Adapter {
				case "generic_webhook":
					envName = dest.URLEnv
				case "vercel_deploy_hook", "netlify_build_hook":
					envName = dest.HookURLEnv
				}
				if envName == "" {
					continue
				}
				raw := os.Getenv(envName)
				if raw == "" {
					fmt.Fprintf(cmd.OutOrStdout(), "WARN provider URL env %s is not set for destination %s\n", envName, dest.ID)
					warn = true
					continue
				}
				parsed, err := url.Parse(raw)
				if err != nil || parsed.Scheme == "" || parsed.Host == "" {
					fmt.Fprintf(cmd.OutOrStdout(), "WARN provider URL env %s is not a valid absolute URL\n", envName)
					warn = true
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "OK   provider URL env %s looks valid\n", envName)
				}
			}
		}
	}
	return warn
}

func doctorForgeReachability(cmd *cobra.Command, cfg *config.Config) bool {
	warn := false
	client := &http.Client{Timeout: 5 * time.Second}
	for _, account := range cfg.ForgeAccounts {
		if account.TokenEnv == "" || os.Getenv(account.TokenEnv) == "" {
			continue
		}
		req, err := http.NewRequest(http.MethodGet, strings.TrimRight(account.BaseURL, "/")+"/api/v1/version", nil)
		if err != nil {
			fmt.Fprintf(cmd.OutOrStdout(), "WARN forge account %s base_url is invalid\n", account.ID)
			warn = true
			continue
		}
		req.Header.Set("Authorization", "token "+os.Getenv(account.TokenEnv))
		resp, err := client.Do(req)
		if err != nil {
			fmt.Fprintf(cmd.OutOrStdout(), "WARN forge account %s API not reachable: %v\n", account.ID, err)
			warn = true
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 500 {
			fmt.Fprintf(cmd.OutOrStdout(), "WARN forge account %s API returned HTTP %d\n", account.ID, resp.StatusCode)
			warn = true
		} else {
			fmt.Fprintf(cmd.OutOrStdout(), "OK   forge account %s API reachable\n", account.ID)
		}
	}
	return warn
}

func configCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Config utilities"}
	cmd.AddCommand(&cobra.Command{
		Use:   "validate",
		Short: "Validate config",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := config.Load(configPath)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), err)
				return err
			}
			if verr := config.Validate(cfg); verr != nil {
				for _, e := range verr.Errors {
					fmt.Fprintln(cmd.ErrOrStderr(), e)
				}
				for _, w := range verr.Warnings {
					fmt.Fprintln(cmd.ErrOrStderr(), "warning:", w)
				}
				if verr.HasErrors() {
					return verr
				}
			}
			fmt.Fprintln(cmd.OutOrStdout(), "config valid")
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "schema",
		Short: "Print JSON Schema",
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := assets.ConfigSchemaJSON()
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(raw)
			return err
		},
	})
	return cmd
}
