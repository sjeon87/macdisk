package projects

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

func writeFileAtTime(t *testing.T, path string, size int, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		_ = os.Chtimes(path, mod, mod)
	}
}

func setDirTimes(t *testing.T, root string, mod time.Time) {
	t.Helper()
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		} else {
			_ = os.Chtimes(p, mod, mod)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Chtimes(dirs[i], mod, mod)
	}
}

func findItemByPath(items []ArtifactItem, p string) (ArtifactItem, bool) {
	for _, it := range items {
		if it.Path == p {
			return it, true
		}
	}
	return ArtifactItem{}, false
}

func TestResolveProfilesAndMarkerMatching(t *testing.T) {
	if _, err := ResolveProfiles([]string{"does-not-exist"}); err == nil {
		t.Fatalf("expected error for unknown profile")
	}
	profs, err := ResolveProfiles([]string{"node,rust,python"})
	if err != nil || len(profs) != 3 {
		t.Fatalf("ResolveProfiles failed: profs=%+v err=%v", profs, err)
	}

	root := t.TempDir()
	now := time.Now()
	oldTime := now.Add(-30 * 24 * time.Hour)
	recentTime := now.Add(-2 * time.Hour)

	// 1. Stale Node project with node_modules and .next (nextTo package.json).
	nodeProj := filepath.Join(root, "Projects", "web-old")
	writeFileAtTime(t, filepath.Join(nodeProj, "package.json"), 128, oldTime)
	writeFileAtTime(t, filepath.Join(nodeProj, "node_modules", "pkg", "index.js"), 16384, oldTime)
	writeFileAtTime(t, filepath.Join(nodeProj, ".next", "cache.bin"), 8192, oldTime)
	setDirTimes(t, nodeProj, oldTime)

	// 2. Active Rust project (recent Cargo.toml).
	rustProj := filepath.Join(root, "Projects", "rust-active")
	writeFileAtTime(t, filepath.Join(rustProj, "Cargo.toml"), 64, recentTime)
	writeFileAtTime(t, filepath.Join(rustProj, "target", "debug", "app.o"), 16384, oldTime)
	setDirTimes(t, filepath.Join(rustProj, "target"), oldTime)
	_ = os.Chtimes(rustProj, recentTime, recentTime)

	// 3. Unrelated "target" and "venv" without markers must NOT match.
	decoyProj := filepath.Join(root, "Projects", "decoy")
	writeFileAtTime(t, filepath.Join(decoyProj, "target", "notes.txt"), 4096, oldTime)
	writeFileAtTime(t, filepath.Join(decoyProj, "venv", "readme.txt"), 4096, oldTime)
	setDirTimes(t, decoyProj, oldTime)

	// 4. Protected artifact containing nested .git and a .pem key file.
	gitArtifactProj := filepath.Join(root, "Projects", "with-nested-git")
	writeFileAtTime(t, filepath.Join(gitArtifactProj, "package.json"), 64, oldTime)
	writeFileAtTime(t, filepath.Join(gitArtifactProj, "node_modules", "mod", ".git", "HEAD"), 32, oldTime)
	writeFileAtTime(t, filepath.Join(gitArtifactProj, "node_modules", "mod", "index.js"), 8192, oldTime)
	setDirTimes(t, gitArtifactProj, oldTime)

	keyArtifactProj := filepath.Join(root, "Projects", "with-key")
	writeFileAtTime(t, filepath.Join(keyArtifactProj, "package.json"), 64, oldTime)
	writeFileAtTime(t, filepath.Join(keyArtifactProj, "node_modules", "deploy.pem"), 1024, oldTime)
	setDirTimes(t, keyArtifactProj, oldTime)

	// 5. Real Python .venv with pyvenv.cfg.
	pyProj := filepath.Join(root, "Projects", "py-old")
	writeFileAtTime(t, filepath.Join(pyProj, "pyproject.toml"), 64, oldTime)
	writeFileAtTime(t, filepath.Join(pyProj, ".venv", "pyvenv.cfg"), 64, oldTime)
	writeFileAtTime(t, filepath.Join(pyProj, ".venv", "lib", "site.py"), 8192, oldTime)
	setDirTimes(t, pyProj, oldTime)

	res, err := Scan(context.Background(), ScanOptions{
		Roots:    []string{filepath.Join(root, "Projects")},
		Profiles: []string{"node", "rust", "python"},
		Now:      now,
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	if _, ok := findItemByPath(res.Items, filepath.Join(decoyProj, "target")); ok {
		t.Fatalf("decoy target without Cargo.toml should not match")
	}
	if _, ok := findItemByPath(res.Items, filepath.Join(decoyProj, "venv")); ok {
		t.Fatalf("decoy venv without pyvenv.cfg should not match")
	}

	nm, ok := findItemByPath(res.Items, filepath.Join(nodeProj, "node_modules"))
	if !ok || nm.Active || nm.Protected || nm.Safety != SafetySafe {
		t.Fatalf("expected stale safe node_modules, got %+v", nm)
	}
	if _, ok := findItemByPath(res.Items, filepath.Join(nodeProj, ".next")); !ok {
		t.Fatalf("expected .next next to package.json")
	}
	if _, ok := findItemByPath(res.Items, filepath.Join(pyProj, ".venv")); !ok {
		t.Fatalf("expected .venv with pyvenv.cfg")
	}

	rustTarget, ok := findItemByPath(res.Items, filepath.Join(rustProj, "target"))
	if !ok || !rustTarget.Active || rustTarget.Safety != SafetyActive {
		t.Fatalf("expected active Rust target, got %+v", rustTarget)
	}

	nestedGitNM, ok := findItemByPath(res.Items, filepath.Join(gitArtifactProj, "node_modules"))
	if !ok || !nestedGitNM.Protected || nestedGitNM.Safety != SafetyProtected {
		t.Fatalf("expected protected nested .git node_modules, got %+v", nestedGitNM)
	}
	keyNM, ok := findItemByPath(res.Items, filepath.Join(keyArtifactProj, "node_modules"))
	if !ok || !keyNM.Protected || keyNM.Safety != SafetyProtected {
		t.Fatalf("expected protected key node_modules, got %+v", keyNM)
	}

	backend := &mockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, root, "")

	// Dry-run and active/protected skip behavior.
	dryRep, err := Clean(context.Background(), deleter, []ArtifactItem{nm, rustTarget, nestedGitNM}, CleanOptions{
		Mode:   fsutil.ModeTrash,
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("Clean dry-run failed: %v", err)
	}
	if dryRep.Skipped != 2 || len(backend.trashed) != 0 {
		t.Fatalf("unexpected dry-run clean report: %+v", dryRep)
	}

	// Real clean skips protected even when AllowActive is true.
	rep, err := Clean(context.Background(), deleter, []ArtifactItem{nm, rustTarget, nestedGitNM, keyNM}, CleanOptions{
		Mode:        fsutil.ModeTrash,
		AllowActive: true,
	})
	if err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if rep.Failed != 0 || rep.Skipped != 2 || len(backend.trashed) != 2 {
		t.Fatalf("unexpected clean report: %+v trashed=%v", rep, backend.trashed)
	}
	if _, err := os.Stat(nm.Path); !os.IsNotExist(err) {
		t.Fatalf("stale node_modules still exists")
	}
	if _, err := os.Stat(nestedGitNM.Path); err != nil {
		t.Fatalf("protected nested .git node_modules was deleted: %v", err)
	}
	if _, err := os.Stat(keyNM.Path); err != nil {
		t.Fatalf("protected key node_modules was deleted: %v", err)
	}
}
