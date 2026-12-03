package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeon/macdisk/internal/devtools"
	"github.com/jeon/macdisk/internal/fsutil"
)

func writeFakeTool(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestCLIDevtoolsListAndRun(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	marker := filepath.Join(root, "calls.log")
	t.Setenv("HOME", home)

	pnpmStore := filepath.Join(home, "Library", "pnpm", "store", "v3")
	if err := os.MkdirAll(pnpmStore, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pnpmStore, "pkg.tgz"), make([]byte, 128*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFakeTool(t, bin, "pnpm", `echo "pnpm $*" >> "`+marker+`"
rm -rf "$HOME/Library/pnpm/store/v3"
echo "Removed 1 package"`)
	writeFakeTool(t, bin, "brew", `echo "brew $*" >> "`+marker+`"`)
	writeFakeTool(t, bin, "docker", `echo "docker $*" >> "`+marker+`"`)

	resolver := devtools.Resolver{HomeDir: home, PathEnv: bin + ":/bin", ExtraDirs: []string{}}
	deps := AppDeps{HomeDir: home, DevResolver: &resolver, ActiveCheck: fsutil.NoopActiveChecker{}}

	// List as JSON.
	out, err := runCLICommand(t, deps, "devtools", "--json", "--installed")
	if err != nil {
		t.Fatalf("devtools --json failed: %v", err)
	}
	var list devtoolsListJSON
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatalf("invalid devtools JSON: %v", err)
	}
	ids := map[string]bool{}
	for _, st := range list.Commands {
		if !st.Installed {
			t.Fatalf("--installed listed a missing tool: %+v", st)
		}
		ids[st.ID] = true
	}
	for _, want := range []string{"pnpm-store-prune", "brew-cleanup", "brew-cleanup-all", "docker-builder-prune", "docker-system-prune"} {
		if !ids[want] {
			t.Fatalf("installed list missing %q: %v", want, ids)
		}
	}
	if ids["npm-cache-clean"] {
		t.Fatalf("npm must not be listed as installed")
	}

	// Text list shows missing tools too.
	textOut, err := runCLICommand(t, deps, "dev")
	if err != nil {
		t.Fatalf("dev alias failed: %v", err)
	}
	if !strings.Contains(textOut, "npm-cache-clean") || !strings.Contains(textOut, "missing") || !strings.Contains(textOut, "pnpm store prune") {
		t.Fatalf("unexpected text list: %q", textOut)
	}

	// No selection is an error.
	if _, err := runCLICommand(t, deps, "devtools", "run"); err == nil {
		t.Fatalf("run without selection must fail")
	}
	// Missing tool by ID is an error.
	if _, err := runCLICommand(t, deps, "devtools", "run", "npm-cache-clean", "--dry-run"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("missing tool ID must fail, got %v", err)
	}

	// --optimize --dry-run plans only safe optimize commands and starts nothing.
	dryOut, err := runCLICommand(t, deps, "devtools", "run", "--optimize", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("run --optimize --dry-run failed: %v", err)
	}
	var dry devtools.Report
	if err := json.Unmarshal([]byte(dryOut), &dry); err != nil {
		t.Fatalf("invalid dry-run JSON: %v", err)
	}
	planned := map[string]bool{}
	for _, r := range dry.Results {
		planned[r.ID] = true
	}
	if len(planned) != 4 || !planned["brew-cleanup"] || !planned["pnpm-store-prune"] || !planned["docker-builder-prune"] || !planned["docker-image-prune"] {
		t.Fatalf("unexpected optimize plan: %v", planned)
	}
	if planned["brew-autoremove"] {
		t.Fatalf("--optimize must not select the caution command brew-autoremove")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("dry run started a tool")
	}

	// Interactive "n" cancels.
	deps.Stdin = strings.NewReader("n\n")
	cancelOut, err := runCLICommand(t, deps, "devtools", "run", "pnpm-store-prune")
	if err != nil || !strings.Contains(cancelOut, "Canceled.") {
		t.Fatalf("cancel flow failed: %q, %v", cancelOut, err)
	}
	deps.Stdin = nil

	// Real run with --yes measures freed space in the linked pnpm store.
	runOut, err := runCLICommand(t, deps, "devtools", "run", "pnpm-store-prune", "--yes")
	if err != nil {
		t.Fatalf("run pnpm-store-prune failed: %v\n%s", err, runOut)
	}
	if !strings.Contains(runOut, "$ pnpm store prune") || !strings.Contains(runOut, "Removed 1 package") {
		t.Fatalf("live output missing: %q", runOut)
	}
	if !strings.Contains(runOut, "Freed in linked cache folders: 128") {
		t.Fatalf("freed size missing: %q", runOut)
	}
	calls, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(calls)) != "pnpm store prune" {
		t.Fatalf("unexpected tool calls: %q, %v", calls, err)
	}

	// --json requires --yes or --dry-run.
	if _, err := runCLICommand(t, deps, "devtools", "run", "brew-cleanup", "--json"); err == nil {
		t.Fatalf("--json without --yes must fail")
	}
}

func TestCLIDevtoolsActiveGuardAndAllowActive(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	marker := filepath.Join(root, "calls.log")
	writeFakeTool(t, bin, "brew", `echo "brew $*" >> "`+marker+`"`)

	resolver := devtools.Resolver{HomeDir: home, PathEnv: bin + ":/bin", ExtraDirs: []string{}}
	checker := cliMockActiveChecker{procs: map[string]bool{"brew": true}}
	deps := AppDeps{HomeDir: home, DevResolver: &resolver, ActiveCheck: checker}

	out, err := runCLICommand(t, deps, "devtools", "run", "brew-cleanup", "--yes")
	if err != nil {
		t.Fatalf("devtools run with active brew failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "SKIP") || !strings.Contains(out, "1 skipped") {
		t.Fatalf("expected SKIP summary in output: %q", out)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("brew ran despite active process guard")
	}

	outAllow, err := runCLICommand(t, deps, "devtools", "run", "brew-cleanup", "--yes", "--allow-active")
	if err != nil {
		t.Fatalf("devtools run --allow-active failed: %v\n%s", err, outAllow)
	}
	calls, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(calls)) != "brew cleanup" {
		t.Fatalf("brew did not run under --allow-active: %q, %v", calls, err)
	}
}
