package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/models"
)

func newModelsCmd(deps AppDeps) *cobra.Command {
	var providerFilter string
	var olderThanStr string
	var top int
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "models",
		Short: "Analyze and clean local AI and LLM model weights",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}

			now := time.Now()
			res, err := models.Scan(cmd.Context(), models.ScanOptions{
				HomeDir: deps.HomeDir,
				Now:     now,
			})
			if err != nil {
				return err
			}

			filtered := filterModelItems(res.Items, providerFilter, "", minAge)
			if top > 0 && len(filtered) > top {
				filtered = filtered[:top]
			}

			if asJSON {
				if strings.TrimSpace(providerFilter) != "" || minAge > 0 || top > 0 {
					var total int64
					for _, it := range filtered {
						total += it.SizeBytes
					}
					return writeJSON(deps.Stdout, map[string]any{
						"providers":   res.Providers,
						"items":       filtered,
						"total_bytes": total,
						"total_count": len(filtered),
					})
				}
				return writeJSON(deps.Stdout, res)
			}

			if len(filtered) == 0 {
				fmt.Fprintln(deps.Stdout, "No local AI model stores matched.")
				return nil
			}

			fmt.Fprintf(deps.Stdout, "%-14s %-32s %6s %10s  %s\n", "PROVIDER", "MODEL", "AGE", "SIZE", "PATH")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 96))
			var total int64
			for _, it := range filtered {
				total += it.SizeBytes
				fmt.Fprintf(deps.Stdout, "%-14s %-32s %6s %10s  %s\n",
					format.TruncateEnd(it.Provider, 14),
					format.TruncateEnd(it.Name, 32),
					format.FormatAge(it.ModTime, now),
					format.FormatBytes(it.SizeBytes),
					it.PrimaryPath,
				)
			}
			fmt.Fprintf(deps.Stdout, "\nTotal: %s (%d models)\n", format.FormatBytes(total), len(filtered))
			return nil
		},
	}

	cmd.Flags().StringVar(&providerFilter, "provider", "", "Filter by provider ID (for example ollama or huggingface)")
	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Minimum model age such as 30d or 90d")
	cmd.Flags().IntVar(&top, "top", 50, "Maximum number of models to display")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	cmd.AddCommand(newModelsCleanCmd(deps))
	return cmd
}

func newModelsCleanCmd(deps AppDeps) *cobra.Command {
	var providerFilter string
	var modelFilter string
	var olderThanStr string
	var allItems bool
	var dryRun bool
	var permanent bool
	var yes bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Remove selected local AI model files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}
			if !allItems && minAge == 0 && strings.TrimSpace(providerFilter) == "" && strings.TrimSpace(modelFilter) == "" {
				return errors.New("select models with --all, --provider <id>, --model <name>, or --older-than <dur>")
			}

			res, err := models.Scan(cmd.Context(), models.ScanOptions{
				HomeDir: deps.HomeDir,
			})
			if err != nil {
				return err
			}

			chosen := filterModelItems(res.Items, providerFilter, modelFilter, minAge)
			if len(chosen) == 0 {
				if asJSON {
					return writeJSON(deps.Stdout, models.CleanReport{})
				}
				fmt.Fprintln(deps.Stdout, "No local AI models matched the cleanup filters.")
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
					fmt.Fprintf(deps.Stdout, "  - %-12s %-28s %10s  %s\n", it.ProviderID, format.TruncateEnd(it.Name, 28), format.FormatBytes(it.SizeBytes), it.PrimaryPath)
					if it.Hint != "" {
						fmt.Fprintf(deps.Stdout, "      Note: %s\n", it.Hint)
					}
				}
				fmt.Fprintf(deps.Stdout, "Total size: %s (%d models)\n", format.FormatBytes(plannedBytes), len(chosen))
			}

			if !dryRun && !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Remove these local AI models?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			report, err := models.Clean(cmd.Context(), deps.Deleter, chosen, models.CleanOptions{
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
			fmt.Fprintf(deps.Stdout, "%s: %s (%d paths, %d failed)\n",
				verb,
				format.FormatBytes(report.FreedBytes),
				len(report.Results),
				report.Failed,
			)
			if report.Failed > 0 {
				return fmt.Errorf("%d local model paths failed to clean", report.Failed)
			}
			maybePrintCLISupport(deps, report.FreedBytes, dryRun, asJSON)
			return nil
		},
	}

	cmd.Flags().StringVar(&providerFilter, "provider", "", "Filter by provider ID")
	cmd.Flags().StringVar(&modelFilter, "model", "", "Filter by exact or substring model name")
	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Select models older than duration such as 30d or 90d")
	cmd.Flags().BoolVar(&allItems, "all", false, "Select all discovered local models")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned changes without removing files")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Delete files permanently instead of moving to Trash")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}

func filterModelItems(items []models.ModelItem, providerQuery, modelQuery string, minAge time.Duration) []models.ModelItem {
	pq := strings.ToLower(strings.TrimSpace(providerQuery))
	mq := strings.ToLower(strings.TrimSpace(modelQuery))
	out := make([]models.ModelItem, 0, len(items))
	for _, it := range items {
		if pq != "" && strings.ToLower(it.ProviderID) != pq && strings.ToLower(it.Provider) != pq {
			continue
		}
		if mq != "" && !strings.Contains(strings.ToLower(it.Name), mq) {
			continue
		}
		if minAge > 0 && it.Age < minAge {
			continue
		}
		out = append(out, it)
	}
	return out
}
