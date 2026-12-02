package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/dupes"
	"github.com/jeon/macdisk/internal/format"
)

func newDupesCmd(deps AppDeps) *cobra.Command {
	var minSizeStr string
	var top int
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "dupes [path]",
		Short: "Find duplicate files using size and SHA-256 hashing",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := deps.HomeDir
			if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
				target = args[0]
			}

			minSize, err := format.ParseSize(minSizeStr)
			if err != nil {
				return err
			}

			res, err := dupes.Find(cmd.Context(), target, dupes.Options{
				MinSize: minSize,
			})
			if err != nil {
				return err
			}

			if top > 0 && len(res.Groups) > top {
				res.Groups = res.Groups[:top]
				var reclaim int64
				for _, g := range res.Groups {
					reclaim += g.ReclaimableBytes
				}
				res.TotalReclaimable = reclaim
			}

			if asJSON {
				return writeJSON(deps.Stdout, res)
			}

			if len(res.Groups) == 0 {
				fmt.Fprintln(deps.Stdout, "No duplicate files found.")
				return nil
			}

			now := time.Now()
			for i, g := range res.Groups {
				fmt.Fprintf(deps.Stdout, "Group %d: %d copies x %s (reclaim %s) [%s]\n",
					i+1,
					len(g.Files),
					format.FormatBytes(g.FileSize),
					format.FormatBytes(g.ReclaimableBytes),
					g.Hash[:12],
				)
				for _, f := range g.Files {
					fmt.Fprintf(deps.Stdout, "  - %-6s %s\n", format.FormatAge(f.ModTime, now), f.Path)
				}
			}
			fmt.Fprintf(deps.Stdout, "\nTotal reclaimable: %s across %d groups\n",
				format.FormatBytes(res.TotalReclaimable),
				len(res.Groups),
			)
			return nil
		},
	}

	cmd.Flags().StringVar(&minSizeStr, "min-size", "1MiB", "Minimum file size to compare")
	cmd.Flags().IntVar(&top, "top", 50, "Maximum number of duplicate groups to display")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	return cmd
}
