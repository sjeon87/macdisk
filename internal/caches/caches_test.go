package caches

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeon/macdisk/internal/fsutil"
)

type mockBackend struct {
	trashed   []string
	permanent []string
}

func (m *mockBackend) Trash(_ context.Context, path string) error {
	m.trashed = append(m.trashed, path)
	return os.RemoveAll(path)
}

func (m *mockBackend) PermanentDelete(_ context.Context, path string) error {
	m.permanent = append(m.permanent, path)
	return os.RemoveAll(path)
}

func findTarget(targets []CacheTarget, id string) (CacheTarget, bool) {
	for _, t := range targets {
		if t.ID == id {
			return t, true
		}
	}
	return CacheTarget{}, false
}

func TestScanNoDoubleCountUserCaches(t *testing.T) {
	home := t.TempDir()
	hbDir := filepath.Join(home, "Library", "Caches", "Homebrew")
	appDir := filepath.Join(home, "Library", "Caches", "com.example.App")
	appleDir := filepath.Join(home, "Library", "Caches", "com.apple.Safari")
	for _, d := range []string{hbDir, appDir, appleDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(hbDir, "pkg.tar.gz"), make([]byte, 8192), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "cache.bin"), make([]byte, 16384), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appleDir, "sys.db"), make([]byte, 32768), 0o644); err != nil {
		t.Fatal(err)
	}

	targets, err := Scan(context.Background(), home)
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	hb, ok := findTarget(targets, "homebrew")
	if !ok || !hb.Exists || hb.SizeBytes == 0 {
		t.Fatalf("homebrew target missing or empty: %+v", hb)
	}

	uc, ok := findTarget(targets, "user-caches")
	if !ok || !uc.Exists {
		t.Fatalf("user-caches target missing: %+v", uc)
	}
	if len(uc.Children) != 1 || uc.Children[0].Name != "com.example.App" {
		t.Fatalf("user-caches children = %+v, want only com.example.App", uc.Children)
	}
	if uc.SizeBytes == 0 || uc.SizeBytes >= hb.SizeBytes+32768 {
		t.Fatalf("user-caches SizeBytes = %d included excluded dirs", uc.SizeBytes)
	}

	backend := &mockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")
	report, err := Clean(context.Background(), deleter, []CacheTarget{uc}, CleanOptions{
		Mode: fsutil.ModeTrash,
	})
	if err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if report.Failed != 0 || report.FreedBytes == 0 {
		t.Fatalf("unexpected Clean report: %+v", report)
	}
	if _, err := os.Stat(hbDir); err != nil {
		t.Fatalf("Homebrew cache was removed when cleaning user-caches: %v", err)
	}
	if _, err := os.Stat(appleDir); err != nil {
		t.Fatalf("Apple cache was removed when cleaning user-caches: %v", err)
	}
	if _, err := os.Stat(appDir); !os.IsNotExist(err) {
		t.Fatalf("com.example.App cache still exists after clean")
	}
}

func TestCleanTrashRequiresPermanent(t *testing.T) {
	home := t.TempDir()
	trashDir := filepath.Join(home, ".Trash")
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(trashDir, "old.zip")
	if err := os.WriteFile(oldFile, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	targets, err := Scan(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	trashTarget, ok := findTarget(targets, "trash")
	if !ok || !trashTarget.Exists {
		t.Fatalf("trash target missing")
	}

	backend := &mockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")

	rep, err := Clean(context.Background(), deleter, []CacheTarget{trashTarget}, CleanOptions{
		Mode: fsutil.ModeTrash,
	})
	if err != nil {
		t.Fatalf("Clean returned error: %v", err)
	}
	if rep.Failed != 1 {
		t.Fatalf("expected Failed = 1 for ModeTrash on Trash target, got %d", rep.Failed)
	}
	if _, err := os.Stat(oldFile); err != nil {
		t.Fatalf("oldFile should still exist")
	}

	rep, err = Clean(context.Background(), deleter, []CacheTarget{trashTarget}, CleanOptions{
		Mode: fsutil.ModePermanent,
	})
	if err != nil {
		t.Fatalf("Clean permanent failed: %v", err)
	}
	if rep.Failed != 0 || len(backend.permanent) != 1 {
		t.Fatalf("unexpected permanent clean report: %+v, backend=%+v", rep, backend)
	}
}

type mockActiveChecker struct {
	procs map[string]bool
	locks map[string]string
}

func (m mockActiveChecker) ActiveProcess(names []string) (string, bool) {
	for _, n := range names {
		if m.procs[n] {
			return n, true
		}
	}
	return "", false
}

func (m mockActiveChecker) ActiveBrowserLock(dir string) (bool, string) {
	if reason, ok := m.locks[dir]; ok {
		return true, reason
	}
	return false, ""
}

func TestScanAndCleanSkipsActiveTargetsAndBrowsers(t *testing.T) {
	home := t.TempDir()
	pnpmDir := filepath.Join(home, "Library", "Caches", "pnpm")
	chromeCache := filepath.Join(home, "Library", "Caches", "Google")
	chromeSupport := filepath.Join(home, "Library", "Application Support", "Google", "Chrome")
	safariCache := filepath.Join(home, "Library", "Caches", "Safari")
	otherCache := filepath.Join(home, "Library", "Caches", "com.example.Idle")

	for _, d := range []string{pnpmDir, chromeCache, chromeSupport, safariCache, otherCache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		filepath.Join(pnpmDir, "dlx.tgz"),
		filepath.Join(chromeCache, "cache.bin"),
		filepath.Join(safariCache, "cache.bin"),
		filepath.Join(otherCache, "idle.bin"),
	} {
		if err := os.WriteFile(f, make([]byte, 8192), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	checker := mockActiveChecker{
		procs: map[string]bool{"pnpm": true, "Safari": true},
		locks: map[string]string{chromeSupport: "browser process 42 is active"},
	}

	targets, err := ScanWithChecker(context.Background(), home, checker)
	if err != nil {
		t.Fatalf("ScanWithChecker failed: %v", err)
	}
	pnpmTarget, ok := findTarget(targets, "pnpm-cache")
	if !ok || pnpmTarget.ActiveWarning == "" {
		t.Fatalf("expected ActiveWarning on pnpm-cache, got %+v", pnpmTarget)
	}
	ucTarget, ok := findTarget(targets, "user-caches")
	if !ok || ucTarget.ActiveWarning == "" {
		t.Fatalf("expected ActiveWarning on user-caches, got %+v", ucTarget)
	}

	backend := &mockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")

	rep, err := Clean(context.Background(), deleter, []CacheTarget{pnpmTarget, ucTarget}, CleanOptions{
		Mode:        fsutil.ModeTrash,
		ActiveCheck: checker,
		HomeDir:     home,
	})
	if err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if rep.Failed != 0 || rep.Skipped != 3 {
		t.Fatalf("expected Failed=0, Skipped=3 (pnpm, chrome, safari), got %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(pnpmDir, "dlx.tgz")); err != nil {
		t.Fatalf("active pnpm cache was removed: %v", err)
	}
	if _, err := os.Stat(chromeCache); err != nil {
		t.Fatalf("active Chrome cache was removed: %v", err)
	}
	if _, err := os.Stat(safariCache); err != nil {
		t.Fatalf("active Safari cache was removed: %v", err)
	}
	if _, err := os.Stat(otherCache); !os.IsNotExist(err) {
		t.Fatalf("idle cache was not cleaned")
	}

	// AllowActive overrides the guard.
	rep2, err := Clean(context.Background(), deleter, []CacheTarget{pnpmTarget}, CleanOptions{
		Mode:        fsutil.ModeTrash,
		ActiveCheck: checker,
		AllowActive: true,
		HomeDir:     home,
	})
	if err != nil || rep2.Skipped != 0 || rep2.Failed != 0 {
		t.Fatalf("AllowActive clean failed: rep=%+v err=%v", rep2, err)
	}
	if _, err := os.Stat(filepath.Join(pnpmDir, "dlx.tgz")); !os.IsNotExist(err) {
		t.Fatalf("AllowActive did not remove pnpm cache")
	}
}
