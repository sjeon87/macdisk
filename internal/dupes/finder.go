package dupes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
)

const (
	partialWindowBytes = 8 * 1024
	fullHashBufferSize = 256 * 1024
)

// FileCopy describes one file instance in a duplicate group.
type FileCopy struct {
	Path    string    `json:"path"`
	ModTime time.Time `json:"mod_time"`
	Dev     uint64    `json:"dev"`
	Ino     uint64    `json:"ino"`
}

// Group describes a set of files with identical SHA-256 content.
type Group struct {
	Hash             string     `json:"hash"`
	FileSize         int64      `json:"file_size"`
	ReclaimableBytes int64      `json:"reclaimable_bytes"`
	Files            []FileCopy `json:"files"`
}

// Progress reports duplicate detection progress across stages.
type Progress struct {
	Stage     string
	Processed int
	Total     int
}

// Options configures duplicate file detection.
type Options struct {
	MinSize    int64
	Workers    int
	ProgressFn func(Progress)
}

// Result stores duplicate groups and summary counts.
type Result struct {
	Groups            []Group `json:"groups"`
	TotalReclaimable  int64   `json:"total_reclaimable"`
	TotalFilesScanned int     `json:"total_files_scanned"`
	SkippedDataless   int     `json:"skipped_dataless,omitempty"`
}

type candidateFile struct {
	path    string
	size    int64
	modTime time.Time
	dev     uint64
	ino     uint64
}

type inodeKey struct {
	dev uint64
	ino uint64
}

// Find scans rootPath and detects duplicate regular files.
func Find(ctx context.Context, rootPath string, opts Options) (*Result, error) {
	if opts.ProgressFn != nil {
		opts.ProgressFn(Progress{Stage: "collect"})
	}
	scanRes, err := scanner.Scan(ctx, rootPath, scanner.ScanOptions{Workers: opts.Workers})
	if err != nil {
		return nil, err
	}
	return FindFromTree(ctx, scanRes.Root, opts)
}

// FindFromTree detects duplicate regular files from an existing scanned tree.
func FindFromTree(ctx context.Context, root *scanner.Node, opts Options) (*Result, error) {
	if root == nil {
		return &Result{}, nil
	}

	minSize := opts.MinSize
	if minSize < 1 {
		minSize = 1
	}

	workers := opts.Workers
	if workers <= 0 || workers > 8 {
		workers = 8
	}

	candidates, skippedDataless := collectCandidates(root, minSize)
	if opts.ProgressFn != nil {
		opts.ProgressFn(Progress{Stage: "collect", Processed: len(candidates), Total: len(candidates)})
	}

	bySize := make(map[int64][]candidateFile)
	for _, c := range candidates {
		bySize[c.size] = append(bySize[c.size], c)
	}

	var sizeCandidates []candidateFile
	for _, list := range bySize {
		if len(list) >= 2 {
			sizeCandidates = append(sizeCandidates, list...)
		}
	}

	if len(sizeCandidates) < 2 {
		return &Result{TotalFilesScanned: len(candidates), SkippedDataless: skippedDataless}, nil
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	partialMap, err := hashCandidates(ctx, sizeCandidates, workers, true, opts.ProgressFn)
	if err != nil {
		return nil, err
	}

	var partialSurvivors []candidateFile
	for _, list := range partialMap {
		if len(list) >= 2 {
			partialSurvivors = append(partialSurvivors, list...)
		}
	}

	if len(partialSurvivors) < 2 {
		return &Result{TotalFilesScanned: len(candidates), SkippedDataless: skippedDataless}, nil
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	fullMap, err := hashCandidates(ctx, partialSurvivors, workers, false, opts.ProgressFn)
	if err != nil {
		return nil, err
	}

	groups := make([]Group, 0)
	var totalReclaimable int64

	for key, list := range fullMap {
		if len(list) < 2 {
			continue
		}
		sort.Slice(list, func(i, j int) bool {
			if !list[i].modTime.Equal(list[j].modTime) {
				return list[i].modTime.Before(list[j].modTime)
			}
			return list[i].path < list[j].path
		})

		copies := make([]FileCopy, len(list))
		for i, c := range list {
			copies[i] = FileCopy{
				Path:    c.path,
				ModTime: c.modTime,
				Dev:     c.dev,
				Ino:     c.ino,
			}
		}

		fileSize := list[0].size
		reclaimable := fileSize * int64(len(copies)-1)
		totalReclaimable += reclaimable

		groups = append(groups, Group{
			Hash:             key.hash,
			FileSize:         fileSize,
			ReclaimableBytes: reclaimable,
			Files:            copies,
		})
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].ReclaimableBytes != groups[j].ReclaimableBytes {
			return groups[i].ReclaimableBytes > groups[j].ReclaimableBytes
		}
		return groups[i].Hash < groups[j].Hash
	})

	return &Result{
		Groups:            groups,
		TotalReclaimable:  totalReclaimable,
		TotalFilesScanned: len(candidates),
		SkippedDataless:   skippedDataless,
	}, nil
}

func collectCandidates(root *scanner.Node, minSize int64) ([]candidateFile, int) {
	var out []candidateFile
	var skippedDataless int
	seen := make(map[inodeKey]struct{})

	var walk func(n *scanner.Node)
	walk = func(n *scanner.Node) {
		if n == nil {
			return
		}
		if !n.IsDir {
			if n.ApparentBytes < minSize || n.ApparentBytes <= 0 {
				return
			}
			// Skip offloaded iCloud placeholders so hashing does not download them.
			if n.IsDataless {
				skippedDataless++
				return
			}
			if n.Dev != 0 || n.Ino != 0 {
				key := inodeKey{dev: n.Dev, ino: n.Ino}
				if _, exists := seen[key]; exists {
					return
				}
				seen[key] = struct{}{}
			}
			out = append(out, candidateFile{
				path:    n.Path,
				size:    n.ApparentBytes,
				modTime: n.ModTime,
				dev:     n.Dev,
				ino:     n.Ino,
			})
			return
		}
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(root)
	return out, skippedDataless
}

type hashKey struct {
	size int64
	hash string
}

func hashCandidates(
	ctx context.Context,
	files []candidateFile,
	workers int,
	partial bool,
	progressFn func(Progress),
) (map[hashKey][]candidateFile, error) {
	stage := "full"
	if partial {
		stage = "partial"
	}

	total := len(files)
	var processed atomic.Int64
	var idx atomic.Int64

	var mu sync.Mutex
	grouped := make(map[hashKey][]candidateFile)

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			buf := make([]byte, fullHashBufferSize)
			for {
				if ctx.Err() != nil {
					return
				}
				i := int(idx.Add(1) - 1)
				if i >= total {
					return
				}
				cand := files[i]
				var digest string
				var err error
				if partial {
					digest, err = hashPartial(cand.path, cand.size)
				} else {
					digest, err = hashFull(cand.path, buf)
				}
				doneCount := int(processed.Add(1))
				if progressFn != nil && (doneCount%25 == 0 || doneCount == total) {
					progressFn(Progress{Stage: stage, Processed: doneCount, Total: total})
				}
				if err != nil {
					continue
				}
				key := hashKey{size: cand.size, hash: digest}
				mu.Lock()
				grouped[key] = append(grouped[key], cand)
				mu.Unlock()
			}
		}()
	}

	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return grouped, nil
}

func hashPartial(path string, size int64) (string, error) {
	cleanPath := filepath.Clean(path)
	meta, err := fsutil.Lstat(cleanPath)
	if err != nil {
		return "", err
	}
	if meta.IsDataless {
		return "", errors.New("skip offloaded dataless file")
	}

	f, err := os.Open(cleanPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if size <= 2*partialWindowBytes {
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}

	head := make([]byte, partialWindowBytes)
	if _, err := io.ReadFull(f, head); err != nil {
		return "", err
	}
	if _, err := h.Write(head); err != nil {
		return "", err
	}

	if _, err := f.Seek(-partialWindowBytes, io.SeekEnd); err != nil {
		return "", err
	}
	tail := make([]byte, partialWindowBytes)
	if _, err := io.ReadFull(f, tail); err != nil {
		return "", err
	}
	if _, err := h.Write(tail); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashFull(path string, buf []byte) (string, error) {
	cleanPath := filepath.Clean(path)
	meta, err := fsutil.Lstat(cleanPath)
	if err != nil {
		return "", err
	}
	if meta.IsDataless {
		return "", errors.New("skip offloaded dataless file")
	}

	f, err := os.Open(cleanPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SelectKeepOldest marks every duplicate copy except the oldest file in each group.
func SelectKeepOldest(groups []Group) map[string]bool {
	selected := make(map[string]bool)
	for _, g := range groups {
		if len(g.Files) < 2 {
			continue
		}
		for _, f := range g.Files[1:] {
			selected[f.Path] = true
		}
	}
	return selected
}

// SelectKeepNewest marks every duplicate copy except the newest file in each group.
func SelectKeepNewest(groups []Group) map[string]bool {
	selected := make(map[string]bool)
	for _, g := range groups {
		if len(g.Files) < 2 {
			continue
		}
		for _, f := range g.Files[:len(g.Files)-1] {
			selected[f.Path] = true
		}
	}
	return selected
}
