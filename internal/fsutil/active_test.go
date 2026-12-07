package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestProcessActiveCheckerCacheAndMatch(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	calls := 0
	checker := &ProcessActiveChecker{
		nowFn: func() time.Time { return now },
		runPS: func() ([]byte, error) {
			calls++
			return []byte("/opt/homebrew/bin/pnpm\n/Applications/Xcode.app/Contents/MacOS/Xcode\n"), nil
		},
	}

	if proc, ok := checker.ActiveProcess([]string{"brew", "pnpm"}); !ok || proc != "pnpm" {
		t.Fatalf("ActiveProcess = (%q, %t), want (\"pnpm\", true)", proc, ok)
	}
	if _, ok := checker.ActiveProcess([]string{"uv"}); ok {
		t.Fatalf("expected uv to be inactive")
	}
	if calls != 1 {
		t.Fatalf("ps calls = %d, want 1 within cache TTL", calls)
	}

	now = now.Add(3 * time.Second)
	if proc, ok := checker.ActiveProcess([]string{"Xcode"}); !ok || proc != "Xcode" {
		t.Fatalf("ActiveProcess after TTL = (%q, %t), want (\"Xcode\", true)", proc, ok)
	}
	if calls != 2 {
		t.Fatalf("ps calls after TTL = %d, want 2", calls)
	}
}

func TestActiveBrowserLockStates(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "SingletonLock")

	checker := &ProcessActiveChecker{
		killFn: func(pid int) error {
			switch pid {
			case 1234:
				return nil
			case 2345:
				return unix.EPERM
			case 9999:
				return unix.ESRCH
			default:
				return errors.New("unexpected pid")
			}
		},
	}

	// Missing lock is inactive.
	if active, _ := checker.ActiveBrowserLock(dir); active {
		t.Fatalf("missing lock reported active")
	}

	// Active PID returns active.
	if err := os.Symlink("MacBook.local-1234", lockPath); err != nil {
		t.Fatal(err)
	}
	if active, reason := checker.ActiveBrowserLock(dir); !active || reason == "" {
		t.Fatalf("live pid lock = (%t, %q), want active", active, reason)
	}

	// EPERM PID returns active.
	_ = os.Remove(lockPath)
	if err := os.Symlink("MacBook.local-2345", lockPath); err != nil {
		t.Fatal(err)
	}
	if active, _ := checker.ActiveBrowserLock(dir); !active {
		t.Fatalf("EPERM pid lock reported inactive")
	}

	// ESRCH PID is stale and returns inactive.
	_ = os.Remove(lockPath)
	if err := os.Symlink("MacBook.local-9999", lockPath); err != nil {
		t.Fatal(err)
	}
	if active, _ := checker.ActiveBrowserLock(dir); active {
		t.Fatalf("ESRCH stale lock reported active")
	}

	// Non-symlink regular file is unreadable as a symlink and stays fail-closed active.
	_ = os.Remove(lockPath)
	if err := os.WriteFile(lockPath, []byte("locked"), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, _ := checker.ActiveBrowserLock(dir); !active {
		t.Fatalf("non-symlink lock reported inactive")
	}

	// Verify real helper lookup paths.
	home := "/Users/demo"
	if got := BrowserAppSupportForCache(home, "BraveSoftware"); got != filepath.Join(home, "Library", "Application Support", "BraveSoftware", "Brave-Browser") {
		t.Fatalf("unexpected Brave support dir: %q", got)
	}
	if got := BrowserProcessNamesForCache("org.mozilla.firefox"); len(got) == 0 {
		t.Fatalf("expected firefox process names")
	}
	_ = strconv.Itoa(0)
}

func TestProcessActiveCheckerActiveBundle(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	checker := &ProcessActiveChecker{
		nowFn: func() time.Time { return now },
		runPS: func() ([]byte, error) {
			return []byte(strings.Join([]string{
				"/Applications/Demo.app/Contents/MacOS/Demo",
				"/Applications/HelperHost.app/Contents/Frameworks/Nested Helper.app/Contents/MacOS/Nested Helper",
				"/Applications/My App.app/Contents/MacOS/My App",
				"/Applications/FooBar.app/Contents/MacOS/FooBar",
			}, "\n")), nil
		},
	}

	if proc, ok := checker.ActiveBundle("/Applications/Demo.app"); !ok || proc != "Demo" {
		t.Fatalf("ActiveBundle(Demo.app) = (%q, %t), want (\"Demo\", true)", proc, ok)
	}
	if proc, ok := checker.ActiveBundle("/Applications/HelperHost.app"); !ok || proc != "Nested Helper" {
		t.Fatalf("ActiveBundle(HelperHost.app) = (%q, %t), want (\"Nested Helper\", true)", proc, ok)
	}
	if proc, ok := checker.ActiveBundle("/Applications/My App.app"); !ok || proc != "My App" {
		t.Fatalf("ActiveBundle(My App.app) = (%q, %t), want (\"My App\", true)", proc, ok)
	}
	if proc, ok := checker.ActiveBundle("/Applications/Foo.app"); ok {
		t.Fatalf("ActiveBundle(Foo.app) matched %q, want false", proc)
	}
}
