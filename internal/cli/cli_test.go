package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"howett.net/plist"

	"github.com/jeon/macdisk/internal/apps"
	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/dupes"
	"github.com/jeon/macdisk/internal/fsutil"
)

type cliMockBackend struct {
	trashed   []string
	permanent []string
}

func (m *cliMockBackend) Trash(_ context.Context, path string) error {
	m.trashed = append(m.trashed, path)
	return os.RemoveAll(path)
}

func (m *cliMockBackend) PermanentDelete(_ context.Context, path string) error {
	m.permanent = append(m.permanent, path)
	return os.RemoveAll(path)
}

func runCLICommand(t *testing.T, deps AppDeps, args ...string) (string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	deps.Stdout = &stdout
	deps.Stderr = &stderr
	if deps.Stdin == nil {
		deps.Stdin = strings.NewReader("")
	}
	cmd := NewRootCmd(deps)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), err
}

func writeTestPlist(t *testing.T, path string, meta apps.BundleMeta) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := plist.NewEncoderForFormat(f, plist.XMLFormat).Encode(meta); err != nil {
		t.Fatal(err)
	}
}

func TestCLIScanLargeDupesJSONAndDryRun(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	work := filepath.Join(home, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}

	payload := bytes.Repeat([]byte("X"), 16384)
	f1 := filepath.Join(work, "copy1.bin")
	f2 := filepath.Join(work, "copy2.bin")
	if err := os.WriteFile(f1, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	backend := &cliMockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")
	appCfg := apps.Config{HomeDir: home, AppDirs: []string{filepath.Join(root, "Applications")}}
	deps := AppDeps{HomeDir: home, Deleter: deleter, AppConfig: &appCfg}

	// version
	verOut, err := runCLICommand(t, deps, "version")
	if err != nil {
		t.Fatalf("version failed: %v", err)
	}
	if !strings.Contains(verOut, "macdisk "+Version) {
		t.Fatalf("unexpected version output: %q", verOut)
	}

	// scan --json
	scanOut, err := runCLICommand(t, deps, "scan", work, "--json")
	if err != nil {
		t.Fatalf("scan --json failed: %v", err)
	}
	var scanRep scanJSONReport
	if err := json.Unmarshal([]byte(scanOut), &scanRep); err != nil {
		t.Fatalf("invalid scan JSON: %v", err)
	}
	if scanRep.TotalFiles != 2 {
		t.Fatalf("TotalFiles = %d, want 2", scanRep.TotalFiles)
	}

	// large --json
	largeOut, err := runCLICommand(t, deps, "large", work, "--min-size", "8KB", "--apparent", "--json")
	if err != nil {
		t.Fatalf("large --json failed: %v", err)
	}
	var largeRep largeJSONReport
	if err := json.Unmarshal([]byte(largeOut), &largeRep); err != nil {
		t.Fatalf("invalid large JSON: %v", err)
	}
	if len(largeRep.Entries) != 2 {
		t.Fatalf("large entries = %d, want 2", len(largeRep.Entries))
	}

	// dupes --json
	dupesOut, err := runCLICommand(t, deps, "dupes", work, "--min-size", "1KB", "--json")
	if err != nil {
		t.Fatalf("dupes --json failed: %v", err)
	}
	var dupesRep dupes.Result
	if err := json.Unmarshal([]byte(dupesOut), &dupesRep); err != nil {
		t.Fatalf("invalid dupes JSON: %v", err)
	}
	if len(dupesRep.Groups) != 1 {
		t.Fatalf("dupes groups = %d, want 1", len(dupesRep.Groups))
	}

	// trash --dry-run does not remove file
	if _, err := runCLICommand(t, deps, "trash", f1, "--dry-run"); err != nil {
		t.Fatalf("trash --dry-run failed: %v", err)
	}
	if _, err := os.Stat(f1); err != nil {
		t.Fatalf("dry-run deleted file: %v", err)
	}

	// trash protected path must fail
	if _, err := runCLICommand(t, deps, "trash", "/", "--dry-run"); err == nil {
		t.Fatalf("expected protected path / to fail")
	}

	// trash --yes moves to Trash via backend
	if _, err := runCLICommand(t, deps, "trash", f1, "--yes"); err != nil {
		t.Fatalf("trash --yes failed: %v", err)
	}
	if len(backend.trashed) != 1 {
		t.Fatalf("backend.trashed = %d, want 1", len(backend.trashed))
	}
}

func TestCLICachesAndAppsFixtures(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	appDir := filepath.Join(root, "Applications")

	hbDir := filepath.Join(home, "Library", "Caches", "Homebrew")
	if err := os.MkdirAll(hbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hbDir, "pkg.tar.gz"), make([]byte, 8192), 0o644); err != nil {
		t.Fatal(err)
	}

	demoBundle := filepath.Join(appDir, "Sample.app")
	writeTestPlist(t, filepath.Join(demoBundle, "Contents", "Info.plist"), apps.BundleMeta{
		BundleID:     "com.example.Sample",
		Name:         "Sample",
		ShortVersion: "1.0",
	})
	if err := os.WriteFile(filepath.Join(demoBundle, "Contents", "bin"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	prefPath := filepath.Join(home, "Library", "Preferences", "com.example.Sample.plist")
	if err := os.MkdirAll(filepath.Dir(prefPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefPath, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	backend := &cliMockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")
	appCfg := apps.Config{HomeDir: home, AppDirs: []string{appDir}}
	deps := AppDeps{HomeDir: home, Deleter: deleter, AppConfig: &appCfg}

	// caches --json
	cachesOut, err := runCLICommand(t, deps, "caches", "--json")
	if err != nil {
		t.Fatalf("caches --json failed: %v", err)
	}
	var cList cachesListJSON
	if err := json.Unmarshal([]byte(cachesOut), &cList); err != nil {
		t.Fatalf("invalid caches JSON: %v", err)
	}
	if cList.TotalReclaimable == 0 {
		t.Fatalf("expected non-zero TotalReclaimable")
	}

	// caches clean --safe --dry-run --json
	cleanDryOut, err := runCLICommand(t, deps, "caches", "clean", "--safe", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("caches clean --dry-run failed: %v", err)
	}
	var dryRep caches.CleanReport
	if err := json.Unmarshal([]byte(cleanDryOut), &dryRep); err != nil {
		t.Fatalf("invalid clean report JSON: %v", err)
	}
	if len(backend.trashed) != 0 {
		t.Fatalf("dry-run invoked trash backend")
	}

	// caches clean --target homebrew --yes
	if _, err := runCLICommand(t, deps, "caches", "clean", "--target", "homebrew", "--yes"); err != nil {
		t.Fatalf("caches clean --yes failed: %v", err)
	}
	if len(backend.trashed) != 1 {
		t.Fatalf("expected 1 trashed cache entry, got %d", len(backend.trashed))
	}

	// apps inspect
	inspectOut, err := runCLICommand(t, deps, "apps", "inspect", "com.example.Sample", "--json")
	if err != nil {
		t.Fatalf("apps inspect failed: %v", err)
	}
	var appInfo apps.AppInfo
	if err := json.Unmarshal([]byte(inspectOut), &appInfo); err != nil {
		t.Fatalf("invalid apps inspect JSON: %v", err)
	}
	if len(appInfo.Artifacts) != 1 {
		t.Fatalf("Sample artifacts = %d, want 1", len(appInfo.Artifacts))
	}

	// apps remove --data-only --yes
	if _, err := runCLICommand(t, deps, "apps", "remove", "Sample", "--data-only", "--yes"); err != nil {
		t.Fatalf("apps remove --data-only failed: %v", err)
	}
	if _, err := os.Stat(demoBundle); err != nil {
		t.Fatalf("Sample.app should remain with --data-only: %v", err)
	}
	if _, err := os.Stat(prefPath); !os.IsNotExist(err) {
		t.Fatalf("preference plist still exists after apps remove --data-only")
	}
}
