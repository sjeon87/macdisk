package fsutil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DeleteMode selects how SafeDeleter removes a target path.
type DeleteMode string

const (
	ModeTrash     DeleteMode = "trash"
	ModePermanent DeleteMode = "permanent"
)

// DeleteRecord stores one removal attempt in the audit log.
type DeleteRecord struct {
	Timestamp time.Time  `json:"timestamp"`
	Path      string     `json:"path"`
	Mode      DeleteMode `json:"mode"`
	Bytes     int64      `json:"bytes"`
	DryRun    bool       `json:"dry_run"`
	Error     string     `json:"error,omitempty"`
}

// Backend executes trash and permanent delete operations.
type Backend interface {
	Trash(ctx context.Context, path string) error
	PermanentDelete(ctx context.Context, path string) error
}

const finderAuthTimeout = 90 * time.Second

// MacBackend runs native macOS trash and filesystem removal commands.
type MacBackend struct {
	DisableFinderFallback       bool
	AllowNonInteractiveFallback bool
	hasTrash                    func() bool
	runTrash                    func(ctx context.Context, absPath string) (string, error)
	runFinder                   func(ctx context.Context, absPath string) (string, error)
	isInteractive               func() bool
}

func (b MacBackend) trashAvailable() bool {
	if b.hasTrash != nil {
		return b.hasTrash()
	}
	_, err := os.Stat("/usr/bin/trash")
	return err == nil
}

func (b MacBackend) interactive() bool {
	if b.isInteractive != nil {
		return b.isInteractive()
	}
	return isInteractiveTerminal()
}

func (b MacBackend) execTrash(ctx context.Context, absPath string) (string, error) {
	if b.runTrash != nil {
		return b.runTrash(ctx, absPath)
	}
	// Pass -s so /usr/bin/trash returns a non-zero exit code on failure.
	// Do not pass "--" because /usr/bin/trash treats "--" as a filename.
	cmd := exec.CommandContext(ctx, "/usr/bin/trash", "-s", absPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	return strings.TrimSpace(stderr.String()), err
}

func (b MacBackend) execFinder(ctx context.Context, absPath string) (string, error) {
	if b.runFinder != nil {
		return b.runFinder(ctx, absPath)
	}
	script := "on run argv\ntell application \"Finder\" to delete POSIX file (item 1 of argv)\nend run"
	cmd := exec.CommandContext(ctx, "osascript", "-e", script, absPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	return strings.TrimSpace(stderr.String()), err
}

func isTrashPermissionError(msg string, err error) bool {
	if os.IsPermission(err) {
		return true
	}
	lower := strings.ToLower(msg)
	needles := []string{
		"code=513",
		"code=-5000",
		"code=-54",
		"nsposixerrordomain code=1",
		"nsposixerrordomain code=13",
		"afpaccessdenied",
		"permission denied",
		"operation not permitted",
		"don't have permission",
		"don\u2019t have permission",
		"insufficient access privileges",
		"not authorized",
	}
	for _, n := range needles {
		if strings.Contains(lower, n) {
			return true
		}
	}
	return false
}

// Trash moves path to the macOS Trash folder.
func (b MacBackend) Trash(ctx context.Context, path string) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return err
	}

	if b.trashAvailable() {
		msg, runErr := b.execTrash(ctx, absPath)
		if runErr == nil {
			return nil
		}
		if !b.DisableFinderFallback && isTrashPermissionError(msg, runErr) {
			if b.AllowNonInteractiveFallback || b.interactive() {
				finderCtx := ctx
				if _, hasDeadline := ctx.Deadline(); !hasDeadline {
					var cancel context.CancelFunc
					finderCtx, cancel = context.WithTimeout(ctx, finderAuthTimeout)
					defer cancel()
				}
				fMsg, fErr := b.execFinder(finderCtx, absPath)
				if fErr == nil {
					return nil
				}
				if fMsg == "" {
					return fmt.Errorf("osascript trash failed for %s: %w", absPath, fErr)
				}
				return fmt.Errorf("osascript trash failed for %s: %s", absPath, fMsg)
			}
			detail := msg
			if detail == "" {
				detail = runErr.Error()
			}
			return fmt.Errorf("move to trash failed for %s: permission denied. Run in an interactive terminal for Finder authentication. %s", absPath, detail)
		}
		if msg == "" {
			return fmt.Errorf("move to trash failed for %s: %w", absPath, runErr)
		}
		return fmt.Errorf("move to trash failed for %s: %s", absPath, msg)
	}

	fMsg, fErr := b.execFinder(ctx, absPath)
	if fErr != nil {
		if fMsg == "" {
			return fmt.Errorf("osascript trash failed for %s: %w", absPath, fErr)
		}
		return fmt.Errorf("osascript trash failed for %s: %s", absPath, fMsg)
	}
	return nil
}

// PermanentDelete removes path and all children permanently.
func (MacBackend) PermanentDelete(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.RemoveAll(path)
	if err == nil {
		return nil
	}
	if !os.IsPermission(err) {
		return err
	}
	makeTreeWritable(path)
	return os.RemoveAll(path)
}

func makeTreeWritable(path string) {
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return
	}
	if info.IsDir() {
		_ = os.Chmod(path, info.Mode().Perm()|0o700)
		entries, readErr := os.ReadDir(path)
		if readErr != nil {
			return
		}
		for _, entry := range entries {
			makeTreeWritable(filepath.Join(path, entry.Name()))
		}
		return
	}
	_ = os.Chmod(path, info.Mode().Perm()|0o600)
}

// SafeDeleter validates targets against protected paths before deletion.
type SafeDeleter struct {
	Backend     Backend
	HomeDir     string
	HistoryPath string
	mu          sync.Mutex
}

// DefaultHistoryPath returns the default JSONL audit log path under homeDir.
func DefaultHistoryPath(homeDir string) string {
	if homeDir == "" {
		return ""
	}
	return filepath.Join(homeDir, ".local", "state", "macdisk", "history.jsonl")
}

// NewSafeDeleter constructs a SafeDeleter with default MacBackend when backend is nil.
func NewSafeDeleter(backend Backend, homeDir, historyPath string) *SafeDeleter {
	if backend == nil {
		backend = MacBackend{}
	}
	return &SafeDeleter{
		Backend:     backend,
		HomeDir:     homeDir,
		HistoryPath: historyPath,
	}
}

// ValidateTarget checks path safety and returns the cleaned absolute path.
func (d *SafeDeleter) ValidateTarget(path string, mode DeleteMode) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("target path is empty")
	}
	if strings.ContainsRune(path, '\x00') {
		return "", errors.New("target path contains null byte")
	}
	if mode != ModeTrash && mode != ModePermanent {
		return "", fmt.Errorf("invalid delete mode %q", mode)
	}

	absPath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("resolve path %q failed: %w", path, err)
	}

	candidates := []string{absPath}
	parent := filepath.Dir(absPath)
	if resolvedParent, err := filepath.EvalSymlinks(parent); err == nil {
		var resolvedTarget string
		if absPath == "/" {
			resolvedTarget = "/"
		} else {
			resolvedTarget = filepath.Join(resolvedParent, filepath.Base(absPath))
		}
		if resolvedTarget != absPath {
			candidates = append(candidates, resolvedTarget)
		}
	}

	exactProtected, prefixProtected, trashRoots := d.protectedSets()

	for _, cand := range candidates {
		if _, blocked := exactProtected[cand]; blocked {
			return "", fmt.Errorf("target path %s is protected", cand)
		}
		for _, prefix := range prefixProtected {
			if cand == prefix || strings.HasPrefix(cand, prefix+"/") {
				return "", fmt.Errorf("target path %s is inside protected directory %s", cand, prefix)
			}
		}
		if mode == ModeTrash {
			for _, trashRoot := range trashRoots {
				if cand == trashRoot || strings.HasPrefix(cand, trashRoot+"/") {
					return "", fmt.Errorf("items in Trash require permanent delete: %s", cand)
				}
			}
		}
		inTrash := mode == ModePermanent && isInsideAny(cand, trashRoots)
		if !inTrash {
			if reason, sensitive := checkSensitivePath(cand); sensitive {
				return "", fmt.Errorf("target path %s is protected (%s)", cand, reason)
			}
		}
	}

	return absPath, nil
}

func isInsideAny(cand string, roots []string) bool {
	for _, r := range roots {
		if strings.HasPrefix(cand, r+"/") {
			return true
		}
	}
	return false
}

var protectedSensitiveBasenames = map[string]struct{}{
	".env":             {},
	".env.local":       {},
	".env.production":  {},
	".env.development": {},
	".env.staging":     {},
	".npmrc":           {},
	".yarnrc":          {},
	".yarnrc.yml":      {},
	".pypirc":          {},
	".netrc":           {},
}

var protectedSensitiveSegments = map[string]struct{}{
	".vscode": {},
	".idea":   {},
	".zed":    {},
	".git":    {},
}

func checkSensitivePath(cand string) (string, bool) {
	lowerBase := strings.ToLower(filepath.Base(cand))
	if _, ok := protectedSensitiveBasenames[lowerBase]; ok {
		return "sensitive file " + lowerBase, true
	}
	if strings.HasPrefix(lowerBase, "favoriteitems.sfl") ||
		strings.HasPrefix(lowerBase, "com.apple.lssharedfilelist.favoriteitems.sfl") {
		return "Finder favorites file", true
	}
	for _, seg := range strings.Split(cand, "/") {
		if _, ok := protectedSensitiveSegments[strings.ToLower(seg)]; ok {
			return "protected directory " + seg, true
		}
	}
	return "", false
}

func (d *SafeDeleter) protectedSets() (map[string]struct{}, []string, []string) {
	exact := map[string]struct{}{
		"/":                     {},
		"/System":               {},
		"/System/Volumes":       {},
		"/System/Volumes/Data":  {},
		"/System/Applications":  {},
		"/Applications":         {},
		"/Library":              {},
		"/Users":                {},
		"/usr":                  {},
		"/bin":                  {},
		"/sbin":                 {},
		"/etc":                  {},
		"/var":                  {},
		"/private":              {},
		"/private/var":          {},
		"/private/etc":          {},
		"/opt":                  {},
		"/dev":                  {},
		"/Volumes":              {},
	}

	var trashRoots []string
	for _, home := range d.homeVariants() {
		homeExact := []string{
			home,
			filepath.Join(home, "Library"),
			filepath.Join(home, "Desktop"),
			filepath.Join(home, "Documents"),
			filepath.Join(home, "Downloads"),
			filepath.Join(home, "Pictures"),
			filepath.Join(home, "Movies"),
			filepath.Join(home, "Music"),
			filepath.Join(home, ".Trash"),
		}
		for _, p := range homeExact {
			exact[p] = struct{}{}
		}
		trashRoots = append(trashRoots, filepath.Join(home, ".Trash"))
	}

	prefixes := []string{
		"/System",
		"/usr",
		"/bin",
		"/sbin",
		"/dev",
	}
	for _, home := range d.homeVariants() {
		prefixes = append(prefixes,
			filepath.Join(home, ".ssh"),
			filepath.Join(home, ".gnupg"),
			filepath.Join(home, ".aws"),
			filepath.Join(home, ".kube"),
			filepath.Join(home, "Library", "Keychains"),
		)
	}

	return exact, prefixes, trashRoots
}

func (d *SafeDeleter) homeVariants() []string {
	if d.HomeDir == "" {
		return nil
	}
	cleanHome := filepath.Clean(d.HomeDir)
	variants := []string{cleanHome}
	if resolved, err := filepath.EvalSymlinks(cleanHome); err == nil && resolved != cleanHome {
		variants = append(variants, resolved)
	}
	return variants
}

// Delete validates path, executes or simulates removal, and records the result.
func (d *SafeDeleter) Delete(ctx context.Context, path string, mode DeleteMode, dryRun bool) (DeleteRecord, error) {
	rec := DeleteRecord{
		Timestamp: time.Now().UTC(),
		Path:      path,
		Mode:      mode,
		DryRun:    dryRun,
	}

	validPath, err := d.ValidateTarget(path, mode)
	if err != nil {
		rec.Error = err.Error()
		d.appendHistory(rec)
		return rec, err
	}
	rec.Path = validPath

	size, sizeErr := MeasurePathSize(validPath)
	if sizeErr != nil {
		rec.Error = sizeErr.Error()
		d.appendHistory(rec)
		return rec, sizeErr
	}
	rec.Bytes = size

	if dryRun {
		d.appendHistory(rec)
		return rec, nil
	}

	backend := d.Backend
	if backend == nil {
		backend = MacBackend{}
	}

	switch mode {
	case ModeTrash:
		err = backend.Trash(ctx, validPath)
	case ModePermanent:
		err = backend.PermanentDelete(ctx, validPath)
	default:
		err = fmt.Errorf("invalid delete mode %q", mode)
	}
	if err != nil {
		rec.Error = err.Error()
		d.appendHistory(rec)
		return rec, err
	}

	d.appendHistory(rec)
	return rec, nil
}

// MeasurePathSize returns total allocated bytes for path without following symlinks.
func MeasurePathSize(path string) (int64, error) {
	meta, err := Lstat(path)
	if err != nil {
		return 0, err
	}
	if !meta.IsDir {
		return meta.AllocatedBytes, nil
	}

	var total int64
	_ = filepath.WalkDir(path, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			m, lerr := Lstat(p)
			if lerr == nil {
				total += m.AllocatedBytes
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		m, lerr := Lstat(p)
		if lerr == nil {
			total += m.AllocatedBytes
		}
		return nil
	})
	return total, nil
}

func (d *SafeDeleter) appendHistory(rec DeleteRecord) {
	if d.HistoryPath == "" {
		return
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(d.HistoryPath), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(d.HistoryPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
