package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/agents"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

func newAgentsCmd(deps AppDeps) *cobra.Command {
	var agentID string
	var kindStr string
	var olderThanStr string
	var top int
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "agents",
		Short: "Analyze and clean AI agent sessions, caches, logs, and snapshots",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			kindFilter, err := parseAgentKindFlag(kindStr)
			if err != nil {
				return err
			}
			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}

			now := time.Now()
			res, err := agents.Scan(cmd.Context(), agents.ScanOptions{
				HomeDir: deps.HomeDir,
				Now:     now,
			})
			if err != nil {
				return err
			}

			if strings.TrimSpace(agentID) != "" {
				found, ok := findAgentSummary(res, agentID)
				if !ok {
					return fmt.Errorf("AI agent %q was not detected", agentID)
				}
				found.Items = filterAgentItems(found.Items, kindFilter, minAge, false)
				if top > 0 && len(found.Items) > top {
					found.Items = found.Items[:top]
				}
				if asJSON {
					return writeJSON(deps.Stdout, found)
				}

				fmt.Fprintf(deps.Stdout, "Agent: %s (%s)\nRoot: %s\n", found.Name, found.ID, found.RootPath)
				fmt.Fprintf(deps.Stdout, "Sessions: %s | Caches & Logs: %s | Snapshots: %s | Protected: %s\n\n",
					format.FormatBytes(found.SessionBytes),
					format.FormatBytes(found.CacheLogBytes),
					format.FormatBytes(found.SnapshotBytes),
					format.FormatBytes(found.ProtectedBytes),
				)
				if len(found.Items) == 0 {
					fmt.Fprintln(deps.Stdout, "No items matched the active filters.")
					return nil
				}
				fmt.Fprintf(deps.Stdout, "%-8s %-9s %6s %10s  %-28s  %s\n", "SAFETY", "KIND", "AGE", "SIZE", "TITLE", "PATH")
				fmt.Fprintln(deps.Stdout, strings.Repeat("-", 96))
				for _, it := range found.Items {
					fmt.Fprintf(deps.Stdout, "%-8s %-9s %6s %10s  %-28s  %s\n",
						strings.ToUpper(string(it.Safety)),
						string(it.Kind),
						format.FormatAge(it.ModTime, now),
						format.FormatBytes(it.SizeBytes),
						format.TruncateEnd(it.Title, 28),
						it.PrimaryPath,
					)
				}
				return nil
			}

			if asJSON {
				return writeJSON(deps.Stdout, res)
			}

			if len(res.Agents) == 0 {
				fmt.Fprintln(deps.Stdout, "No AI agent directories found.")
				return nil
			}

			fmt.Fprintf(deps.Stdout, "%-16s %-20s %8s %11s %11s\n", "ID", "NAME", "SESSIONS", "CLEANABLE", "PROTECTED")
			fmt.Fprintln(deps.Stdout, strings.Repeat("-", 72))
			for _, ag := range res.Agents {
				fmt.Fprintf(deps.Stdout, "%-16s %-20s %8d %11s %11s\n",
					ag.ID,
					format.TruncateEnd(ag.Name, 20),
					ag.SessionCount,
					format.FormatBytes(ag.TotalBytes),
					format.FormatBytes(ag.ProtectedBytes),
				)
			}
			fmt.Fprintf(deps.Stdout, "\nTotal cleanable: %s (%d sessions) | Protected: %s\n",
				format.FormatBytes(res.TotalCleanable),
				res.TotalSessions,
				format.FormatBytes(res.TotalProtected),
			)
			return nil
		},
	}

	cmd.Flags().StringVar(&agentID, "agent", "", "Inspect items for one AI agent ID")
	cmd.Flags().StringVar(&kindStr, "kind", "all", "Filter item kind: all, session, archive, cache, log, or snapshot")
	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Minimum item age such as 7d, 30d, or 3mo")
	cmd.Flags().IntVar(&top, "top", 50, "Maximum items to display when --agent is set")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	cmd.AddCommand(newAgentsCleanCmd(deps))
	return cmd
}

func newAgentsCleanCmd(deps AppDeps) *cobra.Command {
	var agentIDs []string
	var safeOnly bool
	var olderThanStr string
	var kindStr string
	var dryRun bool
	var permanent bool
	var yes bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Clean selected AI agent sessions, caches, logs, or snapshots",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			kindFilter, err := parseAgentKindFlag(kindStr)
			if err != nil {
				return err
			}
			minAge, err := format.ParseAge(olderThanStr)
			if err != nil {
				return err
			}

			if !safeOnly && minAge == 0 && !(kindFilter != "" && len(agentIDs) > 0) {
				return errors.New("select items with --safe, --older-than <dur>, or --agent <id> with --kind <kind>")
			}

			res, err := agents.Scan(cmd.Context(), agents.ScanOptions{
				HomeDir: deps.HomeDir,
			})
			if err != nil {
				return err
			}

			agentWant := make(map[string]bool)
			for _, id := range agentIDs {
				trimmed := strings.ToLower(strings.TrimSpace(id))
				if trimmed == "" {
					continue
				}
				ag, ok := findAgentSummary(res, trimmed)
				if !ok {
					return fmt.Errorf("AI agent %q was not detected", id)
				}
				agentWant[ag.ID] = true
			}

			var chosen []agents.SessionItem
			for _, ag := range res.Agents {
				if len(agentWant) > 0 && !agentWant[ag.ID] {
					continue
				}
				items := filterAgentItems(ag.Items, kindFilter, minAge, safeOnly)
				for _, it := range items {
					if it.Active {
						continue
					}
					chosen = append(chosen, it)
				}
			}

			if len(chosen) == 0 {
				if asJSON {
					return writeJSON(deps.Stdout, agents.CleanReport{})
				}
				fmt.Fprintln(deps.Stdout, "No non-active AI agent items matched the cleanup filters.")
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
					fmt.Fprintf(deps.Stdout, "  - %-15s %-8s %10s  %s\n", it.AgentID, string(it.Kind), format.FormatBytes(it.SizeBytes), it.PrimaryPath)
				}
				fmt.Fprintf(deps.Stdout, "Total size: %s (%d items)\n", format.FormatBytes(plannedBytes), len(chosen))
			}

			if !dryRun && !yes {
				if asJSON {
					return errors.New("pass --yes or --dry-run when using --json")
				}
				ok, err := confirmPrompt(deps.Stdin, deps.Stdout, "Proceed with AI agent cleanup?")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(deps.Stdout, "Canceled.")
					return nil
				}
			}

			report, err := agents.Clean(cmd.Context(), deps.Deleter, chosen, agents.CleanOptions{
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
				return fmt.Errorf("%d AI agent paths failed to clean", report.Failed)
			}
			maybePrintCLISupport(deps, report.FreedBytes, dryRun, asJSON)
			return nil
		},
	}

	cmd.Flags().StringSliceVar(&agentIDs, "agent", nil, "Limit cleanup to specific AI agent IDs")
	cmd.Flags().BoolVar(&safeOnly, "safe", false, "Select all safe AI agent items")
	cmd.Flags().StringVar(&olderThanStr, "older-than", "0d", "Select items older than duration such as 7d or 30d")
	cmd.Flags().StringVar(&kindStr, "kind", "all", "Filter item kind: all, session, archive, cache, log, or snapshot")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned changes without deleting files")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Delete items permanently instead of moving to Trash")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")
	return cmd
}

func parseAgentKindFlag(s string) (agents.ItemKind, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "all":
		return "", nil
	case "session", "sessions":
		return agents.KindSession, nil
	case "archive", "archives":
		return agents.KindArchive, nil
	case "cache", "caches":
		return agents.KindCache, nil
	case "log", "logs":
		return agents.KindLog, nil
	case "snapshot", "snapshots":
		return agents.KindSnapshot, nil
	default:
		return "", fmt.Errorf("unknown kind %q: use all, session, archive, cache, log, or snapshot", s)
	}
}

func findAgentSummary(res *agents.ScanResult, query string) (agents.AgentSummary, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	for _, ag := range res.Agents {
		if strings.ToLower(ag.ID) == q || strings.ToLower(ag.Name) == q {
			return ag, true
		}
	}
	return agents.AgentSummary{}, false
}

func filterAgentItems(items []agents.SessionItem, kind agents.ItemKind, minAge time.Duration, safeOnly bool) []agents.SessionItem {
	out := make([]agents.SessionItem, 0, len(items))
	for _, it := range items {
		if kind != "" && it.Kind != kind {
			continue
		}
		if minAge > 0 && it.Age < minAge {
			continue
		}
		if safeOnly && it.Safety != agents.SafetySafe {
			continue
		}
		out = append(out, it)
	}
	return out
}
