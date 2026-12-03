package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/projects"
)

func newProjectsCmd(deps AppDeps) *cobra.Command {
	var profiles []string
	var listProfiles bool
	var olderThanStr string
	var minSizeStr string
	var maxDepth int
	var asJSON bool

	cmd := &cobra.Command{
		Use:     "projects [path...]",
		Aliases: []string{"purge"},
		Short:   "Find project-local build and dependency folders",
		RunE: func(cmd *cobra.Command, args []string) error {
			if listProfiles {
				all := projects.DefaultProfiles()
				if asJSON {
					return writeJSON(deps.Stdout, all)
				}
				fmt.Fprintf(deps.Stdout, "%-12s %-16s %s\n", "ID", "NAME", "DESCRIPTION")
				fmt.Fprintln(deps.Stdout, strings.Repeat("-", 76))
				for _, p := range all {
					fmt.Fprintf(deps.Stdout, "%-12s %-16s %s\n", p.ID, p.Name, p.Description)
				}
				return nil
			}

			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}
			minSize, err := format.ParseSize(minSizeStr)
			if err != nil {
				return err
			}

			now := time.Now()
			res, err := projects.Scan(cmd.Context(), projects.ScanOptions{
				HomeDir:  deps.HomeDir,
				Roots:    args,
				Profiles: profiles,
				MinSize:  minSize,
				MinAge:   minAge,
				MaxDepth: maxDepth,
				Now:      now,
			})
			if err != nil {
				return err
			}

			if asJSON {
				return writeJSON(deps.Stdout, res)
			}

			if len(res.Items) == 0 {
				fmt.Fprintln(deps.Stdout, "No project build or dependency folders matched.")
				return nil
			}

			fmt.Fprintf(deps.Stdout, "%-9s %-9s %-18s %6s %10s  %s\n", "SAFETY", "PROFILE", "ARTIFACT", "AGE", "SIZE", "PATH")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 96))
			for _, it := range res.Items {
				fmt.Fprintf(deps.Stdout, "%-9s %-9s %-18s %6s %10s  %s\n",
					strings.ToUpper(string(it.Safety)),
					it.ProfileID,
					format.TruncateEnd(it.Name, 18),
					format.FormatAge(it.ProjectModTime, now),
					format.FormatBytes(it.SizeBytes),
					it.Path,
				)
			}
			fmt.Fprintf(deps.Stdout, "\nTotal: %s (%d folders, %d active, %d protected) | Cleanable: %s\n",
				format.FormatBytes(res.TotalBytes),
				res.TotalCount,
				res.ActiveCount,
				res.ProtectedCount,
				format.FormatBytes(res.CleanableBytes),
			)
			return nil
		},
	}

	cmd.Flags().StringSliceVar(&profiles, "profiles", []string{"all"}, "Ecosystem profiles to scan")
	cmd.Flags().BoolVar(&listProfiles, "list-profiles", false, "List built-in project profiles")
	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Minimum workspace inactivity age such as 7d or 30d")
	cmd.Flags().StringVar(&minSizeStr, "min-size", "0B", "Minimum folder size")
	cmd.Flags().IntVar(&maxDepth, "max-depth", 0, "Maximum search depth beneath scan roots")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	cmd.AddCommand(newProjectsCleanCmd(deps))
	return cmd
}

func newProjectsCleanCmd(deps AppDeps) *cobra.Command {
	var profiles []string
	var staleOnly bool
	var olderThanStr string
	var allItems bool
	var minSizeStr string
	var maxDepth int
	var dryRun bool
	var permanent bool
	var yes bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "clean [path...]",
		Short: "Clean project build and dependency folders",
		RunE: func(cmd *cobra.Command, args []string) error {
			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}
			minSize, err := format.ParseSize(minSizeStr)
			if err != nil {
				return err
			}
			if !staleOnly && minAge == 0 && !allItems {
				return errors.New("select folders with --stale, --older-than <dur>, or --all")
			}

			res, err := projects.Scan(cmd.Context(), projects.ScanOptions{
				HomeDir:  deps.HomeDir,
				Roots:    args,
				Profiles: profiles,
				MinSize:  minSize,
				MinAge:   minAge,
				MaxDepth: maxDepth,
			})
			if err != nil {
				return err
			}

			var chosen []projects.ArtifactItem
			for _, it := range res.Items {
				if it.Protected {
					continue
				}
				if it.Active && !allItems {
					continue
				}
				chosen = append(chosen, it)
			}

			if len(chosen) == 0 {
				if asJSON {
					return writeJSON(deps.Stdout, projects.CleanReport{})
				}
				fmt.Fprintln(deps.Stdout, "No cleanable project folders matched.")
				return nil
			}

			mode := fsutil.ModeTrash
			if permanent {
				mode = fsutil.ModePermanent
			}

			if !asJSON {
				var plannedBytes int64
				fmt.Fprintf(deps.Stdout, "Cleanup plan (mode: %s, dry-run: %t):\n", mode, dryRun)
				for _, it := range chosen {
					plannedBytes += it.SizeBytes
					fmt.Fprintf(deps.Stdout, "  - %-9s %-16s %10s  %s\n", it.ProfileID, it.Name, format.FormatBytes(it.SizeBytes), it.Path)
				}
				fmt.Fprintf(deps.Stdout, "Total size: %s (%d folders)\n", format.FormatBytes(plannedBytes), len(chosen))
			}

			if !dryRun && !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Proceed with project folder cleanup?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			report, err := projects.Clean(cmd.Context(), deps.Deleter, chosen, projects.CleanOptions{
				Mode:        mode,
				DryRun:      dryRun,
				AllowActive: allItems,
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
			fmt.Fprintf(deps.Stdout, "%s: %s (%d folders, %d skipped, %d failed)\n",
				verb,
				format.FormatBytes(report.FreedBytes),
				len(report.Results),
				report.Skipped,
				report.Failed,
			)
			if report.Failed > 0 {
				return fmt.Errorf("%d project folders failed to clean", report.Failed)
			}
			maybePrintCLISupport(deps, report.FreedBytes, dryRun, asJSON)
			return nil
		},
	}

	cmd.Flags().StringSliceVar(&profiles, "profiles", []string{"all"}, "Ecosystem profiles to scan")
	cmd.Flags().BoolVar(&staleOnly, "stale", false, "Clean non-active project folders (older than 7 days)")
	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Minimum workspace inactivity age such as 7d or 30d")
	cmd.Flags().BoolVar(&allItems, "all", false, "Include active project folders")
	cmd.Flags().StringVar(&minSizeStr, "min-size", "0B", "Minimum folder size")
	cmd.Flags().IntVar(&maxDepth, "max-depth", 0, "Maximum search depth beneath scan roots")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned changes without deleting folders")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Delete folders permanently instead of moving to Trash")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}
