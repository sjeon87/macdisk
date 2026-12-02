package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"howett.net/plist"

	"github.com/jeon/macdisk/internal/agents"
	"github.com/jeon/macdisk/internal/apps"
	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/devtools"
	"github.com/jeon/macdisk/internal/dupes"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/support"
)

type cliMockBackend struct {
	trashed   []string
	permanent []string
	trashErr  error
}

func (m *cliMockBackend) Trash(_ context.Context, path string) error {
	if m.trashErr != nil {
		return m.trashErr
	}
	m.trashed = append(m.trashed, path)
	return os.RemoveAll(path)
}

func (m *cliMockBackend) PermanentDelete(_ context.Context, path string) error {
	m.permanent = append(m.permanent, path)
	return os.RemoveAll(path)
}

func runCLICommand(t *testing.T, deps AppDeps, args ...string) (string, error) {
	t.Helper()
	stdout, _, err := runCLICommandWithStderr(t, deps, args...)
	return stdout, err
}

func runCLICommandWithStderr(t *testing.T, deps AppDeps, args ...string) (string, string, error) {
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
	return stdout.String(), stderr.String(), err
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

func TestCLIAgentsFixtures(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	oldTime := time.Now().Add(-48 * time.Hour)

	codexArch := filepath.Join(home, ".codex", "archived_sessions", "rollout-1.jsonl")
	codexCache := filepath.Join(home, ".codex", "cache", "tmp.bin")
	codexDB := filepath.Join(home, ".codex", "thread_history_1.sqlite")
	for _, tc := range []struct {
		path string
		size int
	}{
		{codexArch, 8192},
		{codexCache, 16384},
		{codexDB, 32768},
	} {
		if err := os.MkdirAll(filepath.Dir(tc.path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tc.path, make([]byte, tc.size), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(tc.path, oldTime, oldTime)
	}

	backend := &cliMockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")
	appCfg := apps.Config{HomeDir: home}
	deps := AppDeps{HomeDir: home, Deleter: deleter, AppConfig: &appCfg}

	// agents --json
	out, err := runCLICommand(t, deps, "agents", "--json")
	if err != nil {
		t.Fatalf("agents --json failed: %v", err)
	}
	var scanRes agents.ScanResult
	if err := json.Unmarshal([]byte(out), &scanRes); err != nil {
		t.Fatalf("invalid agents JSON: %v", err)
	}
	if len(scanRes.Agents) != 1 || scanRes.Agents[0].ID != "codex" {
		t.Fatalf("unexpected agents scan result: %+v", scanRes)
	}
	if scanRes.TotalProtected == 0 {
		t.Fatalf("expected non-zero TotalProtected")
	}

	// agents --agent codex --json
	detailOut, err := runCLICommand(t, deps, "agents", "--agent", "codex", "--json")
	if err != nil {
		t.Fatalf("agents --agent codex --json failed: %v", err)
	}
	var agSum agents.AgentSummary
	if err := json.Unmarshal([]byte(detailOut), &agSum); err != nil {
		t.Fatalf("invalid agent summary JSON: %v", err)
	}
	if len(agSum.Items) != 2 {
		t.Fatalf("expected 2 cleanable codex items, got %d", len(agSum.Items))
	}

	// agents clean --safe --dry-run --json
	dryOut, err := runCLICommand(t, deps, "agents", "clean", "--safe", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("agents clean --safe --dry-run failed: %v", err)
	}
	var dryRep agents.CleanReport
	if err := json.Unmarshal([]byte(dryOut), &dryRep); err != nil {
		t.Fatalf("invalid clean report JSON: %v", err)
	}
	if len(backend.trashed) != 0 || len(dryRep.Results) != 2 {
		t.Fatalf("unexpected dry-run clean result: trashed=%d results=%d", len(backend.trashed), len(dryRep.Results))
	}
	if _, err := os.Stat(codexDB); err != nil {
		t.Fatalf("protected sqlite missing: %v", err)
	}
}

func newSupportTestDeps(home string, appDirs []string, backend *cliMockBackend, devResolver *devtools.Resolver, now time.Time) AppDeps {
	isTTY := true
	appCfg := apps.Config{HomeDir: home, AppDirs: appDirs}
	return AppDeps{
		HomeDir:     home,
		Deleter:     fsutil.NewSafeDeleter(backend, home, ""),
		AppConfig:   &appCfg,
		DevResolver: devResolver,
		SupportOpts: &support.Options{
			HomeDir:       home,
			MinFreedBytes: 1024,
			Now:           func() time.Time { return now },
			Getenv:        func(string) string { return "" },
			IsTTY:         &isTTY,
		},
	}
}

func assertSupportNotice(t *testing.T, label, stdout, stderr string) {
	t.Helper()
	if strings.Contains(stdout, support.URL) {
		t.Fatalf("%s leaked support URL into stdout: %q", label, stdout)
	}
	if !strings.Contains(stderr, support.URL) || !strings.Contains(stderr, support.DisableEnv+"=1") {
		t.Fatalf("%s missing support notice on stderr: %q", label, stderr)
	}
}

func TestCLISupportNoticeOnStderr(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	// 1-5: trash dry-run, json, failure, success, and cooldown.
	root := t.TempDir()
	home := filepath.Join(root, "home")
	work := filepath.Join(home, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("A"), 8192)
	f1 := filepath.Join(work, "one.bin")
	f2 := filepath.Join(work, "two.bin")
	f3 := filepath.Join(work, "three.bin")
	for _, p := range []string{f1, f2, f3} {
		if err := os.WriteFile(p, payload, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	backend := &cliMockBackend{}
	deps := newSupportTestDeps(home, []string{filepath.Join(root, "Applications")}, backend, nil, now)

	// 1. trash --dry-run does not print to stderr or create support.json.
	_, stderr, err := runCLICommandWithStderr(t, deps, "trash", f1, "--dry-run")
	if err != nil {
		t.Fatalf("trash --dry-run failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("trash --dry-run printed stderr: %q", stderr)
	}
	if _, statErr := os.Stat(support.DefaultStatePath(home)); !os.IsNotExist(statErr) {
		t.Fatalf("trash --dry-run created support.json: %v", statErr)
	}

	// 2. trash --yes --json does not print to stderr and emits valid JSON on stdout.
	stdout, stderr, err := runCLICommandWithStderr(t, deps, "trash", f1, "--yes", "--json")
	if err != nil {
		t.Fatalf("trash --yes --json failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("trash --yes --json printed stderr: %q", stderr)
	}
	var records []fsutil.DeleteRecord
	if err := json.Unmarshal([]byte(stdout), &records); err != nil || len(records) != 1 {
		t.Fatalf("invalid trash --json output: err=%v out=%q", err, stdout)
	}

	// 3. Failed trash --yes returns error and leaves stderr empty.
	backend.trashErr = errors.New("trash failed")
	_, stderr, err = runCLICommandWithStderr(t, deps, "trash", f2, "--yes")
	if err == nil {
		t.Fatalf("expected error from failing trash backend")
	}
	if stderr != "" {
		t.Fatalf("failed trash printed stderr: %q", stderr)
	}
	backend.trashErr = nil

	// 4. Successful trash --yes prints notice on stderr only and creates support.json.
	stdout, stderr, err = runCLICommandWithStderr(t, deps, "trash", f2, "--yes")
	if err != nil {
		t.Fatalf("trash --yes failed: %v", err)
	}
	assertSupportNotice(t, "trash", stdout, stderr)
	if _, err := os.Stat(support.DefaultStatePath(home)); err != nil {
		t.Fatalf("expected support.json after trash: %v", err)
	}

	// 5. Second trash --yes in same HomeDir skips stderr notice due to 30-day cooldown.
	_, stderr, err = runCLICommandWithStderr(t, deps, "trash", f3, "--yes")
	if err != nil {
		t.Fatalf("second trash --yes failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("second trash --yes should respect cooldown, got stderr=%q", stderr)
	}

	// 6a. caches clean --target homebrew --yes in fresh HomeDir.
	homeCaches := filepath.Join(t.TempDir(), "home")
	hbFile := filepath.Join(homeCaches, "Library", "Caches", "Homebrew", "pkg.tar.gz")
	if err := os.MkdirAll(filepath.Dir(hbFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hbFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	depsCaches := newSupportTestDeps(homeCaches, nil, &cliMockBackend{}, nil, now)
	stdout, stderr, err = runCLICommandWithStderr(t, depsCaches, "caches", "clean", "--target", "homebrew", "--yes")
	if err != nil {
		t.Fatalf("caches clean failed: %v", err)
	}
	assertSupportNotice(t, "caches clean", stdout, stderr)

	// 6b. agents clean --safe --yes in fresh HomeDir.
	homeAgents := filepath.Join(t.TempDir(), "home")
	codexCache := filepath.Join(homeAgents, ".codex", "cache", "tmp.bin")
	if err := os.MkdirAll(filepath.Dir(codexCache), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexCache, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	depsAgents := newSupportTestDeps(homeAgents, nil, &cliMockBackend{}, nil, now)
	stdout, stderr, err = runCLICommandWithStderr(t, depsAgents, "agents", "clean", "--safe", "--yes")
	if err != nil {
		t.Fatalf("agents clean failed: %v", err)
	}
	assertSupportNotice(t, "agents clean", stdout, stderr)

	// 6c. apps remove Sample --data-only --yes in fresh HomeDir.
	rootApps := t.TempDir()
	homeApps := filepath.Join(rootApps, "home")
	appDir := filepath.Join(rootApps, "Applications")
	demoBundle := filepath.Join(appDir, "Sample.app")
	writeTestPlist(t, filepath.Join(demoBundle, "Contents", "Info.plist"), apps.BundleMeta{
		BundleID:     "com.example.Sample",
		Name:         "Sample",
		ShortVersion: "1.0",
	})
	if err := os.WriteFile(filepath.Join(demoBundle, "Contents", "bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	prefPath := filepath.Join(homeApps, "Library", "Preferences", "com.example.Sample.plist")
	if err := os.MkdirAll(filepath.Dir(prefPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	depsApps := newSupportTestDeps(homeApps, []string{appDir}, &cliMockBackend{}, nil, now)
	stdout, stderr, err = runCLICommandWithStderr(t, depsApps, "apps", "remove", "Sample", "--data-only", "--yes")
	if err != nil {
		t.Fatalf("apps remove failed: %v", err)
	}
	assertSupportNotice(t, "apps remove", stdout, stderr)

	// 6d. devtools run pnpm-store-prune --yes in fresh HomeDir.
	rootDev := t.TempDir()
	homeDev := filepath.Join(rootDev, "home")
	binDev := filepath.Join(rootDev, "bin")
	pnpmStore := filepath.Join(homeDev, "Library", "pnpm", "store", "v3")
	if err := os.MkdirAll(pnpmStore, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pnpmStore, "pkg.tgz"), bytes.Repeat([]byte("P"), 128*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFakeTool(t, binDev, "pnpm", `rm -rf "`+pnpmStore+`"
echo "Removed 1 package"`)
	resolver := devtools.Resolver{HomeDir: homeDev, PathEnv: binDev + ":/bin", ExtraDirs: []string{}}
	depsDev := newSupportTestDeps(homeDev, nil, &cliMockBackend{}, &resolver, now)
	stdout, stderr, err = runCLICommandWithStderr(t, depsDev, "devtools", "run", "pnpm-store-prune", "--yes")
	if err != nil {
		t.Fatalf("devtools run failed: %v", err)
	}
	assertSupportNotice(t, "devtools run", stdout, stderr)
}
