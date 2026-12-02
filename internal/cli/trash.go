package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

func newTrashCmd(deps AppDeps) *cobra.Command {
	var dryRun bool
	var permanent bool
	var yes bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "trash <path>...",
		Short: "Move target paths to Trash or delete them permanently",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := fsutil.ModeTrash
			if permanent {
				mode = fsutil.ModePermanent
			}

			validated := make([]string, 0, len(args))
			var totalBytes int64
			for _, raw := range args {
				validPath, err := deps.Deleter.ValidateTarget(raw, mode)
				if err != nil {
					return err
				}
				sz, err := fsutil.MeasurePathSize(validPath)
				if err != nil {
					return err
				}
				validated = append(validated, validPath)
				totalBytes += sz
			}

			if !asJSON {
				fmt.Fprintf(deps.Stdout, "Target plan (mode: %s, dry-run: %t, total: %s):\n", mode, dryRun, format.FormatBytes(totalBytes))
				for _, p := range validated {
					fmt.Fprintf(deps.Stdout, "  - %s\n", p)
				}
			}

			if !dryRun && !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Remove selected paths?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			records := make([]fsutil.DeleteRecord, 0, len(validated))
			failed := 0
			var freed int64
			for _, p := range validated {
				rec, err := deps.Deleter.Delete(cmd.Context(), p, mode, dryRun)
				records = append(records, rec)
				if err != nil {
					failed++
				} else {
					freed += rec.Bytes
				}
			}

			if asJSON {
				return writeJSON(deps.Stdout, records)
			}
			fmt.Fprintf(deps.Stdout, "Processed %d paths (%s), failed: %d\n", len(records), format.FormatBytes(freed), failed)
			if failed > 0 {
				return fmt.Errorf("%d paths failed to remove", failed)
			}
			maybePrintCLISupport(deps, freed, dryRun, asJSON)
			return nil
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Validate targets and show sizes without removing files")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Delete targets permanently instead of moving to Trash")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}
