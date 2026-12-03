package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func writeSizedFile(t *testing.T, path string, size int, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

func findAgent(res *ScanResult, id string) (AgentSummary, bool) {
	for _, a := range res.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return AgentSummary{}, false
}

func TestScanAndCleanAgents(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	oldTime := now.Add(-45 * 24 * time.Hour)
	recentTime := now.Add(-10 * time.Minute)

	// Codex fixtures: session, archived session, cache, protected sqlite + auth.
	codexSess := filepath.Join(home, ".codex", "sessions", "2026", "11", "01", "rollout-old.jsonl")
	codexArch := filepath.Join(home, ".codex", "archived_sessions", "rollout-arch.jsonl")
	codexCacheFile := filepath.Join(home, ".codex", "cache", "tmp.bin")
	codexSQLite := filepath.Join(home, ".codex", "thread_history_1.sqlite")
	codexAuth := filepath.Join(home, ".codex", "auth.json")
	writeSizedFile(t, codexSess, 8192, oldTime)
	writeSizedFile(t, codexArch, 16384, oldTime)
	writeSizedFile(t, codexCacheFile, 8192, oldTime)
	writeSizedFile(t, codexSQLite, 32768, oldTime)
	writeSizedFile(t, codexAuth, 4096, oldTime)

	// Antigravity CLI fixtures: paired active UUID (<10m) and paired old UUID (45d).
	activeUUID := "11111111-1111-1111-1111-111111111111"
	oldUUID := "22222222-2222-2222-2222-222222222222"
	agRoot := filepath.Join(home, ".gemini", "antigravity-cli")
	writeSizedFile(t, filepath.Join(agRoot, "conversations", activeUUID+".db"), 8192, recentTime)
	writeSizedFile(t, filepath.Join(agRoot, "brain", activeUUID, "note.md"), 4096, recentTime)
	writeSizedFile(t, filepath.Join(agRoot, "conversations", oldUUID+".db"), 16384, oldTime)
	writeSizedFile(t, filepath.Join(agRoot, "conversations", oldUUID+".db-wal"), 4096, oldTime)
	writeSizedFile(t, filepath.Join(agRoot, "brain", oldUUID, "task.md"), 8192, oldTime)
	if err := os.Chtimes(filepath.Join(agRoot, "brain", oldUUID), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	writeSizedFile(t, filepath.Join(agRoot, "conversation_summaries.db"), 8192, oldTime)

	// Hermes fixtures: sessions.json preserved, request_dump cleanable, cache cleanable, state.db protected.
	hermesRoot := filepath.Join(home, ".hermes")
	hermesIndex := filepath.Join(hermesRoot, "sessions", "sessions.json")
	hermesDump := filepath.Join(hermesRoot, "sessions", "request_dump_1.json")
	hermesCacheFile := filepath.Join(hermesRoot, "cache", "item.log")
	hermesDB := filepath.Join(hermesRoot, "state.db")
	writeSizedFile(t, hermesIndex, 4096, oldTime)
	writeSizedFile(t, hermesDump, 8192, oldTime)
	writeSizedFile(t, hermesCacheFile, 16384, oldTime)
	writeSizedFile(t, hermesDB, 32768, oldTime)

	// Claude Code fixtures: project session + debug logs.
	claudeRoot := filepath.Join(home, ".claude")
	claudeProj := filepath.Join(claudeRoot, "projects", "demo", "s1.jsonl")
	claudeDebug := filepath.Join(claudeRoot, "debug", "dbg.log")
	writeSizedFile(t, claudeProj, 8192, oldTime)
	writeSizedFile(t, claudeDebug, 8192, oldTime)

	res, err := Scan(context.Background(), ScanOptions{
		HomeDir:      home,
		Now:          now,
		ActiveWindow: time.Hour,
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	if res.TotalProtected == 0 || res.TotalCleanable == 0 {
		t.Fatalf("expected non-zero cleanable and protected totals: %+v", res)
	}

	codexSum, ok := findAgent(res, "codex")
	if !ok || codexSum.SessionCount != 2 {
		t.Fatalf("unexpected codex summary: %+v", codexSum)
	}
	if codexSum.ProtectedBytes == 0 {
		t.Fatalf("expected non-zero ProtectedBytes for codex")
	}
	for _, it := range codexSum.Items {
		if it.PrimaryPath == codexSQLite || it.PrimaryPath == codexAuth {
			t.Fatalf("protected file leaked into codex Items: %s", it.PrimaryPath)
		}
	}

	agSum, ok := findAgent(res, "antigravity-cli")
	if !ok || agSum.SessionCount != 2 || agSum.ActiveCount != 1 {
		t.Fatalf("unexpected antigravity-cli summary: %+v", agSum)
	}

	var activeItem, oldItem SessionItem
	for _, it := range agSum.Items {
		if it.ID == "conv:"+activeUUID {
			activeItem = it
		} else if it.ID == "conv:"+oldUUID {
			oldItem = it
		}
	}
	if !activeItem.Active || activeItem.Safety != SafetyActive {
		t.Fatalf("expected active item to have SafetyActive: %+v", activeItem)
	}
	if oldItem.Active || len(oldItem.Paths) != 3 {
		t.Fatalf("expected old paired conversation to hold 3 paths, got %+v", oldItem)
	}

	hermesSum, ok := findAgent(res, "hermes")
	if !ok {
		t.Fatalf("missing hermes summary")
	}
	for _, it := range hermesSum.Items {
		if it.PrimaryPath == hermesIndex || it.PrimaryPath == hermesDB {
			t.Fatalf("hermes protected file leaked into Items: %+v", it)
		}
	}

	// Verify Clean skips active items and preserves parent dirs when DeleteChildren is true.
	backend := &mockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")

	rep, err := Clean(context.Background(), deleter, []SessionItem{activeItem, oldItem}, CleanOptions{
		Mode: fsutil.ModeTrash,
	})
	if err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if rep.Failed != 1 {
		t.Fatalf("expected 1 failed active item, got %d", rep.Failed)
	}
	if _, err := os.Stat(filepath.Join(agRoot, "conversations", activeUUID+".db")); err != nil {
		t.Fatalf("active session was removed")
	}
	if _, err := os.Stat(filepath.Join(agRoot, "brain", oldUUID)); !os.IsNotExist(err) {
		t.Fatalf("old paired brain dir still exists after Clean")
	}

	var codexCache SessionItem
	for _, it := range codexSum.Items {
		if it.ID == "cache" {
			codexCache = it
		}
	}
	rep, err = Clean(context.Background(), deleter, []SessionItem{codexCache}, CleanOptions{
		Mode: fsutil.ModeTrash,
	})
	if err != nil || rep.Failed != 0 {
		t.Fatalf("Clean codex cache failed: rep=%+v err=%v", rep, err)
	}
	if _, err := os.Stat(filepath.Dir(codexCacheFile)); err != nil {
		t.Fatalf("DeleteChildren removed parent directory: %v", err)
	}
	if _, err := os.Stat(codexCacheFile); !os.IsNotExist(err) {
		t.Fatalf("codex cache file still exists after Clean")
	}

	// Verify protected files remained untouched.
	for _, p := range []string{codexSQLite, codexAuth, hermesIndex, hermesDB} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("protected file %s missing after Clean: %v", p, err)
		}
	}
}
