package devtools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/fsutil"
)

// DefaultTimeout is the time limit for one command.
const DefaultTimeout = 20 * time.Minute

const outputTailBytes = 8 * 1024

// Resolver finds tool executables. It searches PATH first and then the usual install folders on macOS.
type Resolver struct {
	HomeDir string
	// PathEnv is the PATH value to search. An empty value means the PATH of this process.
	PathEnv string
	// ExtraDirs replaces the default extra folders when it is not nil.
	ExtraDirs []string
	// NoProcessPath stops the use of the process PATH when PathEnv is empty.
	NoProcessPath bool
}

// NewResolver returns a Resolver with the default search folders for homeDir.
func NewResolver(homeDir string) Resolver {
	return Resolver{HomeDir: homeDir}
}

func (r Resolver) searchDirs() []string {
	pathEnv := r.PathEnv
	if pathEnv == "" && !r.NoProcessPath {
		pathEnv = os.Getenv("PATH")
	}
	var dirs []string
	seen := make(map[string]bool)
	add := func(d string) {
		if d == "" || seen[d] {
			return
		}
		seen[d] = true
		dirs = append(dirs, d)
	}
	for _, d := range filepath.SplitList(pathEnv) {
		add(d)
	}
	extra := r.ExtraDirs
	if extra == nil {
		extra = defaultExtraDirs(r.HomeDir)
	}
	for _, d := range extra {
		add(d)
	}
	return dirs
}

func defaultExtraDirs(home string) []string {
	dirs := []string{
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/usr/local/go/bin",
		"/Applications/Docker.app/Contents/Resources/bin",
		"/nix/var/nix/profiles/default/bin",
		"/usr/bin",
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, "go", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, "Library", "pnpm"),
			filepath.Join(home, "Library", "pnpm", "bin"),
			filepath.Join(home, ".deno", "bin"),
			filepath.Join(home, ".docker", "bin"),
			filepath.Join(home, ".nix-profile", "bin"),
			filepath.Join(home, "miniconda3", "bin"),
			filepath.Join(home, "anaconda3", "bin"),
			filepath.Join(home, "miniforge3", "bin"),
		)
	}
	return dirs
}

// LookPath returns the absolute path of the executable name.
func (r Resolver) LookPath(name string) (string, bool) {
	if name == "" {
		return "", false
	}
	if strings.ContainsRune(name, filepath.Separator) {
		if isExecutable(name) {
			return name, true
		}
		return "", false
	}
	for _, dir := range r.searchDirs() {
		p := filepath.Join(dir, name)
		if isExecutable(p) {
			return p, true
		}
	}
	return "", false
}

// PathEnvValue returns a PATH value that contains every search folder.
// Tools such as npm and brew start child processes that need this PATH.
func (r Resolver) PathEnvValue() string {
	return strings.Join(r.searchDirs(), string(os.PathListSeparator))
}

func isExecutable(p string) bool {
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}

// Status is a Command with the result of the executable lookup.
type Status struct {
	Command
	Path      string `json:"path,omitempty"`
	Installed bool   `json:"installed"`
	// Missing names the first executable or path that the lookup did not find.
	Missing string `json:"missing,omitempty"`
}

// ResolvedCommandLine returns the shell form of the command with the resolved binary name.
func (s Status) ResolvedCommandLine() string {
	if s.Path == "" {
		return s.CommandLine()
	}
	return joinCommandLine(filepath.Base(s.Path), s.Args)
}

// Resolve finds the executable for each command.
func Resolve(cmds []Command, r Resolver) []Status {
	out := make([]Status, 0, len(cmds))
	for _, c := range cmds {
		out = append(out, resolveOne(c, r))
	}
	return out
}

func resolveOne(c Command, r Resolver) Status {
	st := Status{Command: c}
	for _, b := range c.Binaries {
		if p, ok := r.LookPath(b); ok {
			st.Path = p
			break
		}
	}
	if st.Path == "" {
		if len(c.Binaries) > 0 {
			st.Missing = c.Binaries[0]
		}
		return st
	}
	for _, req := range c.Requires {
		if _, ok := r.LookPath(req); !ok {
			st.Missing = req
			return st
		}
	}
	if len(c.DetectPaths) > 0 {
		found := false
		for _, rel := range c.DetectPaths {
			p := rel
			if !filepath.IsAbs(p) {
				p = filepath.Join(r.HomeDir, rel)
			}
			if _, err := os.Stat(p); err == nil {
				found = true
				break
			}
		}
		if !found {
			st.Missing = c.DetectPaths[0]
			return st
		}
	}
	st.Installed = true
	return st
}

// Progress reports which command Run starts now.
type Progress struct {
	Index   int
	Total   int
	Command Status
}

// RunOptions configures Run.
type RunOptions struct {
	HomeDir  string
	Resolver Resolver
	DryRun   bool
	// Timeout is the time limit for one command. Zero means DefaultTimeout.
	Timeout time.Duration
	// Measure scans the linked cache targets before and after each command.
	Measure bool
	// Output receives the live output of each command when it is not nil.
	Output      io.Writer
	ProgressFn  func(Progress)
	ActiveCheck fsutil.ActiveChecker
	AllowActive bool
}

// Result is the outcome of one command.
type Result struct {
	ID          string        `json:"id"`
	Tool        string        `json:"tool"`
	CommandLine string        `json:"command_line"`
	DryRun      bool          `json:"dry_run"`
	Skipped     bool          `json:"skipped,omitempty"`
	SkipReason  string        `json:"skip_reason,omitempty"`
	ExitCode    int           `json:"exit_code"`
	Duration    time.Duration `json:"duration_ns"`
	Output      string        `json:"output,omitempty"`
	Error       string        `json:"error,omitempty"`
	Measured    bool          `json:"measured"`
	BytesBefore int64         `json:"bytes_before"`
	BytesAfter  int64         `json:"bytes_after"`
	FreedBytes  int64         `json:"freed_bytes"`
}

// Report summarizes a Run.
type Report struct {
	Results    []Result `json:"results"`
	FreedBytes int64    `json:"freed_bytes"`
	Skipped    int      `json:"skipped,omitempty"`
	Failed     int      `json:"failed"`
}

// Run executes the commands one after another. A failed command does not stop the next commands.
// Run returns an error only when ctx is canceled.
func Run(ctx context.Context, cmds []Status, opts RunOptions) (Report, error) {
	var report Report
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if opts.Resolver.HomeDir == "" {
		opts.Resolver.HomeDir = opts.HomeDir
	}
	env := commandEnv(opts.Resolver)

	for i, st := range cmds {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if opts.ProgressFn != nil {
			opts.ProgressFn(Progress{Index: i, Total: len(cmds), Command: st})
		}

		res := Result{
			ID:          st.ID,
			Tool:        st.Tool,
			CommandLine: st.ResolvedCommandLine(),
			DryRun:      opts.DryRun,
		}

		if !st.Installed {
			res.ExitCode = -1
			res.Error = fmt.Sprintf("%s is not installed", missingName(st))
			report.Failed++
			report.Results = append(report.Results, res)
			continue
		}
		if opts.DryRun {
			report.Results = append(report.Results, res)
			continue
		}
		if !opts.AllowActive && opts.ActiveCheck != nil && len(st.ActiveProcesses) > 0 {
			if proc, active := opts.ActiveCheck.ActiveProcess(st.ActiveProcesses); active {
				res.Skipped = true
				res.SkipReason = fmt.Sprintf("owner process %s is active", proc)
				report.Skipped++
				report.Results = append(report.Results, res)
				if opts.Output != nil {
					fmt.Fprintf(opts.Output, "SKIP %s (%s)\n", st.ID, res.SkipReason)
				}
				continue
			}
		}

		var foundBefore bool
		if opts.Measure && len(st.CacheTargetIDs) > 0 {
			res.BytesBefore, foundBefore = caches.MeasureTargets(ctx, opts.HomeDir, st.CacheTargetIDs)
		}

		if opts.Output != nil {
			fmt.Fprintf(opts.Output, "$ %s\n", res.CommandLine)
		}
		start := time.Now()
		output, exitCode, err := runOne(ctx, st, opts.HomeDir, env, timeout, opts.Output)
		res.Duration = time.Since(start)
		res.Output = output
		res.ExitCode = exitCode
		if err != nil {
			res.Error = err.Error()
			report.Failed++
		}

		if opts.Measure && len(st.CacheTargetIDs) > 0 && ctx.Err() == nil {
			var foundAfter bool
			res.BytesAfter, foundAfter = caches.MeasureTargets(ctx, opts.HomeDir, st.CacheTargetIDs)
			res.Measured = foundBefore || foundAfter
			if res.Measured && res.BytesBefore > res.BytesAfter {
				res.FreedBytes = res.BytesBefore - res.BytesAfter
				report.FreedBytes += res.FreedBytes
			}
		}
		report.Results = append(report.Results, res)
		if err := ctx.Err(); err != nil {
			return report, err
		}
	}
	return report, nil
}

func missingName(st Status) string {
	if st.Missing != "" {
		return st.Missing
	}
	if len(st.Binaries) > 0 {
		return st.Binaries[0]
	}
	return st.Tool
}

func commandEnv(r Resolver) []string {
	base := os.Environ()
	env := make([]string, 0, len(base)+4)
	for _, kv := range base {
		if strings.HasPrefix(kv, "PATH=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"PATH="+r.PathEnvValue(),
		"HOMEBREW_NO_AUTO_UPDATE=1",
		"HOMEBREW_NO_ENV_HINTS=1",
		"NONINTERACTIVE=1",
	)
}

func runOne(ctx context.Context, st Status, home string, env []string, timeout time.Duration, live io.Writer) (string, int, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, st.Path, st.Args...)
	cmd.Env = env
	// Run from the home folder. Then a project config in the current folder
	// cannot change a global cleanup command.
	if info, err := os.Stat(home); home != "" && err == nil && info.IsDir() {
		cmd.Dir = home
	}
	cmd.Stdin = nil
	cmd.WaitDelay = 5 * time.Second

	tail := &tailBuffer{limit: outputTailBytes}
	var w io.Writer = tail
	if live != nil {
		w = io.MultiWriter(tail, live)
	}
	sw := &syncWriter{w: w}
	cmd.Stdout = sw
	cmd.Stderr = sw

	err := cmd.Run()
	out := strings.TrimRight(tail.String(), "\n")
	if err == nil {
		return out, 0, nil
	}
	if errors.Is(cctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		return out, -1, fmt.Errorf("timed out after %s", timeout)
	}
	if ctx.Err() != nil {
		return out, -1, ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		if line := lastLine(out); line != "" {
			return out, code, fmt.Errorf("exit status %d: %s", code, line)
		}
		return out, code, fmt.Errorf("exit status %d", code)
	}
	return out, -1, err
}

// LastLine returns the last line of s that is not empty.
func LastLine(s string) string { return lastLine(s) }

func lastLine(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// tailBuffer keeps only the last limit bytes that it receives.
type tailBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	t.buf.Write(p)
	if over := t.buf.Len() - t.limit; over > 0 {
		t.buf.Next(over)
	}
	return n, nil
}

func (t *tailBuffer) String() string { return t.buf.String() }
