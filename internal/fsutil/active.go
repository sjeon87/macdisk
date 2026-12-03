package fsutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// ActiveChecker reports whether owner processes or browser locks are active.
type ActiveChecker interface {
	ActiveProcess(names []string) (string, bool)
	ActiveBrowserLock(appSupportDir string) (bool, string)
}

// NoopActiveChecker never reports active processes or locks. Tests use it for isolation.
type NoopActiveChecker struct{}

// ActiveProcess returns false for all process names.
func (NoopActiveChecker) ActiveProcess([]string) (string, bool) {
	return "", false
}

// ActiveBrowserLock returns false for all directories.
func (NoopActiveChecker) ActiveBrowserLock(string) (bool, string) {
	return false, ""
}

const processCacheTTL = 2 * time.Second

// ProcessActiveChecker inspects running processes via ps and Chromium SingletonLock symlinks.
type ProcessActiveChecker struct {
	mu       sync.Mutex
	cachedAt time.Time
	procs    map[string]struct{}
	runPS    func() ([]byte, error)
	nowFn    func() time.Time
	killFn   func(pid int) error
}

// NewProcessActiveChecker constructs a ProcessActiveChecker using host OS process tools.
func NewProcessActiveChecker() *ProcessActiveChecker {
	return &ProcessActiveChecker{
		runPS:  defaultRunPS,
		nowFn:  time.Now,
		killFn: defaultSignalZero,
	}
}

func defaultRunPS() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "ps", "-axo", "comm=").Output()
}

func defaultSignalZero(pid int) error {
	return unix.Kill(pid, 0)
}

// ActiveProcess returns the first running process basename that matches names.
func (c *ProcessActiveChecker) ActiveProcess(names []string) (string, bool) {
	if c == nil || len(names) == 0 {
		return "", false
	}
	procs := c.snapshotProcesses()
	for _, name := range names {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		if _, ok := procs[trimmed]; ok {
			return trimmed, true
		}
	}
	return "", false
}

func (c *ProcessActiveChecker) snapshotProcesses() map[string]struct{} {
	nowFn := c.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	runPS := c.runPS
	if runPS == nil {
		runPS = defaultRunPS
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := nowFn()
	if c.procs != nil && now.Sub(c.cachedAt) < processCacheTTL {
		return c.procs
	}

	out, err := runPS()
	if err != nil {
		if c.procs != nil {
			return c.procs
		}
		return nil
	}

	parsed := parseProcessBasenames(out)
	c.procs = parsed
	c.cachedAt = now
	return parsed
}

func parseProcessBasenames(out []byte) map[string]struct{} {
	procs := make(map[string]struct{})
	for _, line := range strings.Split(string(out), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		base := filepath.Base(trimmed)
		if base != "" && base != "." && base != "/" {
			procs[base] = struct{}{}
		}
	}
	return procs
}

// ActiveBrowserLock reads SingletonLock in appSupportDir and checks whether the owning PID runs.
func (c *ProcessActiveChecker) ActiveBrowserLock(appSupportDir string) (bool, string) {
	if c == nil || strings.TrimSpace(appSupportDir) == "" {
		return false, ""
	}
	lockPath := filepath.Join(appSupportDir, "SingletonLock")
	target, err := os.Readlink(lockPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, ""
		}
		return true, "browser lock unreadable"
	}

	dash := strings.LastIndex(target, "-")
	if dash < 0 || dash == len(target)-1 {
		return true, "browser lock active"
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(target[dash+1:]))
	if convErr != nil || pid <= 0 {
		return true, "browser lock active"
	}

	killFn := c.killFn
	if killFn == nil {
		killFn = defaultSignalZero
	}
	kerr := killFn(pid)
	if kerr == nil || errors.Is(kerr, unix.EPERM) {
		return true, fmt.Sprintf("browser process %d is active", pid)
	}
	if errors.Is(kerr, unix.ESRCH) {
		return false, ""
	}
	return true, "browser lock active"
}

// BrowserAppSupportForCache maps a ~/Library/Caches entry name to its Chromium Application Support directory.
func BrowserAppSupportForCache(homeDir, cacheName string) string {
	if strings.TrimSpace(homeDir) == "" {
		return ""
	}
	appSupport := filepath.Join(homeDir, "Library", "Application Support")
	switch strings.ToLower(strings.TrimSpace(cacheName)) {
	case "google/chrome", "google", "com.google.chrome":
		return filepath.Join(appSupport, "Google", "Chrome")
	case "bravesoftware", "brave-browser", "com.brave.browser":
		return filepath.Join(appSupport, "BraveSoftware", "Brave-Browser")
	case "microsoft edge", "com.microsoft.edgemac":
		return filepath.Join(appSupport, "Microsoft Edge")
	case "vivaldi", "com.vivaldi.vivaldi":
		return filepath.Join(appSupport, "Vivaldi")
	case "arc", "company.thebrowser.browser":
		return filepath.Join(appSupport, "Arc", "User Data")
	case "chromium", "org.chromium.chromium":
		return filepath.Join(appSupport, "Chromium")
	case "dia", "company.thebrowser.dia":
		return filepath.Join(appSupport, "Dia", "User Data")
	default:
		return ""
	}
}

// BrowserProcessNamesForCache returns process names associated with non-Chromium browser cache entries.
func BrowserProcessNamesForCache(cacheName string) []string {
	switch strings.ToLower(strings.TrimSpace(cacheName)) {
	case "safari", "com.apple.safari":
		return []string{"Safari"}
	case "firefox", "org.mozilla.firefox":
		return []string{"firefox", "Firefox"}
	default:
		return nil
	}
}
