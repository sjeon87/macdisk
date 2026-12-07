package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"golang.org/x/text/unicode/norm"

	"github.com/jeon/macdisk/internal/agents"
	"github.com/jeon/macdisk/internal/apps"
	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/devtools"
	"github.com/jeon/macdisk/internal/dupes"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/installers"
	"github.com/jeon/macdisk/internal/large"
	"github.com/jeon/macdisk/internal/models"
	"github.com/jeon/macdisk/internal/projects"
	"github.com/jeon/macdisk/internal/scanner"
	"github.com/jeon/macdisk/internal/snapshots"
	"github.com/jeon/macdisk/internal/support"
)

type testMockBackend struct {
	trashed   []string
	permanent []string
}

func (m *testMockBackend) Trash(_ context.Context, path string) error {
	m.trashed = append(m.trashed, path)
	return os.RemoveAll(path)
}

func (m *testMockBackend) PermanentDelete(_ context.Context, path string) error {
	m.permanent = append(m.permanent, path)
	return os.RemoveAll(path)
}

type tuiMockSnapshotRunner struct{}

func (tuiMockSnapshotRunner) ListLocalSnapshots(context.Context, string) (string, error) {
	return "Snapshots for disk /:\ncom.apple.TimeMachine.2026-12-02-120000.local\n", nil
}

func (tuiMockSnapshotRunner) ThinLocalSnapshots(context.Context, string, uint64, int) (string, error) {
	return "Thinned local snapshots:\ncom.apple.TimeMachine.2026-12-02-120000.local\n", nil
}

func (tuiMockSnapshotRunner) PurgeableSpace(context.Context, string) (uint64, error) {
	return 128 << 20, nil
}

func buildTestModel(t *testing.T) (Model, *testMockBackend, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	work := filepath.Join(home, "work")
	if err := os.MkdirAll(filepath.Join(work, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(work, "alpha.bin")
	fileB := filepath.Join(work, "sub", "beta.bin")
	if err := os.WriteFile(fileA, make([]byte, 8192), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	backend := &testMockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")

	m := NewModel(Config{
		RootPath:        work,
		HomeDir:         home,
		VolumePath:      root,
		Deleter:         deleter,
		ActiveCheck:     fsutil.NoopActiveChecker{},
		SnapshotRunner:  tuiMockSnapshotRunner{},
		DisableAutoScan: true,
	})

	res, err := scanner.Scan(context.Background(), work, scanner.ScanOptions{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m = next.(Model)
	next, _ = m.Update(explorerScanDoneMsg{Result: res, Gen: m.gens["explorer"]})
	m = next.(Model)
	return m, backend, work
}

func keyRune(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func keyType(kt tea.KeyType) tea.KeyMsg {
	return tea.KeyMsg{Type: kt}
}

func TestTUINavigationTabSwitchAndHelp(t *testing.T) {
	m, _, _ := buildTestModel(t)

	// Narrow and wide views must both render without panic.
	viewWide := m.View()
	if !strings.Contains(viewWide, "macdisk") || !strings.Contains(viewWide, "Explorer") {
		t.Fatalf("unexpected wide view output")
	}

	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)
	viewNarrow := m.View()
	if !strings.Contains(viewNarrow, "alpha.bin") {
		t.Fatalf("narrow view missing file entry")
	}

	// Switch across all 9 tabs.
	for _, tc := range []struct {
		key  rune
		want string
	}{
		{'2', "Mac and Developer Caches"},
		{'3', "Large & Old Files"},
		{'4', "Duplicate Files"},
		{'5', "Apps & Leftovers"},
		{'6', "AI Agent Sessions & Caches"},
		{'7', "Developer Tool Commands"},
		{'8', "Project Build & Dependency Folders"},
		{'9', "Forgotten Installers & Disk Images"},
		{'1', "alpha.bin"},
	} {
		next, _ = m.Update(keyRune(tc.key))
		m = next.(Model)
		if !strings.Contains(m.View(), tc.want) {
			t.Fatalf("tab %c view missing %q", tc.key, tc.want)
		}
	}

	// Verify v sub-views on Caches (Snapshots) and Agents (Models).
	next, _ = m.Update(keyRune('2'))
	m = next.(Model)
	next, _ = m.Update(keyRune('v'))
	m = next.(Model)
	if !strings.Contains(m.View(), "APFS Snapshots & Purgeable Space") {
		t.Fatalf("Caches v toggle did not open Snapshots view")
	}
	next, _ = m.Update(keyRune('v'))
	m = next.(Model)
	if !strings.Contains(m.View(), "Mac and Developer Caches") {
		t.Fatalf("Caches v toggle did not return to Caches view")
	}

	next, _ = m.Update(keyRune('6'))
	m = next.(Model)
	next, _ = m.Update(keyRune('v'))
	m = next.(Model)
	if !strings.Contains(m.View(), "Local AI Models") {
		t.Fatalf("Agents v toggle did not open Local AI Models view")
	}
	next, _ = m.Update(keyRune('v'))
	m = next.(Model)
	if !strings.Contains(m.View(), "AI Agent Sessions & Caches") {
		t.Fatalf("Agents v toggle did not return to Agents view")
	}
	next, _ = m.Update(keyRune('1'))
	m = next.(Model)

	// Toggle help overlay on and off.
	next, _ = m.Update(keyRune('?'))
	m = next.(Model)
	if !strings.Contains(m.View(), "Keyboard Shortcuts") {
		t.Fatalf("help overlay did not appear")
	}
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(Model)
	if strings.Contains(m.View(), "Keyboard Shortcuts") {
		t.Fatalf("help overlay did not close")
	}

	// Enter subdir and return to parent in Explorer.
	next, _ = m.Update(keyRune('j')) // move to sub dir (sorted after 8KB alpha.bin)
	m = next.(Model)
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(Model)
	if !strings.Contains(m.View(), "beta.bin") {
		t.Fatalf("did not enter subdirectory")
	}
	next, _ = m.Update(keyType(tea.KeyBackspace))
	m = next.(Model)
	if !strings.Contains(m.View(), "alpha.bin") {
		t.Fatalf("did not return to parent directory")
	}
}

func TestTUITrashAndPermanentDeleteModals(t *testing.T) {
	m, backend, work := buildTestModel(t)

	// Press 'd' on alpha.bin -> Trash modal opens.
	next, _ := m.Update(keyRune('d'))
	m = next.(Model)
	if !m.modal.Active || m.modal.Mode != fsutil.ModeTrash {
		t.Fatalf("expected active Trash modal")
	}
	if !strings.Contains(m.View(), "Move Items to Trash") {
		t.Fatalf("Trash modal missing title")
	}

	// Confirm Trash with 'y' -> delete progress view is active before execution finishes.
	next, cmd := m.Update(keyRune('y'))
	m = next.(Model)
	if !m.deleting {
		t.Fatalf("expected m.deleting = true after confirming Trash")
	}
	if !strings.Contains(m.View(), "Moving items to Trash...") {
		t.Fatalf("delete progress dialog missing Trash title")
	}
	if cmd == nil {
		t.Fatalf("expected delete command after confirming Trash")
	}
	msg := runDeleteBatchCmd(t, cmd)
	next, _ = m.Update(msg)
	m = next.(Model)
	if m.deleting {
		t.Fatalf("expected m.deleting = false after deleteDoneMsg")
	}

	if len(backend.trashed) != 1 {
		t.Fatalf("expected 1 trashed item, got %d", len(backend.trashed))
	}
	if _, err := os.Stat(filepath.Join(work, "alpha.bin")); !os.IsNotExist(err) {
		t.Fatalf("alpha.bin still exists after Trash")
	}

	// Press 'D' on remaining entry (sub) -> Permanent delete modal requires typing DELETE.
	next, _ = m.Update(keyRune('D'))
	m = next.(Model)
	if !m.modal.Active || m.modal.Mode != fsutil.ModePermanent {
		t.Fatalf("expected active Permanent delete modal")
	}

	// Pressing Enter without typing DELETE must NOT confirm.
	next, cmd = m.Update(keyType(tea.KeyEnter))
	m = next.(Model)
	if !m.modal.Active || cmd != nil {
		t.Fatalf("Permanent modal confirmed without DELETE text")
	}

	// Type DELETE and press Enter.
	for _, r := range "DELETE" {
		next, _ = m.Update(keyRune(r))
		m = next.(Model)
	}
	next, cmd = m.Update(keyType(tea.KeyEnter))
	m = next.(Model)
	if m.modal.Active || !m.deleting || cmd == nil {
		t.Fatalf("Permanent modal failed to enter deleting state after DELETE")
	}
	if !strings.Contains(m.View(), "Deleting items permanently...") {
		t.Fatalf("delete progress dialog missing Permanent delete title")
	}
	msg = runDeleteBatchCmd(t, cmd)
	next, _ = m.Update(msg)
	m = next.(Model)
	if m.deleting {
		t.Fatalf("expected m.deleting = false after permanent deleteDoneMsg")
	}

	if len(backend.permanent) != 1 {
		t.Fatalf("expected 1 permanent delete, got %d", len(backend.permanent))
	}
	_ = time.Millisecond
}

func runDeleteBatchCmd(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		if len(batch) == 0 || batch[0] == nil {
			t.Fatalf("empty batch command")
		}
		return batch[0]()
	}
	return msg
}

func assertViewFitsBounds(t *testing.T, label, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		t.Fatalf("%s rendered %d lines > terminal height %d", label, len(lines), height)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w > width {
			t.Fatalf("%s line %d width = %d > terminal width %d (%q)", label, i, w, width, line)
		}
	}
}

func TestTUILayoutFitsTerminalBounds(t *testing.T) {
	m, _, work := buildTestModel(t)

	// Build a 45-child tree including Korean NFD filenames and control characters.
	now := time.Now()
	children := make([]*scanner.Node, 0, 45)
	for i := 0; i < 45; i++ {
		name := fmt.Sprintf("item_%02d.bin", i)
		if i%3 == 0 {
			name = norm.NFD.String(fmt.Sprintf("한글테스트문서_매우긴파일이름_%02d.pdf", i))
		} else if i == 5 {
			name = "Icon\r"
		}
		children = append(children, &scanner.Node{
			Name:           name,
			Path:           filepath.Join(work, name),
			Parent:         m.explorer.root,
			AllocatedBytes: int64((50 - i) * 1024 * 1024),
			ApparentBytes:  int64((50 - i) * 1024 * 1024),
			FileCount:      1,
			ModTime:        now.Add(-time.Duration(i) * 24 * time.Hour),
		})
	}
	m.explorer.root.Children = children
	m.explorer.root.FileCount = 45
	m.explorer.root.AllocatedBytes = 50 * 1024 * 1024 * 45
	m.sharedTree = m.explorer.root
	m.explorer.rebuildVisible()
	m.caches.setTargets(caches.DefaultCatalog("/Users/test"), nil)
	m.large.rebuildFromTree(m.sharedTree)
	m.dupes.setResult(&dupes.Result{
		Groups: []dupes.Group{{
			Hash:             strings.Repeat("ab", 32),
			FileSize:         4096,
			ReclaimableBytes: 4096,
			Files: []dupes.FileCopy{
				{Path: filepath.Join(work, norm.NFD.String("중복파일_가나다라.zip")), ModTime: now},
				{Path: filepath.Join(work, "copy2.zip"), ModTime: now},
			},
		}},
		TotalReclaimable: 4096,
	}, nil)
	m.apps.setResult(&apps.ScanResult{
		Apps: []apps.AppInfo{{
			Name:       "Sample App",
			BundleID:   "com.example.Sample",
			BundlePath: "/Applications/Sample.app",
			BundleSize: 1024 * 1024,
			TotalSize:  2048 * 1024,
			Artifacts: []apps.Artifact{
				{Path: "/Users/test/Library/Caches/com.example.Sample", Kind: "Caches", SizeBytes: 1024 * 1024},
			},
		}},
	}, nil)
	m.agents.setResult(&agents.ScanResult{
		Agents: []agents.AgentSummary{{
			ID:           "codex",
			Name:         "Codex",
			RootPath:     "/Users/test/.codex",
			Detected:     true,
			TotalBytes:   16384,
			SessionBytes: 8192,
			SessionCount: 1,
			Items: []agents.SessionItem{
				{
					ID:          "s1",
					AgentID:     "codex",
					AgentName:   "Codex",
					Kind:        agents.KindSession,
					Safety:      agents.SafetyCaution,
					Title:       "rollout-2026-11-01-test-session",
					PrimaryPath: "/Users/test/.codex/sessions/rollout.jsonl",
					SizeBytes:   8192,
					ModTime:     now.Add(-48 * time.Hour),
					Age:         48 * time.Hour,
				},
				{
					ID:          "cache",
					AgentID:     "codex",
					AgentName:   "Codex",
					Kind:        agents.KindCache,
					Safety:      agents.SafetySafe,
					Title:       "Codex Cache",
					PrimaryPath: "/Users/test/.codex/cache",
					SizeBytes:   8192,
					ModTime:     now.Add(-48 * time.Hour),
					Age:         48 * time.Hour,
				},
			},
		}},
		TotalCleanable: 16384,
		TotalSessions:  1,
	}, nil)

	m.resolveDevtools()
	m.caches.setSnapshotResult(&snapshots.ScanResult{
		MountPoint:       "/",
		Volume:           fsutil.VolumeStats{MountPath: "/", TotalBytes: 500 << 30, AvailBytes: 120 << 30, FreeBytes: 120 << 30, PurgeableBytes: 4 << 30},
		TimeMachineCount: 1,
		ThirdPartyCount:  1,
		Snapshots: []snapshots.Snapshot{
			{Name: "com.apple.TimeMachine.2026-12-02-120000.local", Kind: snapshots.KindTimeMachine, Owner: "Time Machine", CreatedAt: now},
			{Name: "com.bombich.ccc.ABC123", Kind: snapshots.KindThirdParty, Owner: "com.bombich.ccc"},
		},
	}, nil)
	m.agents.setModelResult(&models.ScanResult{
		Providers: []models.ProviderSummary{{
			ID:         "ollama",
			Name:       "Ollama",
			RootPaths:  []string{"/Users/test/.ollama/models"},
			TotalBytes: 4 << 30,
			ModelCount: 1,
			Items: []models.ModelItem{{
				ID:          "ollama:llama3:latest",
				ProviderID:  "ollama",
				Provider:    "Ollama",
				Name:        norm.NFD.String("모델_llama3:latest"),
				Safety:      "caution",
				PrimaryPath: "/Users/test/.ollama/models/manifests/llama3/latest",
				Paths:       []string{"/Users/test/.ollama/models/manifests/llama3/latest"},
				SharedBlobs: true,
				Hint:        "Shared blobs protected. Run: ollama rm llama3:latest",
				SizeBytes:   4 << 30,
				ModTime:     now.Add(-20 * 24 * time.Hour),
				Age:         20 * 24 * time.Hour,
			}},
		}},
		TotalBytes: 4 << 30,
		TotalCount: 1,
	}, nil)
	m.projects.setResult(&projects.ScanResult{
		Items: []projects.ArtifactItem{{
			ID:             filepath.Join(work, "web", "node_modules"),
			Name:           "node_modules",
			Path:           filepath.Join(work, norm.NFD.String("웹프로젝트"), "node_modules"),
			ProjectPath:    filepath.Join(work, norm.NFD.String("웹프로젝트")),
			ProjectName:    norm.NFD.String("웹프로젝트"),
			ProfileID:      "node",
			Profiles:       []string{"node"},
			Safety:         projects.SafetySafe,
			SizeBytes:      256 << 20,
			FileCount:      1200,
			ModTime:        now.Add(-30 * 24 * time.Hour),
			ProjectModTime: now.Add(-30 * 24 * time.Hour),
			Age:            30 * 24 * time.Hour,
		}},
		TotalBytes:     256 << 20,
		CleanableBytes: 256 << 20,
		TotalCount:     1,
	}, nil)
	m.installers.setResult(&installers.ScanResult{
		Items: []installers.InstallerItem{{
			Name:      norm.NFD.String("설치프로그램_Installer_v2.dmg"),
			Path:      filepath.Join(work, "Downloads", norm.NFD.String("설치프로그램_Installer_v2.dmg")),
			Kind:      "dmg",
			Source:    "Downloads",
			SizeBytes: 512 << 20,
			ModTime:   now.Add(-45 * 24 * time.Hour),
			Age:       45 * 24 * time.Hour,
		}},
		TotalBytes: 512 << 20,
		TotalCount: 1,
	}, nil)

	sizes := []struct{ w, h int }{
		{80, 24},
		{100, 28},
		{140, 40},
	}
	for _, sz := range sizes {
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(Model)
		for _, tab := range []Tab{TabExplorer, TabCaches, TabLarge, TabDupes, TabApps, TabAgents, TabDevTools, TabProjects, TabInstallers} {
			m.activeTab = tab
			assertViewFitsBounds(t, fmt.Sprintf("%s_%dx%d", tab.String(), sz.w, sz.h), m.View(), sz.w, sz.h)
		}
		m.activeTab = TabCaches
		m.caches.showSnapshots = true
		assertViewFitsBounds(t, fmt.Sprintf("Snapshots_%dx%d", sz.w, sz.h), m.View(), sz.w, sz.h)
		m.caches.showSnapshots = false

		m.activeTab = TabAgents
		m.agents.showModels = true
		assertViewFitsBounds(t, fmt.Sprintf("Models_%dx%d", sz.w, sz.h), m.View(), sz.w, sz.h)
		m.agents.showModels = false
	}
}

func TestTUILargeScrollWithKoreanNFD(t *testing.T) {
	m, _, work := buildTestModel(t)
	now := time.Now()

	entries := make([]large.FileEntry, 25)
	for i := range entries {
		nfdName := norm.NFD.String(fmt.Sprintf("한글보고서_최종수정본_아주긴이름_%02d.pptx", i))
		entries[i] = large.FileEntry{
			Path:           filepath.Join(work, norm.NFD.String("문서보관함"), nfdName),
			Name:           nfdName,
			AllocatedBytes: int64((100 - i) * 1024 * 1024),
			ApparentBytes:  int64((100 - i) * 1024 * 1024),
			ModTime:        now.Add(-time.Duration(i*10) * 24 * time.Hour),
		}
	}
	m.large.entries = entries
	m.large.loaded = true
	m.activeTab = TabLarge

	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m = next.(Model)

	for step := 0; step < 15; step++ {
		next, _ = m.Update(keyRune('j'))
		m = next.(Model)
		v := m.View()
		assertViewFitsBounds(t, fmt.Sprintf("large_down_%d", step), v, 100, 28)
		if !norm.NFC.IsNormalString(v) {
			t.Fatalf("large_down_%d emitted uncomposed NFD characters", step)
		}
	}
	for step := 0; step < 15; step++ {
		next, _ = m.Update(keyRune('k'))
		m = next.(Model)
		v := m.View()
		assertViewFitsBounds(t, fmt.Sprintf("large_up_%d", step), v, 100, 28)
	}
}

func TestTUICachesFullRowHighlight(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)

	m, _, _ := buildTestModel(t)
	targets := caches.DefaultCatalog("/Users/test")
	targets[0].Exists = true
	targets[0].SizeBytes = 64 * 1024 * 1024
	targets[0].ItemCount = 12
	m.caches.setTargets(targets, nil)
	m.activeTab = TabCaches

	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m = next.(Model)

	view := m.View()
	assertViewFitsBounds(t, "caches_highlight", view, 100, 28)

	var foundSelected bool
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, targets[0].Name) {
			foundSelected = true
			// Expect full-row background escape sequences at start, middle, and trailing pad.
			if strings.Count(line, "\x1b[") < 4 {
				t.Fatalf("expected full-row ANSI background styling across segments, got %q", line)
			}
			// Inner width is 100 - 2 = 98, plus 2 border chars = 100.
			if w := lipgloss.Width(line); w != 100 {
				t.Fatalf("highlighted row total width = %d, want 100", w)
			}
			break
		}
	}
	if !foundSelected {
		t.Fatalf("selected cache target %q not rendered", targets[0].Name)
	}
}

func TestTUIAgentsActiveSessionProtected(t *testing.T) {
	m, _, _ := buildTestModel(t)
	now := time.Now()
	m.agents.setResult(&agents.ScanResult{
		Agents: []agents.AgentSummary{{
			ID:           "antigravity-cli",
			Name:         "Antigravity CLI",
			RootPath:     "/Users/test/.gemini/antigravity-cli",
			Detected:     true,
			TotalBytes:   8192,
			SessionBytes: 8192,
			SessionCount: 1,
			ActiveCount:  1,
			Items: []agents.SessionItem{{
				ID:          "conv:active-1",
				AgentID:     "antigravity-cli",
				AgentName:   "Antigravity CLI",
				Kind:        agents.KindSession,
				Safety:      agents.SafetyActive,
				Title:       "active-1",
				PrimaryPath: "/Users/test/.gemini/antigravity-cli/conversations/active-1.db",
				SizeBytes:   8192,
				ModTime:     now.Add(-5 * time.Minute),
				Age:         5 * time.Minute,
				Active:      true,
			}},
		}},
		TotalCleanable: 8192,
		TotalSessions:  1,
	}, nil)

	next, _ := m.Update(keyRune('6'))
	m = next.(Model)
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(Model)
	next, _ = m.Update(keyRune(' '))
	m = next.(Model)

	if len(m.agents.selected) != 0 {
		t.Fatalf("expected active session to remain unselected")
	}
	if !strings.Contains(m.toast, "Active session") {
		t.Fatalf("expected active protection toast, got %q", m.toast)
	}
	if !strings.Contains(m.View(), "[ACTIVE]") {
		t.Fatalf("expected [ACTIVE] badge in Agents view")
	}
}

func findVolumeInfoMsg(cmd tea.Cmd) (volumeInfoMsg, bool) {
	if cmd == nil {
		return volumeInfoMsg{}, false
	}
	switch msg := cmd().(type) {
	case volumeInfoMsg:
		return msg, true
	case tea.BatchMsg:
		for _, c := range msg {
			if v, ok := findVolumeInfoMsg(c); ok {
				return v, true
			}
		}
	}
	return volumeInfoMsg{}, false
}

func TestTUIManualRescanUpdatesVolume(t *testing.T) {
	m, _, work := buildTestModel(t)
	defer m.cancelAll()

	// Set up a Caches target with a child so the child view can also be tested.
	m.caches.setTargets([]caches.CacheTarget{{
		ID:        "homebrew",
		Name:      "Homebrew Cache",
		Path:      filepath.Join(work, "hb"),
		Exists:    true,
		SizeBytes: 1024,
		Children:  []caches.CacheChild{{Name: "pkg.tgz", Path: filepath.Join(work, "hb", "pkg.tgz"), SizeBytes: 1024}},
	}}, nil)

	for _, tab := range []Tab{TabExplorer, TabCaches, TabLarge, TabDupes, TabApps, TabAgents, TabDevTools, TabProjects, TabInstallers} {
		m.activeTab = tab
		m.hasVolume = false
		m.volume = fsutil.VolumeStats{}

		next, cmd := m.Update(keyRune('r'))
		m = next.(Model)
		vmsg, ok := findVolumeInfoMsg(cmd)
		if !ok || vmsg.Err != nil || vmsg.Stats.TotalBytes == 0 {
			t.Fatalf("tab %s manual rescan did not fetch volume info: ok=%t msg=%+v", tab, ok, vmsg)
		}
		next, _ = m.Update(vmsg)
		m = next.(Model)
		if !m.hasVolume || m.volume.TotalBytes == 0 {
			t.Fatalf("tab %s did not store updated volume stats", tab)
		}
	}

	// Caches child view manual rescan also updates volume info.
	m.activeTab = TabCaches
	m.caches.inChildren = true
	m.caches.inspectIdx = 0
	m.hasVolume = false
	next, cmd := m.Update(keyRune('r'))
	m = next.(Model)
	if vmsg, ok := findVolumeInfoMsg(cmd); !ok || vmsg.Err != nil {
		t.Fatalf("caches child view rescan did not fetch volume info: ok=%t msg=%+v", ok, vmsg)
	}

	// Typing 'r' while Explorer filter input is focused must not trigger a rescan.
	m.activeTab = TabExplorer
	next, _ = m.Update(keyRune('/'))
	m = next.(Model)
	next, cmd = m.Update(keyRune('r'))
	m = next.(Model)
	if _, ok := findVolumeInfoMsg(cmd); ok {
		t.Fatalf("typing r in explorer filter input should not trigger volume refresh")
	}
}

func TestTUIHelpOverlaySupportShortcut(t *testing.T) {
	m, _, _ := buildTestModel(t)
	var openedURL string
	m.cfg.OpenURL = func(rawURL string) error {
		openedURL = rawURL
		return nil
	}

	next, _ := m.Update(keyRune('?'))
	m = next.(Model)
	view := m.View()
	if !strings.Contains(view, support.URL) || !strings.Contains(view, "press b to open") {
		t.Fatalf("help overlay missing support footer:\n%s", view)
	}

	next, cmd := m.Update(keyRune('b'))
	m = next.(Model)
	if m.showHelp {
		t.Fatalf("expected help overlay to close after pressing b")
	}
	if cmd == nil {
		t.Fatalf("expected open support URL command after pressing b")
	}
	msg := cmd()
	next, _ = m.Update(msg)
	m = next.(Model)

	if openedURL != support.URL {
		t.Fatalf("openedURL = %q, want %q", openedURL, support.URL)
	}
	if !m.supportOpened {
		t.Fatalf("expected supportOpened = true after successful open")
	}
	if m.toastIsErr || m.toast != "Opened "+support.URL {
		t.Fatalf("unexpected toast: %q (err=%t)", m.toast, m.toastIsErr)
	}
	if _, err := os.Stat(support.DefaultStatePath(m.cfg.HomeDir)); err != nil {
		t.Fatalf("expected support state file after opening URL: %v", err)
	}

	// Failed open leaves supportOpened false and shows an error toast.
	m.supportOpened = false
	m.cfg.OpenURL = func(string) error {
		return errors.New("browser missing")
	}
	next, _ = m.Update(keyRune('?'))
	m = next.(Model)
	next, cmd = m.Update(keyRune('b'))
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("expected open support URL command on failure test")
	}
	next, _ = m.Update(cmd())
	m = next.(Model)
	if m.supportOpened {
		t.Fatalf("expected supportOpened = false after failed open")
	}
	if !m.toastIsErr || !strings.Contains(m.toast, "browser missing") {
		t.Fatalf("expected error toast on failed open, got %q (err=%t)", m.toast, m.toastIsErr)
	}
}

func TestTUISessionFreedBytesAccumulation(t *testing.T) {
	m, _, _ := buildTestModel(t)
	var exitBuf bytes.Buffer
	m.cfg.PostExitWriter = &exitBuf

	next, _ := m.Update(deleteDoneMsg{
		ActionTag:  "explorer",
		Mode:       fsutil.ModeTrash,
		FreedBytes: 512 << 20,
	})
	m = next.(Model)
	if m.sessionFreedBytes != 512<<20 {
		t.Fatalf("sessionFreedBytes after delete = %d, want %d", m.sessionFreedBytes, 512<<20)
	}

	next, _ = m.Update(devtoolsDoneMsg{
		Report: devtools.Report{
			FreedBytes: 768 << 20,
		},
	})
	m = next.(Model)
	want := int64(512+768) << 20
	if m.sessionFreedBytes != want {
		t.Fatalf("sessionFreedBytes after devtools = %d, want %d", m.sessionFreedBytes, want)
	}

	next, _ = m.Update(deleteDoneMsg{
		ActionTag:  "explorer",
		Mode:       fsutil.ModeTrash,
		FreedBytes: -100,
	})
	m = next.(Model)
	if m.sessionFreedBytes != want {
		t.Fatalf("negative FreedBytes changed sessionFreedBytes to %d, want %d", m.sessionFreedBytes, want)
	}

	// Non-TTY PostExitWriter does not emit output.
	m.printPostExitSummary()
	if exitBuf.Len() != 0 {
		t.Fatalf("expected no post-exit summary on non-TTY writer, got %q", exitBuf.String())
	}
}

type tuiMockActiveChecker struct {
	procs map[string]bool
}

func (c tuiMockActiveChecker) ActiveProcess(names []string) (string, bool) {
	for _, n := range names {
		if c.procs[n] {
			return n, true
		}
	}
	return "", false
}

func (tuiMockActiveChecker) ActiveBrowserLock(string) (bool, string) {
	return false, ""
}

func TestTUIAppsSharedSystemActiveAndPermErrors(t *testing.T) {
	m, _, _ := buildTestModel(t)
	m.activeTab = TabApps

	bundlePath := "/Applications/Demo.app"
	exclusivePath := "/Users/test/Library/Caches/com.example.Demo"
	sharedPath := filepath.Join("/Users/test/Library/Group Containers", norm.NFD.String("공유그룹_데이터"))
	sysPath := "/Library/LaunchDaemons/com.example.Demo.plist"

	res := &apps.ScanResult{
		Apps: []apps.AppInfo{{
			Name:         "Demo App",
			BundleID:     "com.example.Demo",
			Executable:   "Demo",
			BundlePath:   bundlePath,
			BundleSize:   2 << 20,
			TotalSize:    3 << 20,
			Active:       true,
			ActiveReason: "process Demo is running",
			Artifacts: []apps.Artifact{
				{Path: exclusivePath, Kind: "Caches", SizeBytes: 1 << 20},
			},
			SharedArtifacts: []apps.Artifact{
				{
					Path:       sharedPath,
					Kind:       "Group Containers",
					SizeBytes:  4 << 20,
					SharedWith: []string{norm.NFD.String("동반앱이름")},
				},
			},
			SystemArtifacts: []apps.Artifact{
				{Path: sysPath, Kind: "System LaunchDaemons", SizeBytes: 4096},
			},
		}},
		PermissionErrors: 3,
	}

	next, _ := m.Update(appsScanDoneMsg{Result: res, Gen: m.gens["apps"]})
	m = next.(Model)

	if !strings.Contains(m.toast, "Full Disk Access") || !strings.Contains(m.toast, "3") {
		t.Fatalf("expected FDA toast with count 3, got %q", m.toast)
	}

	for _, sz := range []struct{ w, h int }{{80, 24}, {100, 28}, {140, 40}} {
		next, _ = m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(Model)
		v := m.View()
		assertViewFitsBounds(t, fmt.Sprintf("apps_enhanced_%dx%d", sz.w, sz.h), v, sz.w, sz.h)
		if !norm.NFC.IsNormalString(v) {
			t.Fatalf("apps_enhanced_%dx%d emitted non-NFC output", sz.w, sz.h)
		}
	}

	view := m.View()
	for _, token := range []string{"PermErr: 3", "[ACTIVE]", "[SHARED]", "[SYSTEM]"} {
		if !strings.Contains(view, token) {
			t.Fatalf("apps view missing %q:\n%s", token, view)
		}
	}

	// Focus artifacts pane and try toggling [SHARED] (index 2) and [SYSTEM] (index 3).
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(Model)
	if !m.apps.focusArtifacts {
		t.Fatalf("expected artifacts pane focus after Enter")
	}

	next, _ = m.Update(keyRune('j'))
	m = next.(Model)
	next, _ = m.Update(keyRune('j'))
	m = next.(Model)
	next, _ = m.Update(keyRune(' '))
	m = next.(Model)
	if m.apps.checked[sharedPath] {
		t.Fatalf("shared artifact must not be selectable")
	}
	if !strings.Contains(strings.ToLower(m.toast), "shared") {
		t.Fatalf("expected shared protection toast, got %q", m.toast)
	}

	next, _ = m.Update(keyRune('j'))
	m = next.(Model)
	next, _ = m.Update(keyRune(' '))
	m = next.(Model)
	if m.apps.checked[sysPath] {
		t.Fatalf("system artifact must not be selectable")
	}
	if !strings.Contains(strings.ToLower(m.toast), "system") {
		t.Fatalf("expected system read-only toast, got %q", m.toast)
	}

	// Press 'c' for data-only -> only exclusive Library artifact is checked.
	next, _ = m.Update(keyRune('c'))
	m = next.(Model)
	if !m.apps.checked[exclusivePath] {
		t.Fatalf("expected exclusive artifact to be checked on 'c'")
	}
	if m.apps.checked[bundlePath] || m.apps.checked[sharedPath] || m.apps.checked[sysPath] {
		t.Fatalf("unexpected checked entries on 'c': %+v", m.apps.checked)
	}

	// Clear checks and verify unchecked fallback omits shared/system items.
	next, _ = m.Update(keyRune('u'))
	m = next.(Model)
	fallback := m.apps.allCheckedTargets()
	if len(fallback) != 2 {
		t.Fatalf("fallback targets len = %d, want 2 (bundle + exclusive): %+v", len(fallback), fallback)
	}
	for _, tgt := range fallback {
		if tgt.Path == sharedPath || tgt.Path == sysPath {
			t.Fatalf("read-only path leaked into delete targets: %s", tgt.Path)
		}
	}

	// Pressing 'd' on an active app opens ConfirmModal with CustomWarning.
	m.cfg.ActiveCheck = tuiMockActiveChecker{procs: map[string]bool{"Demo": true}}
	next, _ = m.Update(keyRune('d'))
	m = next.(Model)
	if !m.modal.Active || !m.modal.CustomWarning {
		t.Fatalf("expected ConfirmModal Active=true CustomWarning=true, got Active=%t CustomWarning=%t", m.modal.Active, m.modal.CustomWarning)
	}
	modalView := m.View()
	if !strings.Contains(modalView, "Active app running") || !strings.Contains(modalView, "Demo") {
		t.Fatalf("modal view missing active app warning:\n%s", modalView)
	}
	assertViewFitsBounds(t, "apps_active_modal", modalView, 140, 40)
}
