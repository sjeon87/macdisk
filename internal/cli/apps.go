package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/apps"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

func scanApps(ctx context.Context, deps AppDeps) (*apps.ScanResult, error) {
	var cfg apps.Config
	if deps.AppConfig != nil {
		cfg = *deps.AppConfig
	}
	if cfg.ActiveCheck == nil {
		cfg.ActiveCheck = deps.ActiveCheck
	}
	return apps.Scan(ctx, cfg)
}

func newAppsCmd(deps AppDeps) *cobra.Command {
	var leftovers bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "apps",
		Short: "Inspect installed macOS apps and orphaned Library leftovers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := scanApps(cmd.Context(), deps)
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
				if res.PermissionErrors > 0 {
					fmt.Fprintf(deps.Stdout, "\nSkipped %d restricted locations. Grant Full Disk Access to your terminal if needed.\n", res.PermissionErrors)
				}
				return nil
			}
			fmt.Fprintf(deps.Stdout, "%-24s %-30s %-8s %10s %10s\n", "NAME", "BUNDLE ID", "STATUS", "BUNDLE", "TOTAL")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 86))
			for _, ap := range res.Apps {
				status := "-"
				if ap.Active {
					status = "active"
				}
				fmt.Fprintf(deps.Stdout, "%-24s %-30s %-8s %10s %10s\n",
					format.TruncateEnd(ap.Name, 24),
					format.TruncateEnd(ap.BundleID, 30),
					status,
					format.FormatBytes(ap.BundleSize),
					format.FormatBytes(ap.TotalSize),
				)
			}
			if res.PermissionErrors > 0 {
				fmt.Fprintf(deps.Stdout, "\nSkipped %d restricted locations. Grant Full Disk Access to your terminal if needed.\n", res.PermissionErrors)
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
		Use:   "inspect <name-or-bundle-id-or-path>",
		Short: "Show bundle and Library artifacts for one application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := scanApps(cmd.Context(), deps)
			if err != nil {
				return err
			}

			appMatch, orphanMatch, found := findAppOrOrphan(res, deps.HomeDir, args[0])
			if !found {
				return fmt.Errorf("no installed app or orphan matched %q", args[0])
			}

			if appMatch != nil {
				if asJSON {
					return writeJSON(deps.Stdout, appMatch)
				}
				fmt.Fprintf(deps.Stdout, "Name: %s\nBundle ID: %s\nVersion: %s\n",
					appMatch.Name,
					appMatch.BundleID,
					appMatch.Version,
				)
				if appMatch.Active {
					fmt.Fprintf(deps.Stdout, "Status: ACTIVE (%s)\n", appMatch.ActiveReason)
				}
				fmt.Fprintf(deps.Stdout, "Bundle: %s (%s)\nTotal Size: %s\n",
					appMatch.BundlePath,
					format.FormatBytes(appMatch.BundleSize),
					format.FormatBytes(appMatch.TotalSize),
				)
				printArtifacts(deps.Stdout, appMatch.Artifacts)
				printSharedArtifacts(deps.Stdout, appMatch.SharedArtifacts)
				printSystemArtifacts(deps.Stdout, appMatch.SystemArtifacts)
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
	var allowActive bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "remove <name-or-bundle-id-or-path>...",
		Short: "Remove one or more applications and their exclusive ~/Library artifacts",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := scanApps(cmd.Context(), deps)
			if err != nil {
				return err
			}

			seenApps := make(map[string]bool)
			seenOrphans := make(map[string]bool)
			seenPaths := make(map[string]bool)
			seenShared := make(map[string]bool)
			seenSystem := make(map[string]bool)

			var paths []string
			var totalBytes int64
			var skippedActive []string
			var keptShared []apps.Artifact
			var systemNotes []apps.Artifact

			addPath := func(p string, sz int64) {
				if seenPaths[p] {
					return
				}
				seenPaths[p] = true
				paths = append(paths, p)
				totalBytes += sz
			}

			for _, arg := range args {
				appMatch, orphanMatch, found := findAppOrOrphan(res, deps.HomeDir, arg)
				if !found {
					return fmt.Errorf("no installed app or orphan matched %q", arg)
				}
				if appMatch != nil {
					if seenApps[appMatch.BundlePath] {
						continue
					}
					seenApps[appMatch.BundlePath] = true

					if !allowActive {
						var active bool
						var reason string
						if deps.ActiveCheck != nil {
							reason, active = apps.ActiveAppReason(*appMatch, deps.ActiveCheck)
						} else if appMatch.Active {
							active = true
							reason = appMatch.ActiveReason
						}
						if active {
							label := appMatch.Name
							if reason != "" {
								label = fmt.Sprintf("%s (%s)", appMatch.Name, reason)
							}
							skippedActive = append(skippedActive, label)
							continue
						}
					}

					if !dataOnly {
						addPath(appMatch.BundlePath, appMatch.BundleSize)
					}
					for _, art := range appMatch.Artifacts {
						addPath(art.Path, art.SizeBytes)
					}
					for _, sh := range appMatch.SharedArtifacts {
						if !seenShared[sh.Path] {
							seenShared[sh.Path] = true
							keptShared = append(keptShared, sh)
						}
					}
					for _, sys := range appMatch.SystemArtifacts {
						if !seenSystem[sys.Path] {
							seenSystem[sys.Path] = true
							systemNotes = append(systemNotes, sys)
						}
					}
				} else if orphanMatch != nil {
					key := strings.ToLower(orphanMatch.Identifier)
					if seenOrphans[key] {
						continue
					}
					seenOrphans[key] = true
					for _, art := range orphanMatch.Artifacts {
						addPath(art.Path, art.SizeBytes)
					}
				}
			}

			if len(paths) == 0 {
				if len(skippedActive) > 0 {
					if !dryRun {
						return fmt.Errorf("cannot remove running app(s): %s. Quit the app or pass --allow-active", strings.Join(skippedActive, ", "))
					}
					if asJSON {
						fmt.Fprintf(deps.Stderr, "Skipped active app(s): %s\n", strings.Join(skippedActive, ", "))
						return writeJSON(deps.Stdout, []fsutil.DeleteRecord{})
					}
					fmt.Fprintf(deps.Stdout, "Skipped active app(s): %s\n", strings.Join(skippedActive, ", "))
					fmt.Fprintln(deps.Stdout, "No removable paths matched.")
					return nil
				}
				if asJSON {
					return writeJSON(deps.Stdout, []fsutil.DeleteRecord{})
				}
				printSharedArtifacts(deps.Stdout, keptShared)
				printSystemArtifacts(deps.Stdout, systemNotes)
				fmt.Fprintln(deps.Stdout, "No removable paths matched.")
				return nil
			}

			mode := fsutil.ModeTrash
			if permanent {
				mode = fsutil.ModePermanent
			}

			if len(skippedActive) > 0 {
				if asJSON {
					fmt.Fprintf(deps.Stderr, "Skipped active app(s): %s\n", strings.Join(skippedActive, ", "))
				} else {
					fmt.Fprintf(deps.Stdout, "Skipped active app(s): %s\n", strings.Join(skippedActive, ", "))
				}
			}

			if !asJSON {
				fmt.Fprintf(deps.Stdout, "Removal plan (mode: %s, dry-run: %t, total: %s):\n", mode, dryRun, format.FormatBytes(totalBytes))
				for _, p := range paths {
					fmt.Fprintf(deps.Stdout, "  - %s\n", p)
				}
				printSharedArtifacts(deps.Stdout, keptShared)
				printSystemArtifacts(deps.Stdout, systemNotes)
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
			if len(skippedActive) > 0 {
				fmt.Fprintf(deps.Stdout, "Processed %d items (%s), failed: %d, skipped active: %d\n", len(records), format.FormatBytes(freed), failed, len(skippedActive))
			} else {
				fmt.Fprintf(deps.Stdout, "Processed %d items (%s), failed: %d\n", len(records), format.FormatBytes(freed), failed)
			}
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
	cmd.Flags().BoolVar(&allowActive, "allow-active", false, "Remove apps even when app processes are running")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}

func findAppOrOrphan(res *apps.ScanResult, homeDir, query string) (*apps.AppInfo, *apps.OrphanGroup, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	qStem := strings.TrimSuffix(q, ".app")

	for i := range res.Apps {
		ap := &res.Apps[i]
		stem := strings.ToLower(strings.TrimSuffix(filepath.Base(ap.BundlePath), ".app"))
		if strings.ToLower(ap.BundleID) == q || strings.ToLower(ap.Name) == q || stem == qStem {
			return ap, nil, true
		}
	}

	qCandidates := normalizePathCandidates(query, homeDir)
	if len(qCandidates) > 0 {
		for i := range res.Apps {
			ap := &res.Apps[i]
			bCandidates := normalizePathCandidates(ap.BundlePath, homeDir)
			if pathCandidatesOverlap(qCandidates, bCandidates) {
				return ap, nil, true
			}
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

func normalizePathCandidates(raw, homeDir string) []string {
	q := strings.TrimSpace(raw)
	if q == "" {
		return nil
	}
	if homeDir != "" {
		if q == "~" {
			q = homeDir
		} else if strings.HasPrefix(q, "~/") {
			q = filepath.Join(homeDir, strings.TrimPrefix(q, "~/"))
		}
	}
	clean := filepath.Clean(q)
	candidates := []string{clean}
	if abs, err := filepath.Abs(clean); err == nil && abs != clean {
		candidates = append(candidates, abs)
		clean = abs
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != clean {
		candidates = append(candidates, resolved)
	}
	return candidates
}

func pathCandidatesOverlap(a, b []string) bool {
	for _, ca := range a {
		for _, cb := range b {
			if ca == cb {
				return true
			}
		}
	}
	return false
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

func printSharedArtifacts(w interface{ Write([]byte) (int, error) }, arts []apps.Artifact) {
	if len(arts) == 0 {
		return
	}
	fmt.Fprintln(w, "Shared Artifacts (kept - shared with other installed apps):")
	for _, a := range arts {
		note := ""
		if len(a.SharedWith) > 0 {
			note = " (shared with: " + strings.Join(a.SharedWith, ", ") + ")"
		}
		fmt.Fprintf(w, "  - [%-22s] %10s  %s%s\n", a.Kind, format.FormatBytes(a.SizeBytes), a.Path, note)
	}
}

func printSystemArtifacts(w interface{ Write([]byte) (int, error) }, arts []apps.Artifact) {
	if len(arts) == 0 {
		return
	}
	fmt.Fprintln(w, "System Artifacts (read-only - admin cleanup required):")
	for _, a := range arts {
		note := ""
		if len(a.SharedWith) > 0 {
			note = " (shared with: " + strings.Join(a.SharedWith, ", ") + ")"
		}
		fmt.Fprintf(w, "  - [%-24s] %10s  %s%s\n", a.Kind, format.FormatBytes(a.SizeBytes), a.Path, note)
	}
}
