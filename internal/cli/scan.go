package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/scanner"
)

type scanJSONNode struct {
	Name           string         `json:"name"`
	Path           string         `json:"path"`
	IsDir          bool           `json:"is_dir"`
	AllocatedBytes int64          `json:"allocated_bytes"`
	ApparentBytes  int64          `json:"apparent_bytes"`
	FileCount      int64          `json:"file_count"`
	Children       []scanJSONNode `json:"children,omitempty"`
}

type scanJSONReport struct {
	Path             string       `json:"path"`
	TotalBytes       int64        `json:"total_bytes"`
	TotalFiles       int64        `json:"total_files"`
	TotalDirs        int64        `json:"total_dirs"`
	PermissionErrors int64        `json:"permission_errors"`
	DurationMs       int64        `json:"duration_ms"`
	UseApparent      bool         `json:"use_apparent"`
	Tree             scanJSONNode `json:"tree"`
}

func newScanCmd(deps AppDeps) *cobra.Command {
	var top int
	var depth int
	var useApparent bool
	var oneFileSystem bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "scan [path]",
		Short: "Scan a directory tree and print disk usage",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := deps.HomeDir
			if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
				target = args[0]
			}
			if depth < 1 {
				depth = 1
			}
			if top < 0 {
				top = 0
			}

			res, err := scanner.Scan(cmd.Context(), target, scanner.ScanOptions{
				OneFileSystem: oneFileSystem,
			})
			if err != nil {
				return err
			}

			sortTreeSizes(res.Root, useApparent)

			if asJSON {
				rep := scanJSONReport{
					Path:             res.Root.Path,
					TotalBytes:       res.Root.Size(useApparent),
					TotalFiles:       res.TotalFiles,
					TotalDirs:        res.TotalDirs,
					PermissionErrors: res.PermissionErrors,
					DurationMs:       res.Duration.Milliseconds(),
					UseApparent:      useApparent,
					Tree:             buildJSONNode(res.Root, depth, top, useApparent),
				}
				return writeJSON(deps.Stdout, rep)
			}

			fmt.Fprintf(deps.Stdout, "Path: %s\n", res.Root.Path)
			fmt.Fprintf(deps.Stdout, "Total: %s | Files: %d | Dirs: %d | Permission errors: %d\n\n",
				format.FormatBytes(res.Root.Size(useApparent)),
				res.TotalFiles,
				res.TotalDirs,
				res.PermissionErrors,
			)

			printScanTree(deps.Stdout, res.Root, res.Root.Size(useApparent), 1, depth, top, useApparent)
			return nil
		},
	}

	cmd.Flags().IntVar(&top, "top", 20, "Maximum entries to display at each level")
	cmd.Flags().IntVar(&depth, "depth", 2, "Maximum directory depth to display")
	cmd.Flags().BoolVar(&useApparent, "apparent", false, "Show apparent file sizes instead of allocated disk blocks")
	cmd.Flags().BoolVar(&oneFileSystem, "one-file-system", false, "Stay on the root filesystem when scanning")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Write output as JSON")

	return cmd
}

func sortTreeSizes(n *scanner.Node, useApparent bool) {
	if n == nil || !n.IsDir {
		return
	}
	n.SortChildren(scanner.SortSize, useApparent)
	for _, c := range n.Children {
		if c.IsDir {
			sortTreeSizes(c, useApparent)
		}
	}
}

func buildJSONNode(n *scanner.Node, depth, top int, useApparent bool) scanJSONNode {
	out := scanJSONNode{
		Name:           n.Name,
		Path:           n.Path,
		IsDir:          n.IsDir,
		AllocatedBytes: n.AllocatedBytes,
		ApparentBytes:  n.ApparentBytes,
		FileCount:      n.FileCount,
	}
	if depth > 0 && len(n.Children) > 0 {
		limit := len(n.Children)
		if top > 0 && top < limit {
			limit = top
		}
		out.Children = make([]scanJSONNode, 0, limit)
		for i := 0; i < limit; i++ {
			out.Children = append(out.Children, buildJSONNode(n.Children[i], depth-1, top, useApparent))
		}
	}
	return out
}

func printScanTree(w interface{ Write([]byte) (int, error) }, parent *scanner.Node, rootTotal int64, curDepth, maxDepth, top int, useApparent bool) {
	if parent == nil || curDepth > maxDepth {
		return
	}
	if rootTotal <= 0 {
		rootTotal = 1
	}

	limit := len(parent.Children)
	if top > 0 && top < limit {
		limit = top
	}
	indent := strings.Repeat("  ", curDepth-1)
	for i := 0; i < limit; i++ {
		child := parent.Children[i]
		sz := child.Size(useApparent)
		pct := float64(sz) * 100.0 / float64(rootTotal)
		bar := asciiBar(float64(sz)/float64(rootTotal), 16)
		kind := "F"
		if child.IsDir {
			kind = "D"
		}
		fmt.Fprintf(w, "%s%s [%s] %10s %5.1f%%  %s\n",
			indent,
			kind,
			bar,
			format.FormatBytes(sz),
			pct,
			child.Name,
		)
		if child.IsDir && curDepth < maxDepth {
			printScanTree(w, child, rootTotal, curDepth+1, maxDepth, top, useApparent)
		}
	}
}

func asciiBar(ratio float64, width int) string {
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio * float64(width))
	if ratio > 0 && filled == 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat("#", filled) + strings.Repeat(".", width-filled)
}
