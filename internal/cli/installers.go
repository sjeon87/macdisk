package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/installers"
)

func newInstallersCmd(deps AppDeps) *cobra.Command {
	var olderThanStr string
	var minSizeStr string
	var kindStr string
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "installers [path...]",
		Short: "Find leftover installer packages and disk images",
		RunE: func(cmd *cobra.Command, args []string) error {
			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}
			minSize, err := format.ParseSize(minSizeStr)
			if err != nil {
				return err
			}

			now := time.Now()
			res, err := installers.Scan(cmd.Context(), installers.ScanOptions{
				HomeDir: deps.HomeDir,
				Roots:   args,
				Kind:    kindStr,
				MinSize: minSize,
				MinAge:  minAge,
				Now:     now,
			})
			if err != nil {
				return err
			}

			if asJSON {
				return writeJSON(deps.Stdout, res)
			}

			if len(res.Items) == 0 {
				fmt.Fprintln(deps.Stdout, "No installer files matched.")
				return nil
			}

			fmt.Fprintf(deps.Stdout, "%-6s %-16s %6s %10s  %s\n", "KIND", "SOURCE", "AGE", "SIZE", "PATH")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 88))
			for _, it := range res.Items {
				fmt.Fprintf(deps.Stdout, "%-6s %-16s %6s %10s  %s\n",
					strings.ToUpper(it.Kind),
					format.TruncateEnd(it.Source, 16),
					format.FormatAge(it.ModTime, now),
					format.FormatBytes(it.SizeBytes),
					it.Path,
				)
			}
			fmt.Fprintf(deps.Stdout, "\nTotal: %s (%d installers)\n",
				format.FormatBytes(res.TotalBytes),
				res.TotalCount,
			)
			return nil
		},
	}

	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Minimum file age such as 7d or 30d")
	cmd.Flags().StringVar(&minSizeStr, "min-size", "0B", "Minimum file size")
	cmd.Flags().StringVar(&kindStr, "kind", "all", "Filter installer kind: all, dmg, pkg, mpkg, iso, xip, or zip")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	cmd.AddCommand(newInstallersCleanCmd(deps))
	return cmd
}

func newInstallersCleanCmd(deps AppDeps) *cobra.Command {
	var allItems bool
	var olderThanStr string
	var kindStr string
	var minSizeStr string
	var dryRun bool
	var permanent bool
	var yes bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "clean [path...]",
		Short: "Remove leftover installer packages and disk images",
		RunE: func(cmd *cobra.Command, args []string) error {
			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}
			minSize, err := format.ParseSize(minSizeStr)
			if err != nil {
				return err
			}
			kindFilter, err := installers.ParseKind(kindStr)
			if err != nil {
				return err
			}
			if !allItems && minAge == 0 && kindFilter == "" {
				return errors.New("select installers with --all, --older-than <dur>, or --kind <kind>")
			}

			res, err := installers.Scan(cmd.Context(), installers.ScanOptions{
				HomeDir: deps.HomeDir,
				Roots:   args,
				Kind:    kindStr,
				MinSize: minSize,
				MinAge:  minAge,
			})
			if err != nil {
				return err
			}

			if len(res.Items) == 0 {
				if asJSON {
					return writeJSON(deps.Stdout, installers.CleanReport{})
				}
				fmt.Fprintln(deps.Stdout, "No installer files matched.")
				return nil
			}

			mode := fsutil.ModeTrash
			if permanent {
				mode = fsutil.ModePermanent
			}

			if !asJSON {
				fmt.Fprintf(deps.Stdout, "Cleanup plan (mode: %s, dry-run: %t):\n", mode, dryRun)
				for _, it := range res.Items {
					fmt.Fprintf(deps.Stdout, "  - %-5s %-16s %10s  %s\n", strings.ToUpper(it.Kind), it.Source, format.FormatBytes(it.SizeBytes), it.Path)
				}
				fmt.Fprintf(deps.Stdout, "Total size: %s (%d files)\n", format.FormatBytes(res.TotalBytes), len(res.Items))
			}

			if !dryRun && !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Remove these installer files?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			report, err := installers.Clean(cmd.Context(), deps.Deleter, res.Items, installers.CleanOptions{
				Mode:   mode,
				DryRun: dryRun,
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
			fmt.Fprintf(deps.Stdout, "%s: %s (%d files, %d failed)\n",
				verb,
				format.FormatBytes(report.FreedBytes),
				len(report.Results),
				report.Failed,
			)
			if report.Failed > 0 {
				return fmt.Errorf("%d installer files failed to remove", report.Failed)
			}
			maybePrintCLISupport(deps, report.FreedBytes, dryRun, asJSON)
			return nil
		},
	}

	cmd.Flags().BoolVar(&allItems, "all", false, "Select all discovered installer files")
	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Select installers older than duration such as 7d or 30d")
	cmd.Flags().StringVar(&kindStr, "kind", "all", "Filter installer kind: all, dmg, pkg, mpkg, iso, xip, or zip")
	cmd.Flags().StringVar(&minSizeStr, "min-size", "0B", "Minimum file size")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned changes without removing files")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Delete files permanently instead of moving to Trash")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}
