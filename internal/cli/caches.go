package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

type cachesListJSON struct {
	Targets          []caches.CacheTarget `json:"targets"`
	TotalReclaimable int64                `json:"total_reclaimable"`
}

func newCachesCmd(deps AppDeps) *cobra.Command {
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "caches",
		Short: "Inspect and clean macOS and developer caches",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := caches.ScanWithChecker(cmd.Context(), deps.HomeDir, deps.ActiveCheck)
			if err != nil {
				return err
			}

			var total int64
			for _, t := range targets {
				if t.Exists {
					total += t.SizeBytes
				}
			}

			if asJSON {
				return writeJSON(deps.Stdout, cachesListJSON{
					Targets:          targets,
					TotalReclaimable: total,
				})
			}

			fmt.Fprintf(deps.Stdout, "%-20s %-8s %-24s %10s  %s\n", "ID", "SAFETY", "NAME", "SIZE", "PATH")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 88))
			for _, t := range targets {
				sizeText := "missing"
				if t.Exists {
					sizeText = format.FormatBytes(t.SizeBytes)
				}
				fmt.Fprintf(deps.Stdout, "%-20s %-8s %-24s %10s  %s\n",
					t.ID,
					strings.ToUpper(string(t.Safety)),
					format.TruncateEnd(t.Name, 24),
					sizeText,
					t.Path,
				)
			}
			fmt.Fprintf(deps.Stdout, "\nTotal reclaimable: %s\n", format.FormatBytes(total))
			return nil
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	cmd.AddCommand(newCachesCleanCmd(deps))
	return cmd
}

func newCachesCleanCmd(deps AppDeps) *cobra.Command {
	var safeOnly bool
	var targetIDs []string
	var allTargets bool
	var dryRun bool
	var permanent bool
	var yes bool
	var allowActive bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Clean selected macOS and developer cache targets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !safeOnly && !allTargets && len(targetIDs) == 0 {
				return errors.New("select targets with --safe, --target <id>, or --all")
			}

			scanned, err := caches.ScanWithChecker(cmd.Context(), deps.HomeDir, deps.ActiveCheck)
			if err != nil {
				return err
			}

			chosen, err := filterCacheTargets(scanned, safeOnly, allTargets, targetIDs)
			if err != nil {
				return err
			}
			if len(chosen) == 0 {
				if asJSON {
					return writeJSON(deps.Stdout, caches.CleanReport{})
				}
				fmt.Fprintln(deps.Stdout, "No matching non-empty cache targets found.")
				return nil
			}

			mode := fsutil.ModeTrash
			if permanent {
				mode = fsutil.ModePermanent
			}

			for _, t := range chosen {
				if t.Strategy == caches.StrategyEmptyTrash && mode != fsutil.ModePermanent {
					return errors.New("target \"trash\" requires --permanent")
				}
			}

			if !asJSON {
				var plannedBytes int64
				fmt.Fprintf(deps.Stdout, "Cleanup plan (mode: %s, dry-run: %t):\n", mode, dryRun)
				for _, t := range chosen {
					plannedBytes += t.SizeBytes
					fmt.Fprintf(deps.Stdout, "  - %-18s %10s  %s\n", t.ID, format.FormatBytes(t.SizeBytes), t.Path)
				}
				fmt.Fprintf(deps.Stdout, "Total size: %s\n", format.FormatBytes(plannedBytes))
			}

			if !dryRun && !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Proceed with cache cleanup?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			report, err := caches.Clean(cmd.Context(), deps.Deleter, chosen, caches.CleanOptions{
				Mode:        mode,
				DryRun:      dryRun,
				ActiveCheck: deps.ActiveCheck,
				AllowActive: allowActive,
				HomeDir:     deps.HomeDir,
			})
			if err != nil {
				return err
			}

			if asJSON {
				return writeJSON(deps.Stdout, report)
			}

			verb := "Moved to Trash"
			if permanent {
				verb = "Deleted permanently"
			}
			if dryRun {
				verb = "Dry-run checked"
			}
			if report.Skipped > 0 {
				fmt.Fprintf(deps.Stdout, "%s: %s (%d entries, %d skipped, %d failed)\n",
					verb,
					format.FormatBytes(report.FreedBytes),
					len(report.Results),
					report.Skipped,
					report.Failed,
				)
			} else {
				fmt.Fprintf(deps.Stdout, "%s: %s (%d entries, %d failed)\n",
					verb,
					format.FormatBytes(report.FreedBytes),
					len(report.Results),
					report.Failed,
				)
			}
			if report.Failed > 0 {
				return fmt.Errorf("%d cache items failed to clean", report.Failed)
			}
			maybePrintCLISupport(deps, report.FreedBytes, dryRun, asJSON)
			return nil
		},
	}

	cmd.Flags().BoolVar(&safeOnly, "safe", false, "Select all safe cache targets")
	cmd.Flags().StringSliceVar(&targetIDs, "target", nil, "Select cache targets by ID")
	cmd.Flags().BoolVar(&allTargets, "all", false, "Select all safe and caution cache targets")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned changes without removing files")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Delete items permanently instead of moving to Trash")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&allowActive, "allow-active", false, "Clean caches even when owner processes are active")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	return cmd
}

func filterCacheTargets(scanned []caches.CacheTarget, safeOnly, allTargets bool, targetIDs []string) ([]caches.CacheTarget, error) {
	byID := make(map[string]caches.CacheTarget, len(scanned))
	for _, t := range scanned {
		byID[t.ID] = t
	}

	want := make(map[string]bool)
	for _, id := range targetIDs {
		cleanID := strings.TrimSpace(id)
		if _, ok := byID[cleanID]; !ok {
			return nil, fmt.Errorf("unknown cache target ID %q", cleanID)
		}
		want[cleanID] = true
	}

	var chosen []caches.CacheTarget
	for _, t := range scanned {
		selected := want[t.ID]
		if safeOnly && t.Safety == caches.SafetySafe {
			selected = true
		}
		if allTargets && (t.Safety == caches.SafetySafe || t.Safety == caches.SafetyCaution) {
			selected = true
		}
		if selected && t.Exists && t.SizeBytes > 0 {
			chosen = append(chosen, t)
		}
	}
	return chosen, nil
}
