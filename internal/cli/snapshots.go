package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/snapshots"
)

func newSnapshotsCmd(deps AppDeps) *cobra.Command {
	var mountPoint string
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "snapshots",
		Short: "Inspect APFS purgeable space and local snapshots",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := snapshots.Scan(cmd.Context(), deps.SnapshotRunner, mountPoint)
			if err != nil {
				return err
			}
			if asJSON {
				return writeJSON(deps.Stdout, res)
			}

			fmt.Fprintf(deps.Stdout, "Mount: %s\n", res.MountPoint)
			fmt.Fprintf(deps.Stdout, "Total: %s | Available: %s | Free: %s | Purgeable: %s\n\n",
				format.FormatBytes(int64(res.Volume.TotalBytes)),
				format.FormatBytes(int64(res.Volume.AvailBytes)),
				format.FormatBytes(int64(res.Volume.FreeBytes)),
				format.FormatBytes(int64(res.Volume.PurgeableBytes)),
			)

			if len(res.Snapshots) == 0 {
				fmt.Fprintln(deps.Stdout, "No local Time Machine or third-party APFS snapshots found.")
				return nil
			}

			fmt.Fprintf(deps.Stdout, "%-12s %-28s %s\n", "KIND", "OWNER", "SNAPSHOT")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 80))
			for _, s := range res.Snapshots {
				fmt.Fprintf(deps.Stdout, "%-12s %-28s %s\n",
					string(s.Kind),
					format.TruncateEnd(s.Owner, 28),
					s.Name,
				)
			}
			fmt.Fprintf(deps.Stdout, "\nTime Machine snapshots: %d | Third-party snapshots: %d\n",
				res.TimeMachineCount,
				res.ThirdPartyCount,
			)
			return nil
		},
	}

	cmd.Flags().StringVar(&mountPoint, "mount", "/", "APFS mount point to inspect")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	cmd.AddCommand(newSnapshotsThinCmd(deps))
	return cmd
}

func newSnapshotsThinCmd(deps AppDeps) *cobra.Command {
	var mountPoint string
	var bytesStr string
	var urgency int
	var dryRun bool
	var yes bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "thin",
		Short: "Thin local Time Machine APFS snapshots",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			purgeBytes, err := format.ParseSize(bytesStr)
			if err != nil {
				return err
			}
			if purgeBytes <= 0 {
				return errors.New("--bytes must be positive")
			}
			if urgency < 1 || urgency > 4 {
				return fmt.Errorf("urgency must be between 1 and 4, got %d", urgency)
			}

			if !asJSON {
				fmt.Fprintf(deps.Stdout, "Thin plan (mount: %s, target: %s, urgency: %d, dry-run: %t)\n",
					mountPoint, format.FormatBytes(purgeBytes), urgency, dryRun)
			}

			if !dryRun && !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Thin local Time Machine snapshots?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			rep, err := snapshots.Thin(cmd.Context(), deps.SnapshotRunner, snapshots.ThinOptions{
				MountPoint: mountPoint,
				Bytes:      uint64(purgeBytes),
				Urgency:    urgency,
				DryRun:     dryRun,
			})
			if err != nil {
				return err
			}

			if asJSON {
				return writeJSON(deps.Stdout, rep)
			}

			if dryRun {
				fmt.Fprintf(deps.Stdout, "Dry-run checked: would request thinning %s on %s.\n",
					format.FormatBytes(int64(rep.RequestedBytes)), rep.MountPoint)
				return nil
			}
			fmt.Fprintf(deps.Stdout, "Thinned %d snapshots. Available: %s -> %s (purgeable: %s -> %s)\n",
				len(rep.ThinnedSnapshots),
				format.FormatBytes(int64(rep.Before.AvailBytes)),
				format.FormatBytes(int64(rep.After.AvailBytes)),
				format.FormatBytes(int64(rep.Before.PurgeableBytes)),
				format.FormatBytes(int64(rep.After.PurgeableBytes)),
			)
			for _, name := range rep.ThinnedSnapshots {
				fmt.Fprintf(deps.Stdout, "  - %s\n", name)
			}
			maybePrintCLISupport(deps, int64(rep.FreedApproxBytes), dryRun, asJSON)
			return nil
		},
	}

	cmd.Flags().StringVar(&mountPoint, "mount", "/", "APFS mount point to thin")
	cmd.Flags().StringVar(&bytesStr, "bytes", "10GB", "Target bytes to reclaim from Time Machine snapshots")
	cmd.Flags().IntVar(&urgency, "urgency", 4, "Time Machine thinning urgency (1 to 4)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned thinning parameters without running tmutil")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}
