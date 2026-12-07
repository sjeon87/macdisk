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
	"github.com/jeon/macdisk/internal/installers"
	"github.com/jeon/macdisk/internal/models"
	"github.com/jeon/macdisk/internal/projects"
	"github.com/jeon/macdisk/internal/snapshots"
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
	deps := AppDeps{HomeDir: home, Deleter: deleter, AppConfig: &appCfg, ActiveCheck: fsutil.NoopActiveChecker{}}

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
	deps := AppDeps{HomeDir: home, Deleter: deleter, AppConfig: &appCfg, ActiveCheck: fsutil.NoopActiveChecker{}}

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
	deps := AppDeps{HomeDir: home, Deleter: deleter, AppConfig: &appCfg, ActiveCheck: fsutil.NoopActiveChecker{}}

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
		ActiveCheck: fsutil.NoopActiveChecker{},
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

type cliMockActiveChecker struct {
	procs map[string]bool
	locks map[string]string
}

func (m cliMockActiveChecker) ActiveProcess(names []string) (string, bool) {
	for _, n := range names {
		if m.procs[n] {
			return n, true
		}
	}
	return "", false
}

func (m cliMockActiveChecker) ActiveBrowserLock(dir string) (bool, string) {
	if r, ok := m.locks[dir]; ok {
		return true, r
	}
	return false, ""
}

func TestCLICachesActiveGuardsAndAllowActive(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	hbDir := filepath.Join(home, "Library", "Caches", "Homebrew")
	chromeCache := filepath.Join(home, "Library", "Caches", "Google")
	chromeSupport := filepath.Join(home, "Library", "Application Support", "Google", "Chrome")
	idleCache := filepath.Join(home, "Library", "Caches", "com.example.Idle")
	for _, d := range []string{hbDir, chromeCache, chromeSupport, idleCache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		filepath.Join(hbDir, "pkg.tgz"),
		filepath.Join(chromeCache, "cache.bin"),
		filepath.Join(idleCache, "idle.bin"),
	} {
		if err := os.WriteFile(f, make([]byte, 8192), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	checker := cliMockActiveChecker{
		procs: map[string]bool{"brew": true},
		locks: map[string]string{chromeSupport: "browser process 88 is active"},
	}
	backend := &cliMockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")
	deps := AppDeps{HomeDir: home, Deleter: deleter, ActiveCheck: checker}

	out, err := runCLICommand(t, deps, "caches", "clean", "--all", "--yes", "--json")
	if err != nil {
		t.Fatalf("caches clean failed: %v", err)
	}
	var rep caches.CleanReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid clean JSON: %v", err)
	}
	if rep.Skipped != 2 || rep.Failed != 0 {
		t.Fatalf("expected Skipped=2, Failed=0, got %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(hbDir, "pkg.tgz")); err != nil {
		t.Fatalf("active homebrew cache was deleted")
	}
	if _, err := os.Stat(chromeCache); err != nil {
		t.Fatalf("active chrome cache was deleted")
	}
	if _, err := os.Stat(idleCache); !os.IsNotExist(err) {
		t.Fatalf("idle cache was not cleaned")
	}

	outAllow, err := runCLICommand(t, deps, "caches", "clean", "--target", "homebrew", "--allow-active", "--yes", "--json")
	if err != nil {
		t.Fatalf("caches clean --allow-active failed: %v", err)
	}
	var repAllow caches.CleanReport
	if err := json.Unmarshal([]byte(outAllow), &repAllow); err != nil {
		t.Fatalf("invalid clean --allow-active JSON: %v", err)
	}
	if repAllow.Skipped != 0 || repAllow.Failed != 0 {
		t.Fatalf("expected Skipped=0 with --allow-active, got %+v", repAllow)
	}
	if _, err := os.Stat(filepath.Join(hbDir, "pkg.tgz")); !os.IsNotExist(err) {
		t.Fatalf("homebrew cache not cleaned under --allow-active")
	}
}

type cliMockSnapshotRunner struct {
	listOut string
	thinOut string
}

func (m cliMockSnapshotRunner) ListLocalSnapshots(context.Context, string) (string, error) {
	return m.listOut, nil
}

func (m cliMockSnapshotRunner) ThinLocalSnapshots(context.Context, string, uint64, int) (string, error) {
	return m.thinOut, nil
}

func (cliMockSnapshotRunner) PurgeableSpace(context.Context, string) (uint64, error) {
	return 2 << 30, nil
}

func TestCLINewReclaimersFixtures(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	oldTime := time.Now().Add(-30 * 24 * time.Hour)

	// 1. Projects fixture.
	projRoot := filepath.Join(home, "Projects", "demo-web")
	nmFile := filepath.Join(projRoot, "node_modules", "pkg", "index.js")
	pkgJSON := filepath.Join(projRoot, "package.json")
	for _, p := range []string{pkgJSON, nmFile} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 8192), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, oldTime, oldTime)
	}
	_ = os.Chtimes(filepath.Join(projRoot, "node_modules"), oldTime, oldTime)
	_ = os.Chtimes(projRoot, oldTime, oldTime)

	// 2. Installers fixture.
	dmgPath := filepath.Join(home, "Downloads", "SampleInstaller.dmg")
	if err := os.MkdirAll(filepath.Dir(dmgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dmgPath, make([]byte, 16384), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(dmgPath, oldTime, oldTime)

	// 3. Models fixture (Hugging Face).
	hfWeight := filepath.Join(home, ".cache", "huggingface", "hub", "models--demo--tiny", "model.bin")
	if err := os.MkdirAll(filepath.Dir(hfWeight), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hfWeight, make([]byte, 16384), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(hfWeight, oldTime, oldTime)

	backend := &cliMockBackend{}
	deps := AppDeps{
		HomeDir:     home,
		Deleter:     fsutil.NewSafeDeleter(backend, home, ""),
		ActiveCheck: fsutil.NoopActiveChecker{},
		SnapshotRunner: cliMockSnapshotRunner{
			listOut: "Snapshots for disk /:\ncom.apple.TimeMachine.2026-12-01-100000.local\n",
			thinOut: "Thinned local snapshots:\ncom.apple.TimeMachine.2026-12-01-100000.local\n",
		},
	}

	// projects --list-profiles --json
	profOut, err := runCLICommand(t, deps, "projects", "--list-profiles", "--json")
	if err != nil {
		t.Fatalf("projects --list-profiles failed: %v", err)
	}
	var profList []projects.Profile
	if err := json.Unmarshal([]byte(profOut), &profList); err != nil || len(profList) < 15 {
		t.Fatalf("unexpected profiles output: len=%d err=%v", len(profList), err)
	}

	// projects --json and clean --stale --dry-run
	projOut, err := runCLICommand(t, deps, "projects", filepath.Join(home, "Projects"), "--json")
	if err != nil {
		t.Fatalf("projects --json failed: %v", err)
	}
	var projRes projects.ScanResult
	if err := json.Unmarshal([]byte(projOut), &projRes); err != nil || len(projRes.Items) != 1 {
		t.Fatalf("unexpected projects scan JSON: %+v err=%v", projRes, err)
	}
	projDry, err := runCLICommand(t, deps, "projects", "clean", filepath.Join(home, "Projects"), "--stale", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("projects clean --dry-run failed: %v", err)
	}
	var projClean projects.CleanReport
	if err := json.Unmarshal([]byte(projDry), &projClean); err != nil || len(projClean.Results) != 1 || len(backend.trashed) != 0 {
		t.Fatalf("unexpected projects clean dry-run: %+v err=%v", projClean, err)
	}

	// installers --json and clean --all --dry-run
	instOut, err := runCLICommand(t, deps, "installers", filepath.Join(home, "Downloads"), "--json")
	if err != nil {
		t.Fatalf("installers --json failed: %v", err)
	}
	var instRes installers.ScanResult
	if err := json.Unmarshal([]byte(instOut), &instRes); err != nil || len(instRes.Items) != 1 {
		t.Fatalf("unexpected installers JSON: %+v err=%v", instRes, err)
	}
	instDry, err := runCLICommand(t, deps, "installers", "clean", filepath.Join(home, "Downloads"), "--all", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("installers clean --dry-run failed: %v", err)
	}
	var instClean installers.CleanReport
	if err := json.Unmarshal([]byte(instDry), &instClean); err != nil || len(instClean.Results) != 1 || len(backend.trashed) != 0 {
		t.Fatalf("unexpected installers clean dry-run: %+v err=%v", instClean, err)
	}

	// models --json and clean --all --dry-run
	modOut, err := runCLICommand(t, deps, "models", "--json")
	if err != nil {
		t.Fatalf("models --json failed: %v", err)
	}
	var modRes models.ScanResult
	if err := json.Unmarshal([]byte(modOut), &modRes); err != nil || len(modRes.Items) != 1 {
		t.Fatalf("unexpected models JSON: %+v err=%v", modRes, err)
	}
	modDry, err := runCLICommand(t, deps, "models", "clean", "--all", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("models clean --dry-run failed: %v", err)
	}
	var modClean models.CleanReport
	if err := json.Unmarshal([]byte(modDry), &modClean); err != nil || len(modClean.Results) != 1 || len(backend.trashed) != 0 {
		t.Fatalf("unexpected models clean dry-run: %+v err=%v", modClean, err)
	}

	// snapshots --json and thin --dry-run --json
	snapOut, err := runCLICommand(t, deps, "snapshots", "--mount", root, "--json")
	if err != nil {
		t.Fatalf("snapshots --json failed: %v", err)
	}
	var snapRes snapshots.ScanResult
	if err := json.Unmarshal([]byte(snapOut), &snapRes); err != nil || snapRes.TimeMachineCount != 1 {
		t.Fatalf("unexpected snapshots JSON: %+v err=%v", snapRes, err)
	}
	thinOut, err := runCLICommand(t, deps, "snapshots", "thin", "--mount", root, "--bytes", "2GB", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("snapshots thin --dry-run failed: %v", err)
	}
	var thinRep snapshots.ThinReport
	if err := json.Unmarshal([]byte(thinOut), &thinRep); err != nil || !thinRep.DryRun || thinRep.RequestedBytes != 2*1000*1000*1000 {
		t.Fatalf("unexpected snapshots thin dry-run: %+v err=%v", thinRep, err)
	}
}

func TestCLIAppsSharedSystemPathsMultiAndActive(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	appDir := filepath.Join(root, "Applications")
	sysLib := filepath.Join(root, "SystemLibrary")

	writeBundle := func(name, id, exe string) string {
		b := filepath.Join(appDir, name+".app")
		writeTestPlist(t, filepath.Join(b, "Contents", "Info.plist"), apps.BundleMeta{
			BundleID:   id,
			Name:       name,
			Executable: exe,
		})
		if err := os.WriteFile(filepath.Join(b, "Contents", "bin"), make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
		return b
	}

	appABundle := writeBundle("AppA", "com.suite.AppA", "AppA")
	appBBundle := writeBundle("AppB", "com.suite.AppB", "AppB")
	appCBundle := writeBundle("AppC", "com.other.AppC", "AppC")

	writeData := func(p string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	appAPref := filepath.Join(home, "Library", "Preferences", "com.suite.AppA.plist")
	appBPref := filepath.Join(home, "Library", "Preferences", "com.suite.AppB.plist")
	appCPref := filepath.Join(home, "Library", "Preferences", "com.other.AppC.plist")
	sharedGroup := filepath.Join(home, "Library", "Group Containers", "group.com.suite")
	sysDaemon := filepath.Join(sysLib, "LaunchDaemons", "com.suite.AppA.plist")

	writeData(appAPref)
	writeData(appBPref)
	writeData(appCPref)
	writeData(filepath.Join(sharedGroup, "shared.db"))
	writeData(sysDaemon)

	checker := cliMockActiveChecker{
		procs: map[string]bool{"AppC": true},
	}
	backend := &cliMockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")
	appCfg := apps.Config{
		HomeDir:          home,
		AppDirs:          []string{appDir},
		SystemLibraryDir: sysLib,
		AppGroupsReader: func(_ context.Context, bundlePath string) ([]string, error) {
			if bundlePath == appABundle || bundlePath == appBBundle {
				return []string{"group.com.suite"}, nil
			}
			return nil, nil
		},
	}
	deps := AppDeps{
		HomeDir:     home,
		Deleter:     deleter,
		AppConfig:   &appCfg,
		ActiveCheck: checker,
	}

	// apps inspect with trailing slash on bundle path.
	inspectOut, err := runCLICommand(t, deps, "apps", "inspect", appABundle+"/", "--json")
	if err != nil {
		t.Fatalf("apps inspect path failed: %v", err)
	}
	var appAInfo apps.AppInfo
	if err := json.Unmarshal([]byte(inspectOut), &appAInfo); err != nil {
		t.Fatalf("invalid inspect JSON: %v", err)
	}
	if len(appAInfo.SharedArtifacts) != 1 || appAInfo.SharedArtifacts[0].Path != sharedGroup {
		t.Fatalf("AppA SharedArtifacts = %+v, want %s", appAInfo.SharedArtifacts, sharedGroup)
	}
	if len(appAInfo.SystemArtifacts) != 1 || appAInfo.SystemArtifacts[0].Path != sysDaemon {
		t.Fatalf("AppA SystemArtifacts = %+v, want %s", appAInfo.SystemArtifacts, sysDaemon)
	}

	// Sole active target fails without --allow-active.
	if _, err := runCLICommand(t, deps, "apps", "remove", "AppC", "--yes"); err == nil {
		t.Fatalf("expected active AppC remove to fail without --allow-active")
	}
	if _, err := os.Stat(appCBundle); err != nil {
		t.Fatalf("AppC bundle should remain when remove fails: %v", err)
	}

	// Multi-app remove skips active AppC while removing AppA (by name) and AppB (by path).
	multiOut, err := runCLICommand(t, deps, "apps", "remove", "AppA", appBBundle+"/", appCBundle, "--yes")
	if err != nil {
		t.Fatalf("multi apps remove failed: %v", err)
	}
	if !strings.Contains(multiOut, "Skipped active app(s)") || !strings.Contains(multiOut, "skipped active: 1") {
		t.Fatalf("expected skipped active summary in output, got: %q", multiOut)
	}
	for _, removed := range []string{appABundle, appAPref, appBBundle, appBPref} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, stat err=%v", removed, err)
		}
	}
	for _, kept := range []string{sharedGroup, sysDaemon, appCBundle, appCPref} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s to stay untouched, stat err=%v", kept, err)
		}
	}

	// Active app succeeds with --allow-active.
	if _, err := runCLICommand(t, deps, "apps", "remove", "AppC", "--allow-active", "--yes"); err != nil {
		t.Fatalf("apps remove --allow-active failed: %v", err)
	}
	if _, err := os.Stat(appCBundle); !os.IsNotExist(err) {
		t.Fatalf("expected AppC bundle to be removed with --allow-active")
	}
	if _, err := os.Stat(appCPref); !os.IsNotExist(err) {
		t.Fatalf("expected AppC pref to be removed with --allow-active")
	}
}
