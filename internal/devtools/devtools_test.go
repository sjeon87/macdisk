package devtools

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeon/macdisk/internal/caches"
)

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func testResolver(home, binDir string) Resolver {
	return Resolver{
		HomeDir:   home,
		PathEnv:   binDir + string(os.PathListSeparator) + "/bin",
		ExtraDirs: []string{},
	}
}

func findStatus(t *testing.T, statuses []Status, id string) Status {
	t.Helper()
	for _, st := range statuses {
		if st.ID == id {
			return st
		}
	}
	t.Fatalf("command %q not in catalog", id)
	return Status{}
}

func commandByID(t *testing.T, id string) Command {
	t.Helper()
	for _, c := range DefaultCatalog() {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("command %q not in catalog", id)
	return Command{}
}

func TestCatalogIntegrity(t *testing.T) {
	targetIDs := make(map[string]bool)
	for _, tgt := range caches.DefaultCatalog("/Users/test") {
		targetIDs[tgt.ID] = true
	}
	seen := make(map[string]bool)
	for _, c := range DefaultCatalog() {
		if c.ID == "" || c.Tool == "" || c.Name == "" || c.Description == "" {
			t.Fatalf("command has empty fields: %+v", c)
		}
		if seen[c.ID] {
			t.Fatalf("duplicate command ID %q", c.ID)
		}
		seen[c.ID] = true
		if len(c.Binaries) == 0 || len(c.Args) == 0 {
			t.Fatalf("command %q has no binary or args", c.ID)
		}
		if c.Kind != KindOptimize && c.Kind != KindPurge {
			t.Fatalf("command %q has unknown kind %q", c.ID, c.Kind)
		}
		if c.Safety != caches.SafetySafe && c.Safety != caches.SafetyCaution {
			t.Fatalf("command %q has unsupported safety %q", c.ID, c.Safety)
		}
		for _, id := range c.CacheTargetIDs {
			if !targetIDs[id] {
				t.Fatalf("command %q links unknown cache target %q", c.ID, id)
			}
		}
	}
}

func TestResolveBinariesRequiresAndDetectPaths(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	writeScript(t, bin, "brew", "exit 0")
	writeScript(t, bin, "pip", "exit 0") // pip3 is absent, so the resolver must use the fallback.
	writeScript(t, bin, "cargo", "exit 0")
	writeScript(t, bin, "xcrun", "exit 0")
	// A file without the execute bit must not count as installed.
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := testResolver(home, bin)
	statuses := Resolve(DefaultCatalog(), r)

	brew := findStatus(t, statuses, "brew-cleanup")
	if !brew.Installed || brew.Path != filepath.Join(bin, "brew") {
		t.Fatalf("brew-cleanup status = %+v", brew)
	}
	if got := brew.ResolvedCommandLine(); got != "brew cleanup" {
		t.Fatalf("ResolvedCommandLine = %q", got)
	}
	pip := findStatus(t, statuses, "pip-cache-purge")
	if !pip.Installed || filepath.Base(pip.Path) != "pip" || pip.ResolvedCommandLine() != "pip cache purge" {
		t.Fatalf("pip fallback not used: %+v", pip)
	}
	if npm := findStatus(t, statuses, "npm-cache-verify"); npm.Installed || npm.Missing != "npm" {
		t.Fatalf("non-executable npm counted as installed: %+v", npm)
	}
	if cc := findStatus(t, statuses, "cargo-cache-autoclean"); cc.Installed || cc.Missing != "cargo-cache" {
		t.Fatalf("cargo-cache plugin requirement ignored: %+v", cc)
	}
	if sim := findStatus(t, statuses, "simctl-delete-unavailable"); sim.Installed {
		t.Fatalf("simctl command must need CoreSimulator devices folder: %+v", sim)
	}

	if err := os.MkdirAll(filepath.Join(home, "Library", "Developer", "CoreSimulator", "Devices"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, bin, "cargo-cache", "exit 0")
	statuses = Resolve(DefaultCatalog(), r)
	if sim := findStatus(t, statuses, "simctl-delete-unavailable"); !sim.Installed {
		t.Fatalf("simctl command not detected: %+v", sim)
	}
	if cc := findStatus(t, statuses, "cargo-cache-autoclean"); !cc.Installed {
		t.Fatalf("cargo-cache command not detected: %+v", cc)
	}
}

func TestRunMeasuresLinkedCacheAndStreamsOutput(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	uvCache := filepath.Join(home, ".cache", "uv")
	if err := os.MkdirAll(filepath.Join(uvCache, "wheels"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uvCache, "wheels", "big.whl"), make([]byte, 256*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	// The fake uv removes its cache like "uv cache clean" and reports the arguments.
	writeScript(t, bin, "uv", `echo "uv args: $*"
rm -rf "$HOME/.cache/uv/wheels"
echo "Removed cache"`)
	t.Setenv("HOME", home)

	r := testResolver(home, bin)
	statuses := Resolve(DefaultCatalog(), r)
	chosen, err := Select(statuses, Selection{IDs: []string{"uv-cache-clean"}})
	if err != nil {
		t.Fatal(err)
	}

	var live bytes.Buffer
	report, err := Run(context.Background(), chosen, RunOptions{
		HomeDir:  home,
		Resolver: r,
		Measure:  true,
		Output:   &live,
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if report.Failed != 0 || len(report.Results) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	res := report.Results[0]
	if !res.Measured || res.FreedBytes < 256*1024 || res.BytesAfter != 0 {
		t.Fatalf("cache measurement wrong: %+v", res)
	}
	if report.FreedBytes != res.FreedBytes {
		t.Fatalf("report.FreedBytes = %d, want %d", report.FreedBytes, res.FreedBytes)
	}
	if !strings.Contains(res.Output, "uv args: cache clean") || LastLine(res.Output) != "Removed cache" {
		t.Fatalf("output not captured: %q", res.Output)
	}
	if !strings.Contains(live.String(), "$ uv cache clean") || !strings.Contains(live.String(), "Removed cache") {
		t.Fatalf("live output not streamed: %q", live.String())
	}
}

func TestRunContinuesAfterFailureAndDryRunDoesNotExecute(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	marker := filepath.Join(root, "ran")
	writeScript(t, bin, "brew", `echo "Error: something broke" >&2
exit 3`)
	writeScript(t, bin, "go", `echo "$*" >> "`+marker+`"`)

	r := testResolver(home, bin)
	statuses := Resolve(DefaultCatalog(), r)
	chosen, err := Select(statuses, Selection{IDs: []string{"brew-cleanup", "go-clean-testcache"}})
	if err != nil {
		t.Fatal(err)
	}

	dry, err := Run(context.Background(), chosen, RunOptions{HomeDir: home, Resolver: r, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.Results) != 2 || dry.Failed != 0 || !dry.Results[0].DryRun {
		t.Fatalf("unexpected dry-run report: %+v", dry)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("dry run started a command")
	}

	report, err := Run(context.Background(), chosen, RunOptions{HomeDir: home, Resolver: r})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 2 || report.Failed != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if r0 := report.Results[0]; r0.ExitCode != 3 || !strings.Contains(r0.Error, "exit status 3: Error: something broke") {
		t.Fatalf("failure not reported: %+v", r0)
	}
	data, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(data)) != "clean -testcache" {
		t.Fatalf("second command did not run after failure: %q, %v", data, err)
	}
}

func TestRunTimeoutAndMissingTool(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	writeScript(t, bin, "deno", "exec sleep 5")

	r := testResolver(home, bin)
	statuses := Resolve(DefaultCatalog(), r)
	deno := findStatus(t, statuses, "deno-clean")
	yarn := findStatus(t, statuses, "yarn-cache-clean")

	start := time.Now()
	report, err := Run(context.Background(), []Status{deno, yarn}, RunOptions{
		HomeDir:  home,
		Resolver: r,
		Timeout:  200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("timeout did not stop the command")
	}
	if report.Failed != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if !strings.Contains(report.Results[0].Error, "timed out") {
		t.Fatalf("timeout error = %q", report.Results[0].Error)
	}
	if !strings.Contains(report.Results[1].Error, "yarn is not installed") {
		t.Fatalf("missing tool error = %q", report.Results[1].Error)
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	writeScript(t, bin, "deno", "exec sleep 5")
	r := testResolver(home, bin)
	deno := findStatus(t, Resolve(DefaultCatalog(), r), "deno-clean")

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	report, err := Run(ctx, []Status{deno, deno}, RunOptions{HomeDir: home, Resolver: r})
	if err == nil {
		t.Fatalf("Run must return the context error after cancel")
	}
	if len(report.Results) != 1 {
		t.Fatalf("Run continued after cancel: %+v", report)
	}
}

func TestSelectUnionAndErrors(t *testing.T) {
	statuses := []Status{
		{Command: Command{ID: "opt-safe", Kind: KindOptimize, Safety: caches.SafetySafe}, Installed: true},
		{Command: Command{ID: "purge-safe", Kind: KindPurge, Safety: caches.SafetySafe}, Installed: true},
		{Command: Command{ID: "purge-caution", Kind: KindPurge, Safety: caches.SafetyCaution}, Installed: true},
		{Command: Command{ID: "opt-missing", Kind: KindOptimize, Safety: caches.SafetySafe, Binaries: []string{"nope"}}, Missing: "nope"},
	}
	ids := func(sts []Status) string {
		var out []string
		for _, s := range sts {
			out = append(out, s.ID)
		}
		return strings.Join(out, ",")
	}

	cases := []struct {
		sel  Selection
		want string
	}{
		{Selection{Optimize: true}, "opt-safe"},
		{Selection{Safe: true}, "opt-safe,purge-safe"},
		{Selection{All: true}, "opt-safe,purge-safe,purge-caution"},
		{Selection{Optimize: true, IDs: []string{"purge-caution"}}, "opt-safe,purge-caution"},
	}
	for _, tc := range cases {
		got, err := Select(statuses, tc.sel)
		if err != nil {
			t.Fatalf("Select(%+v) error: %v", tc.sel, err)
		}
		if ids(got) != tc.want {
			t.Fatalf("Select(%+v) = %s, want %s", tc.sel, ids(got), tc.want)
		}
	}
	if _, err := Select(statuses, Selection{IDs: []string{"unknown"}}); err == nil {
		t.Fatalf("unknown ID must fail")
	}
	if _, err := Select(statuses, Selection{IDs: []string{"opt-missing"}}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("missing tool ID must fail with tool name, got %v", err)
	}
	if !(Selection{}).Empty() || (Selection{Safe: true}).Empty() {
		t.Fatalf("Selection.Empty is wrong")
	}
}

func TestForCacheTargetAndCommandLine(t *testing.T) {
	statuses := Resolve(DefaultCatalog(), Resolver{PathEnv: "/nonexistent", ExtraDirs: []string{}})
	idx := ForCacheTarget(statuses, "homebrew")
	if len(idx) != 2 || statuses[idx[0]].ID != "brew-cleanup" || statuses[idx[1]].ID != "brew-cleanup-all" {
		t.Fatalf("ForCacheTarget(homebrew) = %v", idx)
	}
	if got := commandByID(t, "pnpm-store-prune").CommandLine(); got != "pnpm store prune" {
		t.Fatalf("CommandLine = %q", got)
	}
	if got := statuses[idx[0]].ResolvedCommandLine(); got != "brew cleanup" {
		t.Fatalf("unresolved command line = %q", got)
	}
}

type mockDevActiveChecker struct {
	procs map[string]bool
}

func (m mockDevActiveChecker) ActiveProcess(names []string) (string, bool) {
	for _, n := range names {
		if m.procs[n] {
			return n, true
		}
	}
	return "", false
}

func (mockDevActiveChecker) ActiveBrowserLock(string) (bool, string) {
	return false, ""
}

func TestRunSkipsActiveToolUnlessAllowed(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	marker := filepath.Join(root, "calls.log")
	writeScript(t, bin, "pnpm", `echo "pnpm $*" >> "`+marker+`"`)
	writeScript(t, bin, "go", `echo "go $*" >> "`+marker+`"`)

	r := testResolver(home, bin)
	statuses := Resolve(DefaultCatalog(), r)
	chosen, err := Select(statuses, Selection{IDs: []string{"pnpm-store-prune", "go-clean-testcache"}})
	if err != nil {
		t.Fatal(err)
	}

	checker := mockDevActiveChecker{procs: map[string]bool{"pnpm": true}}
	rep, err := Run(context.Background(), chosen, RunOptions{
		HomeDir:     home,
		Resolver:    r,
		ActiveCheck: checker,
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if rep.Skipped != 1 || rep.Failed != 0 || !rep.Results[0].Skipped || rep.Results[0].SkipReason == "" {
		t.Fatalf("unexpected skip report: %+v", rep)
	}
	data, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(data)) != "go clean -testcache" {
		t.Fatalf("unexpected executed commands: %q, %v", data, err)
	}

	rep2, err := Run(context.Background(), chosen[:1], RunOptions{
		HomeDir:     home,
		Resolver:    r,
		ActiveCheck: checker,
		AllowActive: true,
	})
	if err != nil || rep2.Skipped != 0 || rep2.Failed != 0 {
		t.Fatalf("AllowActive run failed: rep=%+v err=%v", rep2, err)
	}
}
