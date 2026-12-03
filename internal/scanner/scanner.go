package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/jeon/macdisk/internal/fsutil"
)

// Progress reports live scan counts during directory traversal.
type Progress struct {
	Files       int64
	Dirs        int64
	Bytes       int64
	CurrentPath string
}

// ScanOptions configures directory traversal.
type ScanOptions struct {
	OneFileSystem    bool
	Workers          int
	ProgressFn       func(Progress)
	ProgressInterval time.Duration
}

// ScanResult holds the completed tree and scan statistics.
type ScanResult struct {
	Root             *Node
	TotalFiles       int64
	TotalDirs        int64
	PermissionErrors int64
	DatalessFiles    int64
	Duration         time.Duration
	Canceled         bool
}

type inodeKey struct {
	Dev uint64
	Ino uint64
}

type cloneKey struct {
	Dev     uint64
	CloneID uint64
}

var apfsSkipPaths = map[string]struct{}{
	"/dev":                       {},
	"/Volumes":                   {},
	"/System/Volumes/Data":       {},
	"/System/Volumes/Preboot":    {},
	"/System/Volumes/VM":         {},
	"/System/Volumes/Update":     {},
	"/System/Volumes/Hardware":   {},
	"/System/Volumes/xarts":      {},
	"/System/Volumes/iSCPreboot": {},
}

type dirQueue struct {
	mu      sync.Mutex
	cond    *sync.Cond
	items   []*Node
	pending int
	closed  bool
}

func newDirQueue() *dirQueue {
	q := &dirQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *dirQueue) push(n *Node) {
	q.mu.Lock()
	if !q.closed {
		q.items = append(q.items, n)
		q.pending++
		q.cond.Signal()
	}
	q.mu.Unlock()
}

func (q *dirQueue) pop() (*Node, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 && q.pending > 0 && !q.closed {
		q.cond.Wait()
	}
	if q.closed || len(q.items) == 0 {
		return nil, false
	}
	last := len(q.items) - 1
	n := q.items[last]
	q.items[last] = nil
	q.items = q.items[:last]
	return n, true
}

func (q *dirQueue) done() {
	q.mu.Lock()
	if q.pending > 0 {
		q.pending--
	}
	if q.pending == 0 {
		q.cond.Broadcast()
	}
	q.mu.Unlock()
}

func (q *dirQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	q.mu.Unlock()
}

// Scan traverses rootPath in parallel and returns an aggregated directory tree.
func Scan(ctx context.Context, rootPath string, opts ScanOptions) (*ScanResult, error) {
	start := time.Now()
	cleanRoot, err := filepath.Abs(filepath.Clean(rootPath))
	if err != nil {
		return nil, fmt.Errorf("resolve root path failed: %w", err)
	}

	rootMeta, err := fsutil.Lstat(cleanRoot)
	if err != nil {
		return nil, fmt.Errorf("inspect root path %s failed: %w", cleanRoot, err)
	}

	name := filepath.Base(cleanRoot)
	if cleanRoot == "/" {
		name = "/"
	}

	root := &Node{
		Name:    name,
		Path:    cleanRoot,
		IsDir:   rootMeta.IsDir,
		ModTime: rootMeta.ModTime,
		Dev:     rootMeta.Dev,
		Ino:     rootMeta.Ino,
	}

	if !rootMeta.IsDir {
		root.AllocatedBytes = rootMeta.AllocatedBytes
		root.ApparentBytes = rootMeta.ApparentBytes
		root.FileCount = 1
		root.IsDataless = rootMeta.IsDataless
		var dataless int64
		if rootMeta.IsDataless {
			dataless = 1
		}
		return &ScanResult{
			Root:          root,
			TotalFiles:    1,
			DatalessFiles: dataless,
			Duration:      time.Since(start),
		}, nil
	}

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
		if workers < 4 {
			workers = 4
		}
		if workers > 16 {
			workers = 16
		}
	}

	progressInterval := opts.ProgressInterval
	if progressInterval <= 0 {
		progressInterval = 100 * time.Millisecond
	}

	var totalFiles atomic.Int64
	var totalDirs atomic.Int64
	var totalBytes atomic.Int64
	var permErrors atomic.Int64
	var datalessFiles atomic.Int64
	var lastReportUnix atomic.Int64

	totalDirs.Store(1)

	var inodeMu sync.Mutex
	seenInodes := make(map[inodeKey]struct{})
	seenClones := make(map[cloneKey]struct{})

	q := newDirQueue()
	stopCancel := context.AfterFunc(ctx, q.close)
	defer stopCancel()

	q.push(root)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
				dir, ok := q.pop()
				if !ok {
					return
				}
				scanDirectory(
					ctx,
					dir,
					cleanRoot,
					rootMeta.Dev,
					opts.OneFileSystem,
					q,
					&inodeMu,
					seenInodes,
					seenClones,
					&totalFiles,
					&totalDirs,
					&totalBytes,
					&permErrors,
					&datalessFiles,
				)
				q.done()

				if opts.ProgressFn != nil {
					nowNano := time.Now().UnixNano()
					prev := lastReportUnix.Load()
					if nowNano-prev >= progressInterval.Nanoseconds() && lastReportUnix.CompareAndSwap(prev, nowNano) {
						opts.ProgressFn(Progress{
							Files:       totalFiles.Load(),
							Dirs:        totalDirs.Load(),
							Bytes:       totalBytes.Load(),
							CurrentPath: dir.Path,
						})
					}
				}
			}
		}()
	}

	wg.Wait()

	canceled := ctx.Err() != nil
	aggregateTree(root)

	if opts.ProgressFn != nil {
		opts.ProgressFn(Progress{
			Files:       totalFiles.Load(),
			Dirs:        totalDirs.Load(),
			Bytes:       totalBytes.Load(),
			CurrentPath: root.Path,
		})
	}

	return &ScanResult{
		Root:             root,
		TotalFiles:       totalFiles.Load(),
		TotalDirs:        totalDirs.Load(),
		PermissionErrors: permErrors.Load(),
		DatalessFiles:    datalessFiles.Load(),
		Duration:         time.Since(start),
		Canceled:         canceled,
	}, nil
}

func scanDirectory(
	ctx context.Context,
	dir *Node,
	cleanRoot string,
	rootDev uint64,
	oneFS bool,
	q *dirQueue,
	inodeMu *sync.Mutex,
	seenInodes map[inodeKey]struct{},
	seenClones map[cloneKey]struct{},
	totalFiles *atomic.Int64,
	totalDirs *atomic.Int64,
	totalBytes *atomic.Int64,
	permErrors *atomic.Int64,
	datalessFiles *atomic.Int64,
) {
	entries, err := os.ReadDir(dir.Path)
	if err != nil {
		if isPermissionError(err) {
			permErrors.Add(1)
		}
		return
	}

	children := make([]*Node, 0, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		childPath := filepath.Join(dir.Path, entry.Name())
		meta, lerr := fsutil.Lstat(childPath)
		if lerr != nil {
			if isPermissionError(lerr) {
				permErrors.Add(1)
			}
			continue
		}
		if meta.IsSymlink {
			continue
		}

		if meta.IsDir {
			if cleanRoot == "/" {
				if _, skip := apfsSkipPaths[childPath]; skip {
					continue
				}
			}
			if oneFS && meta.Dev != rootDev {
				continue
			}
			child := &Node{
				Name:    entry.Name(),
				Path:    childPath,
				Parent:  dir,
				IsDir:   true,
				ModTime: meta.ModTime,
				Dev:     meta.Dev,
				Ino:     meta.Ino,
			}
			children = append(children, child)
			totalDirs.Add(1)
			q.push(child)
			continue
		}

		if !meta.IsRegular {
			continue
		}

		alloc := meta.AllocatedBytes
		apparent := meta.ApparentBytes
		if meta.Nlink > 1 {
			key := inodeKey{Dev: meta.Dev, Ino: meta.Ino}
			inodeMu.Lock()
			if _, exists := seenInodes[key]; exists {
				alloc = 0
				apparent = 0
			} else {
				seenInodes[key] = struct{}{}
			}
			inodeMu.Unlock()
		}
		if alloc > 0 {
			if cloneID, sharesAll, ok := fsutil.CloneIdentity(childPath); ok && sharesAll && cloneID != 0 {
				ck := cloneKey{Dev: meta.Dev, CloneID: cloneID}
				inodeMu.Lock()
				if _, exists := seenClones[ck]; exists {
					alloc = 0
				} else {
					seenClones[ck] = struct{}{}
				}
				inodeMu.Unlock()
			}
		}

		child := &Node{
			Name:           entry.Name(),
			Path:           childPath,
			Parent:         dir,
			IsDir:          false,
			AllocatedBytes: alloc,
			ApparentBytes:  apparent,
			FileCount:      1,
			ModTime:        meta.ModTime,
			Dev:            meta.Dev,
			Ino:            meta.Ino,
			IsDataless:     meta.IsDataless,
		}
		children = append(children, child)
		totalFiles.Add(1)
		totalBytes.Add(alloc)
		if meta.IsDataless {
			datalessFiles.Add(1)
		}
	}

	dir.Children = children
}

func aggregateTree(n *Node) {
	if !n.IsDir {
		return
	}
	var alloc int64
	var apparent int64
	var files int64
	dirs := int64(1)
	maxMod := n.ModTime

	for _, c := range n.Children {
		if c.IsDir {
			aggregateTree(c)
		}
		alloc += c.AllocatedBytes
		apparent += c.ApparentBytes
		files += c.FileCount
		dirs += c.DirCount
		if c.ModTime.After(maxMod) {
			maxMod = c.ModTime
		}
	}

	n.AllocatedBytes = alloc
	n.ApparentBytes = apparent
	n.FileCount = files
	n.DirCount = dirs
	n.ModTime = maxMod
	n.SortChildren(SortSize, false)
}

func isPermissionError(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES)
}
