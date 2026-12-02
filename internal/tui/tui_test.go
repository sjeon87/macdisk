package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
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

	// Switch across all 5 tabs.
	for _, tc := range []struct {
		key  rune
		want string
	}{
		{'2', "Mac and Developer Caches"},
		{'3', "Large & Old Files"},
		{'4', "Duplicate Files"},
		{'5', "Apps & Leftovers"},
		{'1', "Explorer"},
	} {
		next, _ = m.Update(keyRune(tc.key))
		m = next.(Model)
		if !strings.Contains(m.View(), tc.want) {
			t.Fatalf("tab %c view missing %q", tc.key, tc.want)
		}
	}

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

	// Confirm Trash with 'y' and execute returned cmd.
	next, cmd := m.Update(keyRune('y'))
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("expected delete command after confirming Trash")
	}
	msg := cmd()
	next, _ = m.Update(msg)
	m = next.(Model)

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
	if m.modal.Active || cmd == nil {
		t.Fatalf("Permanent modal failed to confirm after DELETE")
	}
	msg = cmd()
	next, _ = m.Update(msg)
	_ = next.(Model)

	if len(backend.permanent) != 1 {
		t.Fatalf("expected 1 permanent delete, got %d", len(backend.permanent))
	}
	_ = time.Millisecond
}
