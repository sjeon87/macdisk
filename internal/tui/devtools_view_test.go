package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/devtools"
)

// runUntilDevtoolsDone runs cmd and the commands in a batch until it finds a devtoolsDoneMsg.
func runUntilDevtoolsDone(t *testing.T, cmd tea.Cmd) devtoolsDoneMsg {
	t.Helper()
	if cmd == nil {
		t.Fatalf("expected a command")
	}
	switch msg := cmd().(type) {
	case devtoolsDoneMsg:
		return msg
	case tea.BatchMsg:
		for _, c := range msg {
			if c == nil {
				continue
			}
			if done, ok := c().(devtoolsDoneMsg); ok {
				return done
			}
		}
	}
	t.Fatalf("command did not produce devtoolsDoneMsg")
	return devtoolsDoneMsg{}
}

func setupDevtoolsModel(t *testing.T) (Model, string) {
	t.Helper()
	m, _, _ := buildTestModel(t)
	home := m.cfg.HomeDir
	bin := filepath.Join(filepath.Dir(home), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(filepath.Dir(home), "brew.log")
	script := "#!/bin/sh\necho \"brew $*\" >> \"" + marker + "\"\necho \"Pruned files\"\n"
	if err := os.WriteFile(filepath.Join(bin, "brew"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	resolver := devtools.Resolver{HomeDir: home, PathEnv: bin + ":/bin", ExtraDirs: []string{}}
	m.cfg.DevResolver = &resolver
	return m, marker
}

func devCursorID(m Model) string {
	st, _ := m.devtools.current()
	return st.ID
}

func TestTUIDevtoolsTabRunFlow(t *testing.T) {
	m, marker := setupDevtoolsModel(t)
	home := m.cfg.HomeDir

	targets := caches.DefaultCatalog(home)
	brewIdx := -1
	for i, tg := range targets {
		if tg.ID == "homebrew" {
			brewIdx = i
			targets[i].Exists = true
			targets[i].SizeBytes = 3 * 1024 * 1024
		}
	}
	m.caches.setTargets(targets, nil)
	m.caches.cursor = brewIdx
	m.activeTab = TabCaches

	view := m.View()
	if !strings.Contains(view, "x: tool command") || !strings.Contains(view, "Tool command (press x): brew cleanup") {
		t.Fatalf("caches tab does not show the x shortcut:\n%s", view)
	}

	// x in Caches switches to the Dev Tools tab with the cursor on the first linked command.
	next, _ := m.Update(keyRune('x'))
	m = next.(Model)
	if m.activeTab != TabDevTools || !m.devtools.loaded {
		t.Fatalf("x did not open the Dev Tools tab")
	}
	if got := devCursorID(m); got != "brew-cleanup" {
		t.Fatalf("cursor on %q, want brew-cleanup", got)
	}
	view = m.View()
	for _, want := range []string{"[7] Dev Tools", "Developer Tool Commands", "Package Managers", "$ brew cleanup", "3.0 MiB", "missing", "Linked cache: Homebrew Cache (3.0 MiB)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("Dev Tools view missing %q:\n%s", want, view)
		}
	}

	// Space on a missing tool does not select it.
	next, _ = m.Update(keyRune('j'))
	m = next.(Model)
	next, _ = m.Update(keyRune('j'))
	m = next.(Model)
	next, _ = m.Update(keyRune('j'))
	m = next.(Model)
	if st, _ := m.devtools.current(); st.Installed {
		t.Fatalf("expected a missing tool at the cursor, got %+v", st)
	}
	next, _ = m.Update(keyRune(' '))
	m = next.(Model)
	if len(m.devtools.selected) != 0 {
		t.Fatalf("missing tool was selected")
	}

	// f cycles to the Ready filter, which hides missing tools.
	next, _ = m.Update(keyRune('f'))
	m = next.(Model)
	if m.devtools.filter != devFilterReady || len(m.devtools.visible()) != 3 {
		t.Fatalf("Ready filter shows %d rows, want the 3 Homebrew rows, filter=%s", len(m.devtools.visible()), m.devtools.filter)
	}
	if strings.Contains(m.View(), "missing") {
		t.Fatalf("Ready filter still shows missing tools")
	}

	// O selects only the safe optimize commands that are installed.
	next, _ = m.Update(keyRune('O'))
	m = next.(Model)
	if len(m.devtools.selected) != 1 || !m.devtools.selected["brew-cleanup"] {
		t.Fatalf("O selection = %v, want only brew-cleanup", m.devtools.selected)
	}

	// Enter opens the confirm overlay. Esc goes back to the list.
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(Model)
	if m.devtools.phase != devPhaseConfirm || !strings.Contains(m.View(), "Run Dev Tool Commands") {
		t.Fatalf("enter did not open confirm step")
	}
	// Tab keys must not switch tabs while the overlay is open.
	next, _ = m.Update(keyRune('1'))
	m = next.(Model)
	if m.activeTab != TabDevTools {
		t.Fatalf("number key switched tabs during confirm")
	}
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(Model)
	if m.devtools.phase != devPhaseList {
		t.Fatalf("esc in confirm step must return to the list")
	}

	// Enter then y runs the command.
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(Model)
	next, cmd := m.Update(keyRune('y'))
	m = next.(Model)
	if m.devtools.phase != devPhaseRunning || !strings.Contains(m.View(), "Running dev tool commands") {
		t.Fatalf("y did not start the run")
	}
	next, _ = m.Update(keyRune('q'))
	m = next.(Model)
	if m.devtools.phase != devPhaseRunning {
		t.Fatalf("q must not stop the run overlay")
	}

	done := runUntilDevtoolsDone(t, cmd)
	if done.Err != nil || done.Report.Failed != 0 || len(done.Report.Results) != 1 {
		t.Fatalf("unexpected run result: %+v", done)
	}
	calls, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(calls)) != "brew cleanup" {
		t.Fatalf("unexpected brew calls: %q, %v", calls, err)
	}

	next, _ = m.Update(done)
	m = next.(Model)
	if m.devtools.phase != devPhaseResults {
		t.Fatalf("done message did not show results")
	}
	view = m.View()
	if !strings.Contains(view, "Dev Tool Commands Finished") || !strings.Contains(view, "Pruned files") {
		t.Fatalf("results view missing output:\n%s", view)
	}
	assertViewFitsBounds(t, "devtools_results", view, 140, 40)

	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(Model)
	if m.devtools.phase != devPhaseList || !strings.Contains(m.View(), "Developer Tool Commands") {
		t.Fatalf("enter did not return to the list")
	}
	if !strings.Contains(m.toast, "Ran 1 dev tool commands") {
		t.Fatalf("unexpected toast %q", m.toast)
	}
	if len(m.devtools.selected) != 0 {
		t.Fatalf("selection must clear after a run")
	}
}

func TestTUIDevtoolsTabKeysAndRefresh(t *testing.T) {
	m, _ := setupDevtoolsModel(t)

	// Key 7 opens the tab even with DisableAutoScan, because tool lookup does not scan the disk.
	next, _ := m.Update(keyRune('7'))
	m = next.(Model)
	if m.activeTab != TabDevTools || !m.devtools.loaded {
		t.Fatalf("key 7 did not open a loaded Dev Tools tab")
	}
	if m.devtools.installedCount() != 3 {
		t.Fatalf("installed = %d, want 3 Homebrew commands", m.devtools.installedCount())
	}
	// Tab advances to Projects, wraps from Installers to Explorer, and Shift+Tab wraps back.
	next, _ = m.Update(keyType(tea.KeyTab))
	m = next.(Model)
	if m.activeTab != TabProjects {
		t.Fatalf("Tab from Dev Tools went to %s", m.activeTab)
	}
	m.activeTab = TabInstallers
	next, _ = m.Update(keyType(tea.KeyTab))
	m = next.(Model)
	if m.activeTab != TabExplorer {
		t.Fatalf("Tab from Installers went to %s", m.activeTab)
	}
	next, _ = m.Update(keyType(tea.KeyShiftTab))
	m = next.(Model)
	if m.activeTab != TabInstallers {
		t.Fatalf("Shift+Tab from Explorer went to %s", m.activeTab)
	}
	m.activeTab = TabDevTools

	// S selects every installed safe command. u clears.
	next, _ = m.Update(keyRune('S'))
	m = next.(Model)
	if len(m.devtools.selected) != 2 || !m.devtools.selected["brew-cleanup"] || !m.devtools.selected["brew-cleanup-all"] {
		t.Fatalf("S selection = %v", m.devtools.selected)
	}
	next, _ = m.Update(keyRune('u'))
	m = next.(Model)
	if len(m.devtools.selected) != 0 {
		t.Fatalf("u did not clear selection")
	}

	// A new tool appears after r.
	bin := filepath.Join(filepath.Dir(m.cfg.HomeDir), "bin")
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	next, _ = m.Update(keyRune('r'))
	m = next.(Model)
	if m.devtools.installedCount() != 5 || !strings.Contains(m.toast, "Found 5 of") {
		t.Fatalf("refresh did not find podman: installed=%d toast=%q", m.devtools.installedCount(), m.toast)
	}

	// The cursor stays on the same command when the filter changes.
	for m.devtools.statuses[m.devtools.visible()[m.devtools.cursor]].ID != "podman-image-prune" {
		next, _ = m.Update(keyRune('j'))
		m = next.(Model)
	}
	next, _ = m.Update(keyRune('f'))
	m = next.(Model)
	if devCursorID(m) != "podman-image-prune" {
		t.Fatalf("cursor moved to %q after filter change", devCursorID(m))
	}
	// Optimize filter keeps it. Purge filter does not.
	next, _ = m.Update(keyRune('f'))
	m = next.(Model)
	if m.devtools.filter != devFilterOptimize || devCursorID(m) != "podman-image-prune" {
		t.Fatalf("optimize filter lost the cursor: %s %q", m.devtools.filter, devCursorID(m))
	}
	next, _ = m.Update(keyRune('f'))
	m = next.(Model)
	for _, i := range m.devtools.visible() {
		if m.devtools.statuses[i].Kind != devtools.KindPurge {
			t.Fatalf("purge filter shows %s", m.devtools.statuses[i].ID)
		}
	}

	// q quits from the list, as in the other tabs.
	_, cmd := m.Update(keyRune('q'))
	if cmd == nil {
		t.Fatalf("q did not quit from the Dev Tools list")
	}
}

func TestTUIDevtoolsLongListsFitBounds(t *testing.T) {
	m, _, _ := buildTestModel(t)
	statuses := devtools.Resolve(devtools.DefaultCatalog(), devtools.Resolver{PathEnv: "/nonexistent", ExtraDirs: []string{}})
	report := devtools.Report{}
	for i := range statuses {
		statuses[i].Installed = true
		statuses[i].Path = "/opt/homebrew/bin/" + statuses[i].Binaries[0]
		report.Results = append(report.Results, devtools.Result{
			ID:     statuses[i].ID,
			Error:  "exit status 1: a very long error line that must not wrap inside the results box at all",
			Output: "line one\nline two",
		})
	}
	report.Failed = len(report.Results)
	m.devtools.setStatuses(statuses)
	m.activeTab = TabDevTools

	for _, sz := range []struct{ w, h int }{{80, 24}, {100, 28}, {140, 40}} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(Model)

		// Walk the whole list down and up. The cursor row must stay on screen.
		m.devtools.phase = devPhaseList
		m.devtools.cursor = 0
		for step := 0; step < len(statuses)+2; step++ {
			view := m.View()
			assertViewFitsBounds(t, "devtools_list_down", view, sz.w, sz.h)
			cur, _ := m.devtools.current()
			if !strings.Contains(view, "$ "+cur.ResolvedCommandLine()) {
				t.Fatalf("detail line missing for %s", cur.ID)
			}
			if !strings.Contains(view, cur.Name[:min(len(cur.Name), 20)]) {
				t.Fatalf("cursor row %s is off screen at %dx%d:\n%s", cur.ID, sz.w, sz.h, view)
			}
			next, _ = m.Update(keyRune('j'))
			m = next.(Model)
		}
		if devCursorID(m) != statuses[len(statuses)-1].ID {
			t.Fatalf("cursor did not reach the last row")
		}
		for step := 0; step < len(statuses); step++ {
			next, _ = m.Update(keyRune('k'))
			m = next.(Model)
			assertViewFitsBounds(t, "devtools_list_up", m.View(), sz.w, sz.h)
		}
		if !strings.Contains(m.View(), "Package Managers") {
			t.Fatalf("first category header not shown after scrolling back to the top")
		}

		m.devtools.queue = statuses
		m.devtools.phase = devPhaseConfirm
		view := m.View()
		assertViewFitsBounds(t, "devtools_long_confirm", view, sz.w, sz.h)
		if !strings.Contains(view, "Press y or Enter") || !strings.Contains(view, "more lines") {
			t.Fatalf("confirm view at %dx%d did not clip the command list:\n%s", sz.w, sz.h, view)
		}

		m.devtools.phase = devPhaseRunning
		m.devtools.progress = devtools.Progress{Index: 3, Total: len(statuses), Command: statuses[3]}
		assertViewFitsBounds(t, "devtools_running", m.View(), sz.w, sz.h)

		m.devtools.report = report
		m.devtools.runErr = "context canceled"
		m.devtools.phase = devPhaseResults
		view = m.View()
		assertViewFitsBounds(t, "devtools_long_results", view, sz.w, sz.h)
		if !strings.Contains(view, "Press Enter or Esc") {
			t.Fatalf("results view at %dx%d lost its footer", sz.w, sz.h)
		}
	}
}
