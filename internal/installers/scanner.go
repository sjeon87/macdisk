package installers

import (
	"archive/zip"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
)

const maxZipInspectEntries = 256

// InstallerItem describes one discovered installer package or disk image.
type InstallerItem struct {
	Name      string        `json:"name"`
	Path      string        `json:"path"`
	Kind      string        `json:"kind"`
	Source    string        `json:"source"`
	SizeBytes int64         `json:"size_bytes"`
	ModTime   time.Time     `json:"mod_time"`
	Age       time.Duration `json:"age"`
}

// ScanOptions configures installer discovery.
type ScanOptions struct {
	HomeDir string
	Roots   []string
	Kind    string
	MinSize int64
	MinAge  time.Duration
	Now     time.Time
}

// ScanResult holds discovered installer files and summary totals.
type ScanResult struct {
	Roots           []string        `json:"roots"`
	Items           []InstallerItem `json:"items"`
	TotalBytes      int64           `json:"total_bytes"`
	TotalCount      int             `json:"total_count"`
	SkippedDataless int             `json:"skipped_dataless,omitempty"`
}

// CleanOptions configures installer cleanup.
type CleanOptions struct {
	Mode   fsutil.DeleteMode
	DryRun bool
}

// CleanResult stores the removal result for one installer item.
type CleanResult struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	DryRun bool   `json:"dry_run"`
	Error  string `json:"error,omitempty"`
}

// CleanReport summarizes an installer cleanup run.
type CleanReport struct {
	Results    []CleanResult `json:"results"`
	FreedBytes int64         `json:"freed_bytes"`
	Failed     int           `json:"failed"`
}

type rootEntry struct {
	path   string
	source string
}

// DefaultRoots returns existing installer scan locations under homeDir.
func DefaultRoots(homeDir string) []string {
	entries := defaultRootEntries(homeDir)
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.path)
	}
	return out
}

func defaultRootEntries(homeDir string) []rootEntry {
	if strings.TrimSpace(homeDir) == "" {
		return nil
	}
	// Put specific subdirectories before parent directories so source labels stay accurate.
	specs := []rootEntry{
		{path: filepath.Join(homeDir, "Downloads", "Telegram Desktop"), source: "Telegram"},
		{path: filepath.Join(homeDir, "Downloads"), source: "Downloads"},
		{path: filepath.Join(homeDir, "Desktop"), source: "Desktop"},
		{path: filepath.Join(homeDir, "Documents"), source: "Documents"},
		{path: filepath.Join(homeDir, "Library", "Caches", "Homebrew", "downloads"), source: "Homebrew"},
		{path: filepath.Join(homeDir, "Library", "Caches", "Homebrew"), source: "Homebrew"},
		{path: filepath.Join(homeDir, "Library", "Mail Downloads"), source: "Mail"},
		{path: filepath.Join(homeDir, "Library", "Containers", "com.apple.mail", "Data", "Library", "Mail Downloads"), source: "Mail"},
		{path: filepath.Join(homeDir, "Library", "Mobile Documents", "com~apple~CloudDocs", "Downloads"), source: "iCloud Downloads"},
	}
	return normalizeRoots(specs)
}

func customRootEntries(paths []string) []rootEntry {
	specs := make([]rootEntry, 0, len(paths))
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		specs = append(specs, rootEntry{
			path:   trimmed,
			source: filepath.Base(filepath.Clean(trimmed)),
		})
	}
	return normalizeRoots(specs)
}

func normalizeRoots(specs []rootEntry) []rootEntry {
	var out []rootEntry
	seen := make(map[string]struct{})
	for _, spec := range specs {
		abs, err := filepath.Abs(filepath.Clean(spec.path))
		if err != nil {
			continue
		}
		info, statErr := os.Stat(abs)
		if statErr != nil || !info.IsDir() {
			continue
		}
		key := abs
		if resolved, rerr := filepath.EvalSymlinks(abs); rerr == nil {
			key = resolved
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, rootEntry{path: abs, source: spec.source})
	}
	return out
}

// ParseKind validates an installer kind filter.
func ParseKind(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "all":
		return "", nil
	case "dmg", "pkg", "mpkg", "iso", "xip", "zip":
		return strings.ToLower(strings.TrimSpace(s)), nil
	default:
		return "", fmt.Errorf("unknown installer kind %q: use all, dmg, pkg, mpkg, iso, xip, or zip", s)
	}
}

// Scan inspects configured locations for leftover installer packages and disk images.
func Scan(ctx context.Context, opts ScanOptions) (*ScanResult, error) {
	home := opts.HomeDir
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	wantKind, err := ParseKind(opts.Kind)
	if err != nil {
		return nil, err
	}

	var roots []rootEntry
	if len(opts.Roots) > 0 {
		roots = customRootEntries(opts.Roots)
	} else {
		roots = defaultRootEntries(home)
	}

	res := &ScanResult{}
	for _, r := range roots {
		res.Roots = append(res.Roots, r.path)
	}
	if len(roots) == 0 {
		return res, nil
	}

	seenFiles := make(map[string]struct{})
	for _, root := range roots {
		err := filepath.WalkDir(root.path, func(p string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				return nil
			}
			if p == root.path {
				return nil
			}

			// Do not follow symlinks beneath scan roots.
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}

			name := d.Name()
			lowerName := strings.ToLower(name)
			if d.IsDir() {
				if strings.HasSuffix(lowerName, ".app") ||
					strings.HasSuffix(lowerName, ".framework") ||
					name == ".git" || name == "node_modules" {
					return filepath.SkipDir
				}
				if strings.HasSuffix(lowerName, ".pkg") || strings.HasSuffix(lowerName, ".mpkg") {
					if handleInstallerCandidate(ctx, p, name, root.source, true, wantKind, opts, now, seenFiles, res) {
						return filepath.SkipDir
					}
					return filepath.SkipDir
				}
				return nil
			}

			handleInstallerCandidate(ctx, p, name, root.source, false, wantKind, opts, now, seenFiles, res)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	sort.Slice(res.Items, func(i, j int) bool {
		if res.Items[i].SizeBytes != res.Items[j].SizeBytes {
			return res.Items[i].SizeBytes > res.Items[j].SizeBytes
		}
		return res.Items[i].Path < res.Items[j].Path
	})
	res.TotalCount = len(res.Items)
	return res, nil
}

func handleInstallerCandidate(
	ctx context.Context,
	p string,
	name string,
	source string,
	isBundleDir bool,
	wantKind string,
	opts ScanOptions,
	now time.Time,
	seenFiles map[string]struct{},
	res *ScanResult,
) bool {
	ext := strings.ToLower(filepath.Ext(name))
	var kind string
	switch ext {
	case ".dmg", ".pkg", ".mpkg", ".iso", ".xip":
		kind = strings.TrimPrefix(ext, ".")
	case ".zip":
		if isBundleDir {
			return false
		}
		kind = "zip"
	default:
		return false
	}

	if wantKind != "" && kind != wantKind {
		return false
	}

	meta, err := fsutil.Lstat(p)
	if err != nil || meta.IsSymlink {
		return false
	}
	if meta.IsDataless {
		res.SkippedDataless++
		return false
	}

	if kind == "zip" && !isInstallerZip(p) {
		return false
	}

	var sizeBytes int64
	if isBundleDir {
		sres, serr := scanner.Scan(ctx, p, scanner.ScanOptions{Workers: 2})
		if serr != nil || sres.Root == nil {
			return false
		}
		sizeBytes = sres.Root.AllocatedBytes
	} else {
		if !meta.IsRegular {
			return false
		}
		sizeBytes = meta.AllocatedBytes
		if sizeBytes == 0 {
			sizeBytes = meta.ApparentBytes
		}
	}

	if opts.MinSize > 0 && sizeBytes < opts.MinSize {
		return false
	}

	age := now.Sub(meta.ModTime)
	if age < 0 {
		age = 0
	}
	if opts.MinAge > 0 && age < opts.MinAge {
		return false
	}

	canonical := p
	if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
		canonical = resolved
	}
	if _, dup := seenFiles[canonical]; dup {
		return true
	}
	seenFiles[canonical] = struct{}{}

	res.Items = append(res.Items, InstallerItem{
		Name:      name,
		Path:      p,
		Kind:      kind,
		Source:    source,
		SizeBytes: sizeBytes,
		ModTime:   meta.ModTime,
		Age:       age,
	})
	res.TotalBytes += sizeBytes
	return true
}

func isInstallerZip(path string) bool {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer zr.Close()

	limit := len(zr.File)
	if limit > maxZipInspectEntries {
		limit = maxZipInspectEntries
	}
	for i := 0; i < limit; i++ {
		lower := strings.ToLower(zr.File[i].Name)
		if strings.HasSuffix(lower, ".app/contents/info.plist") ||
			strings.HasSuffix(lower, ".pkg") ||
			strings.Contains(lower, ".pkg/") ||
			strings.HasSuffix(lower, ".mpkg") ||
			strings.Contains(lower, ".mpkg/") ||
			strings.HasSuffix(lower, ".dmg") {
			return true
		}
	}
	return false
}

// Clean removes selected installer files using SafeDeleter.
func Clean(ctx context.Context, deleter *fsutil.SafeDeleter, items []InstallerItem, opts CleanOptions) (CleanReport, error) {
	var report CleanReport
	if deleter == nil {
		return report, fmt.Errorf("deleter is nil")
	}
	mode := opts.Mode
	if mode == "" {
		mode = fsutil.ModeTrash
	}

	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		rec, err := deleter.Delete(ctx, it.Path, mode, opts.DryRun)
		res := CleanResult{
			Path:   it.Path,
			Bytes:  rec.Bytes,
			DryRun: opts.DryRun,
		}
		if err != nil {
			res.Error = err.Error()
			report.Failed++
		} else {
			report.FreedBytes += rec.Bytes
		}
		report.Results = append(report.Results, res)
	}
	return report, nil
}
