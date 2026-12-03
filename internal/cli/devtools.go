package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/devtools"
	"github.com/jeon/macdisk/internal/format"
)

type devtoolsListJSON struct {
	Commands []devtools.Status `json:"commands"`
}

func newDevtoolsCmd(deps AppDeps) *cobra.Command {
	var asJSON bool
	var installedOnly bool

	cmd := &cobra.Command{
		Use:     "devtools",
		Aliases: []string{"dev", "tools"},
		Short:   "List and run the built-in cleanup commands of developer tools",
		Long: "List and run the built-in optimize and prune commands of developer tools,\n" +
			"for example \"brew cleanup\", \"pnpm store prune\", and \"docker builder prune\".\n\n" +
			"Kind \"optimize\" removes only stale or unused data and keeps the warm cache.\n" +
			"Kind \"purge\" removes the full cache. The tool downloads or builds the data again.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			statuses := devtools.Resolve(devtools.DefaultCatalog(), *deps.DevResolver)
			if installedOnly {
				filtered := statuses[:0:0]
				for _, st := range statuses {
					if st.Installed {
						filtered = append(filtered, st)
					}
				}
				statuses = filtered
			}

			if asJSON {
				return writeJSON(deps.Stdout, devtoolsListJSON{Commands: statuses})
			}

			fmt.Fprintf(deps.Stdout, "%-26s %-9s %-8s %-10s %s\n", "ID", "KIND", "SAFETY", "STATUS", "COMMAND")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 88))
			installed := 0
			for _, st := range statuses {
				status := "missing"
				if st.Installed {
					status = "ready"
					installed++
				}
				fmt.Fprintf(deps.Stdout, "%-26s %-9s %-8s %-10s %s\n",
					st.ID,
					strings.ToUpper(string(st.Kind)),
					strings.ToUpper(string(st.Safety)),
					status,
					st.ResolvedCommandLine(),
				)
			}
			fmt.Fprintf(deps.Stdout, "\n%d of %d commands are ready.\n", installed, len(statuses))
			return nil
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	cmd.Flags().BoolVar(&installedOnly, "installed", false, "Show only commands whose tool is installed")
	cmd.AddCommand(newDevtoolsRunCmd(deps))
	return cmd
}

func newDevtoolsRunCmd(deps AppDeps) *cobra.Command {
	var sel devtools.Selection
	var dryRun bool
	var yes bool
	var allowActive bool
	var asJSON bool
	var noMeasure bool
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:   "run [id...]",
		Short: "Run selected developer tool cleanup commands",
		Example: "  macdisk devtools run --optimize --dry-run\n" +
			"  macdisk devtools run brew-cleanup pnpm-store-prune\n" +
			"  macdisk devtools run --safe --yes",
		RunE: func(cmd *cobra.Command, args []string) error {
			sel.IDs = append(sel.IDs, args...)
			if sel.Empty() {
				return errors.New("select commands with an ID, --optimize, --safe, or --all")
			}

			statuses := devtools.Resolve(devtools.DefaultCatalog(), *deps.DevResolver)
			chosen, err := devtools.Select(statuses, sel)
			if err != nil {
				return err
			}
			if len(chosen) == 0 {
				if asJSON {
					return writeJSON(deps.Stdout, devtools.Report{})
				}
				fmt.Fprintln(deps.Stdout, "No matching installed dev tool commands found.")
				return nil
			}

			if !asJSON {
				fmt.Fprintf(deps.Stdout, "Command plan (dry-run: %t):\n", dryRun)
				for _, st := range chosen {
					fmt.Fprintf(deps.Stdout, "  - %-26s %-8s %-7s %s\n",
						st.ID,
						strings.ToUpper(string(st.Kind)),
						strings.ToUpper(string(st.Safety)),
						st.ResolvedCommandLine(),
					)
					if st.Safety == caches.SafetyCaution {
						fmt.Fprintf(deps.Stdout, "      CAUTION: %s\n", st.Description)
					}
				}
			}
			if dryRun {
				report, err := devtools.Run(cmd.Context(), chosen, devtools.RunOptions{
					HomeDir:  deps.HomeDir,
					Resolver: *deps.DevResolver,
					DryRun:   true,
				})
				if err != nil {
					return err
				}
				if asJSON {
					return writeJSON(deps.Stdout, report)
				}
				fmt.Fprintf(deps.Stdout, "Dry run: %d commands not started.\n", len(report.Results))
				return nil
			}

			if !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Run these commands?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			opts := devtools.RunOptions{
				HomeDir:     deps.HomeDir,
				Resolver:    *deps.DevResolver,
				Timeout:     timeout,
				Measure:     !noMeasure,
				ActiveCheck: deps.ActiveCheck,
				AllowActive: allowActive,
			}
			if !asJSON {
				opts.Output = deps.Stdout
			}
			report, err := devtools.Run(cmd.Context(), chosen, opts)
			if err != nil {
				return err
			}

			if asJSON {
				return writeJSON(deps.Stdout, report)
			}

			fmt.Fprintln(deps.Stdout, "\nSummary:")
			for _, r := range report.Results {
				state := "ok"
				if r.Skipped {
					state = "SKIP"
				} else if r.Error != "" {
					state = "FAILED"
				}
				freed := "-"
				if r.Measured {
					freed = format.FormatBytes(r.FreedBytes)
				}
				fmt.Fprintf(deps.Stdout, "  %-6s %-26s %10s  %s\n", state, r.ID, freed, r.Duration.Round(100*time.Millisecond))
				if r.Skipped && r.SkipReason != "" {
					fmt.Fprintf(deps.Stdout, "         %s\n", r.SkipReason)
				} else if r.Error != "" {
					fmt.Fprintf(deps.Stdout, "         %s\n", r.Error)
				}
			}
			if report.Skipped > 0 {
				fmt.Fprintf(deps.Stdout, "Freed in linked cache folders: %s (%d commands, %d skipped, %d failed)\n",
					format.FormatBytes(report.FreedBytes),
					len(report.Results),
					report.Skipped,
					report.Failed,
				)
			} else {
				fmt.Fprintf(deps.Stdout, "Freed in linked cache folders: %s (%d commands, %d failed)\n",
					format.FormatBytes(report.FreedBytes),
					len(report.Results),
					report.Failed,
				)
			}
			if report.Failed > 0 {
				return fmt.Errorf("%d dev tool commands failed", report.Failed)
			}
			maybePrintCLISupport(deps, report.FreedBytes, false, asJSON)
			return nil
		},
	}

	cmd.Flags().BoolVar(&sel.Optimize, "optimize", false, "Select all installed safe commands of kind optimize")
	cmd.Flags().BoolVar(&sel.Safe, "safe", false, "Select all installed safe commands, optimize and purge")
	cmd.Flags().BoolVar(&sel.All, "all", false, "Select all installed commands, including caution commands")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show the command plan without running commands")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&allowActive, "allow-active", false, "Run commands even when owner processes are active")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	cmd.Flags().BoolVar(&noMeasure, "no-measure", false, "Do not measure linked cache folders before and after")
	cmd.Flags().DurationVar(&timeout, "timeout", devtools.DefaultTimeout, "Time limit for each command")
	return cmd
}
