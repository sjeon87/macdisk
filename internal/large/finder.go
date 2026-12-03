package large

import (
	"context"
	"sort"
	"time"

	"github.com/jeon/macdisk/internal/scanner"
)

// SortBy selects how large and old files are ordered.
type SortBy string

const (
	SortSize  SortBy = "size"
	SortAge   SortBy = "age"
	SortScore SortBy = "score"
)

// FileEntry describes a file that matches size and age filters.
type FileEntry struct {
	Path           string        `json:"path"`
	Name           string        `json:"name"`
	AllocatedBytes int64         `json:"allocated_bytes"`
	ApparentBytes  int64         `json:"apparent_bytes"`
	ModTime        time.Time     `json:"mod_time"`
	Age            time.Duration `json:"age"`
}

// Size returns allocated bytes or apparent bytes when useApparent is true.
func (f FileEntry) Size(useApparent bool) int64 {
	if useApparent {
		return f.ApparentBytes
	}
	return f.AllocatedBytes
}

// StaleScore returns size multiplied by age in days with a minimum of one day.
func (f FileEntry) StaleScore(useApparent bool) int64 {
	days := int64(f.Age / (24 * time.Hour))
	if days < 1 {
		days = 1
	}
	sz := f.Size(useApparent)
	if sz <= 0 {
		return 0
	}
	return sz * days
}

// Options configures large and old file search behavior.
type Options struct {
	MinSize         int64
	MinAge          time.Duration
	UseApparent     bool
	IncludeDataless bool
	SortBy          SortBy
	Limit           int
	Now             time.Time
}

// FindFromTree filters and sorts files from an existing scanned tree.
func FindFromTree(root *scanner.Node, opts Options) []FileEntry {
	if root == nil {
		return nil
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	var entries []FileEntry
	var walk func(n *scanner.Node)
	walk = func(n *scanner.Node) {
		if n == nil {
			return
		}
		if !n.IsDir {
			if n.IsDataless && !opts.IncludeDataless {
				return
			}
			size := n.Size(opts.UseApparent)
			if size < opts.MinSize {
				return
			}
			age := now.Sub(n.ModTime)
			if age < 0 {
				age = 0
			}
			if opts.MinAge > 0 && age < opts.MinAge {
				return
			}
			entries = append(entries, FileEntry{
				Path:           n.Path,
				Name:           n.Name,
				AllocatedBytes: n.AllocatedBytes,
				ApparentBytes:  n.ApparentBytes,
				ModTime:        n.ModTime,
				Age:            age,
			})
			return
		}
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(root)

	sortBy := opts.SortBy
	if sortBy == "" {
		sortBy = SortSize
	}

	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		switch sortBy {
		case SortAge:
			if a.Age != b.Age {
				return a.Age > b.Age
			}
		case SortScore:
			sa := a.StaleScore(opts.UseApparent)
			sb := b.StaleScore(opts.UseApparent)
			if sa != sb {
				return sa > sb
			}
		case SortSize:
			fallthrough
		default:
			sa := a.Size(opts.UseApparent)
			sb := b.Size(opts.UseApparent)
			if sa != sb {
				return sa > sb
			}
		}
		if sa, sb := a.Size(opts.UseApparent), b.Size(opts.UseApparent); sa != sb {
			return sa > sb
		}
		return a.Path < b.Path
	})

	if opts.Limit > 0 && len(entries) > opts.Limit {
		entries = entries[:opts.Limit]
	}
	return entries
}

// Find scans rootPath and returns matching large or old files.
func Find(ctx context.Context, rootPath string, opts Options) ([]FileEntry, int64, error) {
	res, err := scanner.Scan(ctx, rootPath, scanner.ScanOptions{})
	if err != nil {
		return nil, 0, err
	}
	return FindFromTree(res.Root, opts), res.PermissionErrors, nil
}
