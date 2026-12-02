package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/apps"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

func newAppsCmd(deps AppDeps) *cobra.Command {
	var leftovers bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "apps",
		Short: "Inspect installed macOS apps and orphaned Library leftovers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := apps.Scan(cmd.Context(), *deps.AppConfig)
			if err != nil {
				return err
			}

			if asJSON {
				if leftovers {
					return writeJSON(deps.Stdout, res.Orphans)
				}
				return writeJSON(deps.Stdout, res)
			}

			if leftovers {
				if len(res.Orphans) == 0 {
					fmt.Fprintln(deps.Stdout, "No orphaned app leftovers found.")
					return nil
				}
				fmt.Fprintf(deps.Stdout, "%-42s %6s %10s\n", "IDENTIFIER", "ITEMS", "TOTAL")
				fmt.Fprintln(deps.Stdout, strings.Repeat("-", 62))
				for _, o := range res.Orphans {
					fmt.Fprintf(deps.Stdout, "%-42s %6d %10s\n",
						format.TruncateEnd(o.Identifier, 42),
						len(o.Artifacts),
						format.FormatBytes(o.TotalSize),
					)
				}
				return nil
			}

			if len(res.Apps) == 0 {
				fmt.Fprintln(deps.Stdout, "No installed applications found.")
				return nil
			}
			fmt.Fprintf(deps.Stdout, "%-26s %-32s %10s %10s\n", "NAME", "BUNDLE ID", "BUNDLE", "TOTAL")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 84))
			for _, ap := range res.Apps {
				fmt.Fprintf(deps.Stdout, "%-26s %-32s %10s %10s\n",
					format.TruncateEnd(ap.Name, 26),
					format.TruncateEnd(ap.BundleID, 32),
					format.FormatBytes(ap.BundleSize),
					format.FormatBytes(ap.TotalSize),
				)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&leftovers, "leftovers", false, "Show only orphaned ~/Library leftovers")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	cmd.AddCommand(newAppsInspectCmd(deps), newAppsRemoveCmd(deps))
	return cmd
}

func newAppsInspectCmd(deps AppDeps) *cobra.Command {
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "inspect <name-or-bundle-id>",
		Short: "Show bundle and ~/Library artifacts for one application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := apps.Scan(cmd.Context(), *deps.AppConfig)
			if err != nil {
				return err
			}

			appMatch, orphanMatch, found := findAppOrOrphan(res, args[0])
			if !found {
				return fmt.Errorf("no installed app or orphan matched %q", args[0])
			}

			if appMatch != nil {
				if asJSON {
					return writeJSON(deps.Stdout, appMatch)
				}
				fmt.Fprintf(deps.Stdout, "Name: %s\nBundle ID: %s\nVersion: %s\nBundle: %s (%s)\nTotal Size: %s\n",
					appMatch.Name,
					appMatch.BundleID,
					appMatch.Version,
					appMatch.BundlePath,
					format.FormatBytes(appMatch.BundleSize),
					format.FormatBytes(appMatch.TotalSize),
				)
				printArtifacts(deps.Stdout, appMatch.Artifacts)
				return nil
			}

			if asJSON {
				return writeJSON(deps.Stdout, orphanMatch)
			}
			fmt.Fprintf(deps.Stdout, "Orphan Identifier: %s\nTotal Size: %s\n",
				orphanMatch.Identifier,
				format.FormatBytes(orphanMatch.TotalSize),
			)
			printArtifacts(deps.Stdout, orphanMatch.Artifacts)
			return nil
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}

func newAppsRemoveCmd(deps AppDeps) *cobra.Command {
	var dataOnly bool
	var dryRun bool
	var permanent bool
	var yes bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "remove <name-or-bundle-id>",
		Short: "Remove an application and its ~/Library artifacts",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := apps.Scan(cmd.Context(), *deps.AppConfig)
			if err != nil {
				return err
			}

			appMatch, orphanMatch, found := findAppOrOrphan(res, args[0])
			if !found {
				return fmt.Errorf("no installed app or orphan matched %q", args[0])
			}

			var paths []string
			var totalBytes int64
			if appMatch != nil {
				if !dataOnly {
					paths = append(paths, appMatch.BundlePath)
					totalBytes += appMatch.BundleSize
				}
				for _, art := range appMatch.Artifacts {
					paths = append(paths, art.Path)
					totalBytes += art.SizeBytes
				}
			} else if orphanMatch != nil {
				for _, art := range orphanMatch.Artifacts {
					paths = append(paths, art.Path)
					totalBytes += art.SizeBytes
				}
			}

			if len(paths) == 0 {
				fmt.Fprintln(deps.Stdout, "No removable paths matched.")
				return nil
			}

			mode := fsutil.ModeTrash
			if permanent {
				mode = fsutil.ModePermanent
			}

			if !asJSON {
				fmt.Fprintf(deps.Stdout, "Removal plan (mode: %s, dry-run: %t, total: %s):\n", mode, dryRun, format.FormatBytes(totalBytes))
				for _, p := range paths {
					fmt.Fprintf(deps.Stdout, "  - %s\n", p)
				}
			}

			if !dryRun && !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Remove these application files?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			records := make([]fsutil.DeleteRecord, 0, len(paths))
			failed := 0
			var freed int64
			for _, p := range paths {
				rec, derr := deps.Deleter.Delete(cmd.Context(), p, mode, dryRun)
				records = append(records, rec)
				if derr != nil {
					failed++
				} else {
					freed += rec.Bytes
				}
			}

			if asJSON {
				return writeJSON(deps.Stdout, records)
			}
			fmt.Fprintf(deps.Stdout, "Processed %d items (%s), failed: %d\n", len(records), format.FormatBytes(freed), failed)
			if failed > 0 {
				return fmt.Errorf("%d items failed to remove", failed)
			}
			maybePrintCLISupport(deps, freed, dryRun, asJSON)
			return nil
		},
	}

	cmd.Flags().BoolVar(&dataOnly, "data-only", false, "Remove ~/Library data only and keep the .app bundle")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned changes without removing files")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Delete items permanently instead of moving to Trash")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}

func findAppOrOrphan(res *apps.ScanResult, query string) (*apps.AppInfo, *apps.OrphanGroup, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	qStem := strings.TrimSuffix(q, ".app")

	for i := range res.Apps {
		ap := &res.Apps[i]
		stem := strings.ToLower(strings.TrimSuffix(filepath.Base(ap.BundlePath), ".app"))
		if strings.ToLower(ap.BundleID) == q || strings.ToLower(ap.Name) == q || stem == qStem {
			return ap, nil, true
		}
	}
	for i := range res.Orphans {
		o := &res.Orphans[i]
		if strings.ToLower(o.Identifier) == q {
			return nil, o, true
		}
	}
	return nil, nil, false
}

func printArtifacts(w interface{ Write([]byte) (int, error) }, arts []apps.Artifact) {
	if len(arts) == 0 {
		fmt.Fprintln(w, "Artifacts: none")
		return
	}
	fmt.Fprintln(w, "Artifacts:")
	for _, a := range arts {
		fmt.Fprintf(w, "  - [%-22s] %10s  %s\n", a.Kind, format.FormatBytes(a.SizeBytes), a.Path)
	}
}
