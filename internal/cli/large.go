package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/large"
)

type largeJSONReport struct {
	Path             string            `json:"path"`
	MinSize          int64             `json:"min_size"`
	MinAgeDays       int               `json:"min_age_days"`
	PermissionErrors int64             `json:"permission_errors"`
	Entries          []large.FileEntry `json:"entries"`
}

func newLargeCmd(deps AppDeps) *cobra.Command {
	var minSizeStr string
	var olderThanStr string
	var top int
	var sortStr string
	var useApparent bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "large [path]",
		Short: "Find large and old files in a directory tree",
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
			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}

			var sortBy large.SortBy
			switch strings.ToLower(strings.TrimSpace(sortStr)) {
			case "size":
				sortBy = large.SortSize
			case "age":
				sortBy = large.SortAge
			case "score":
				sortBy = large.SortScore
			default:
				return fmt.Errorf("unknown sort mode %q: use size, age, or score", sortStr)
			}

			now := time.Now()
			entries, permErrs, err := large.Find(cmd.Context(), target, large.Options{
				MinSize:     minSize,
				MinAge:      minAge,
				UseApparent: useApparent,
				SortBy:      sortBy,
				Limit:       top,
				Now:         now,
			})
			if err != nil {
				return err
			}

			if asJSON {
				return writeJSON(deps.Stdout, largeJSONReport{
					Path:             target,
					MinSize:          minSize,
					MinAgeDays:       int(minAge / (24 * time.Hour)),
					PermissionErrors: permErrs,
					Entries:          entries,
				})
			}

			if len(entries) == 0 {
				fmt.Fprintln(deps.Stdout, "No files matched the size and age filters.")
				return nil
			}

			fmt.Fprintf(deps.Stdout, "%10s  %6s  %s\n", "SIZE", "AGE", "PATH")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 72))
			for _, e := range entries {
				fmt.Fprintf(deps.Stdout, "%10s  %6s  %s\n",
					format.FormatBytes(e.Size(useApparent)),
					format.FormatAge(e.ModTime, now),
					e.Path,
				)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&minSizeStr, "min-size", "50MiB", "Minimum file size")
	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Minimum file age such as 30d, 6mo, or 1y")
	cmd.Flags().IntVar(&top, "top", 50, "Maximum number of files to display")
	cmd.Flags().StringVar(&sortStr, "sort", "size", "Sort order: size, age, or score")
	cmd.Flags().BoolVar(&useApparent, "apparent", false, "Filter and sort by apparent size")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	return cmd
}
