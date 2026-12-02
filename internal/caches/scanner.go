package caches

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
)

// CleanOptions configures cache removal behavior.
type CleanOptions struct {
	Mode   fsutil.DeleteMode
	DryRun bool
}

// CleanResult stores the outcome for one removed cache target or child path.
type CleanResult struct {
	TargetID string `json:"target_id"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
	DryRun   bool   `json:"dry_run"`
	Error    string `json:"error,omitempty"`
}

// CleanReport summarizes a cache cleanup run.
type CleanReport struct {
	Results    []CleanResult `json:"results"`
	FreedBytes int64         `json:"freed_bytes"`
	Failed     int           `json:"failed"`
}

func infoExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Scan inspects all default cache targets under homeDir in parallel.
func Scan(ctx context.Context, homeDir string) ([]CacheTarget, error) {
	catalog := DefaultCatalog(homeDir)
	results := make([]CacheTarget, len(catalog))

	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)

	for i, target := range catalog {
		wg.Add(1)
		go func(idx int, t CacheTarget) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = t
				return
			}
			results[idx] = scanTarget(ctx, t)
		}(i, target)
	}

	wg.Wait()
	if err := ctx.Err(); err != nil {
		return results, err
	}
	return results, nil
}

// MeasureTargets returns the total allocated size of the catalog targets with the given IDs.
// The second result is false when no given ID matches an existing target.
func MeasureTargets(ctx context.Context, homeDir string, ids []string) (int64, bool) {
	if len(ids) == 0 {
		return 0, false
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var total int64
	found := false
	seen := make(map[string]bool)
	for _, t := range DefaultCatalog(homeDir) {
		if !want[t.ID] || seen[t.Path] {
			continue
		}
		seen[t.Path] = true
		scanned := scanTarget(ctx, t)
		if !scanned.Exists {
			continue
		}
		found = true
		total += scanned.SizeBytes
	}
	return total, found
}

func scanTarget(ctx context.Context, target CacheTarget) CacheTarget {
	meta, err := fsutil.Lstat(target.Path)
	if err != nil {
		target.Exists = false
		return target
	}
	target.Exists = true

	if !meta.IsDir {
		target.SizeBytes = meta.AllocatedBytes
		target.ItemCount = 1
		return target
	}

	entries, readErr := os.ReadDir(target.Path)
	if readErr != nil {
		return target
	}

	var totalSize int64
	var totalItems int64
	children := make([]CacheChild, 0, len(entries))

	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		name := entry.Name()
		if target.ID == "user-caches" && IsExcludedUserCacheEntry(name) {
			continue
		}
		childPath := filepath.Join(target.Path, name)
		cmeta, lerr := fsutil.Lstat(childPath)
		if lerr != nil {
			continue
		}

		var size int64
		var count int64
		if cmeta.IsDir {
			res, serr := scanner.Scan(ctx, childPath, scanner.ScanOptions{Workers: 2})
			if serr == nil && res.Root != nil {
				size = res.Root.AllocatedBytes
				count = res.Root.FileCount
				if count == 0 {
					count = 1
				}
			}
		} else {
			size = cmeta.AllocatedBytes
			count = 1
		}

		totalSize += size
		totalItems += count
		children = append(children, CacheChild{
			Name:      name,
			Path:      childPath,
			SizeBytes: size,
			IsDir:     cmeta.IsDir,
		})
	}

	sort.Slice(children, func(i, j int) bool {
		if children[i].SizeBytes != children[j].SizeBytes {
			return children[i].SizeBytes > children[j].SizeBytes
		}
		return children[i].Name < children[j].Name
	})

	target.SizeBytes = totalSize
	target.ItemCount = totalItems
	target.Children = children
	return target
}

// Clean removes the selected cache targets with SafeDeleter.
func Clean(ctx context.Context, deleter *fsutil.SafeDeleter, targets []CacheTarget, opts CleanOptions) (CleanReport, error) {
	var report CleanReport
	if deleter == nil {
		return report, fmt.Errorf("deleter is nil")
	}

	mode := opts.Mode
	if mode == "" {
		mode = fsutil.ModeTrash
	}

	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if !target.Exists {
			continue
		}
		if target.Strategy == StrategyEmptyTrash && mode != fsutil.ModePermanent {
			errMsg := "Trash requires permanent delete"
			report.Results = append(report.Results, CleanResult{
				TargetID: target.ID,
				Path:     target.Path,
				DryRun:   opts.DryRun,
				Error:    errMsg,
			})
			report.Failed++
			continue
		}

		switch target.Strategy {
		case StrategyDeletePath:
			rec, err := deleter.Delete(ctx, target.Path, mode, opts.DryRun)
			appendCleanRecord(&report, target.ID, target.Path, rec.Bytes, opts.DryRun, err)
		case StrategyDeleteChildren, StrategyEmptyTrash:
			paths := childPathsForClean(target)
			for _, p := range paths {
				if err := ctx.Err(); err != nil {
					return report, err
				}
				rec, err := deleter.Delete(ctx, p, mode, opts.DryRun)
				appendCleanRecord(&report, target.ID, p, rec.Bytes, opts.DryRun, err)
			}
		}
	}

	return report, nil
}

func childPathsForClean(target CacheTarget) []string {
	if len(target.Children) > 0 {
		paths := make([]string, 0, len(target.Children))
		for _, c := range target.Children {
			if target.ID == "user-caches" && IsExcludedUserCacheEntry(c.Name) {
				continue
			}
			paths = append(paths, c.Path)
		}
		return paths
	}

	entries, err := os.ReadDir(target.Path)
	if err != nil {
		return nil
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if target.ID == "user-caches" && IsExcludedUserCacheEntry(name) {
			continue
		}
		paths = append(paths, filepath.Join(target.Path, name))
	}
	return paths
}

func appendCleanRecord(report *CleanReport, targetID, path string, bytes int64, dryRun bool, err error) {
	res := CleanResult{
		TargetID: targetID,
		Path:     path,
		Bytes:    bytes,
		DryRun:   dryRun,
	}
	if err != nil {
		res.Error = err.Error()
		report.Failed++
	} else {
		report.FreedBytes += bytes
	}
	report.Results = append(report.Results, res)
}
