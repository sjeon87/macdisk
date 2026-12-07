package fsutil

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type mockBackend struct {
	trashed   []string
	permanent []string
}

func (m *mockBackend) Trash(_ context.Context, path string) error {
	m.trashed = append(m.trashed, path)
	return os.RemoveAll(path)
}

func (m *mockBackend) PermanentDelete(ctx context.Context, path string) error {
	m.permanent = append(m.permanent, path)
	return MacBackend{}.PermanentDelete(ctx, path)
}

func TestSafeDeleterValidateTarget(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	for _, sub := range []string{"Library/Caches", "Desktop", "Documents", ".Trash"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	d := NewSafeDeleter(&mockBackend{}, home, "")

	blocked := []struct {
		path string
		mode DeleteMode
	}{
		{"", ModeTrash},
		{"   ", ModeTrash},
		{"/tmp/bad\x00path", ModeTrash},
		{"/", ModeTrash},
		{"/", ModePermanent},
		{"/System", ModeTrash},
		{"/System/Library/Fonts", ModePermanent},
		{"/System/Volumes/Data", ModeTrash},
		{"/Applications", ModeTrash},
		{"/Users", ModePermanent},
		{"/usr/bin/env", ModePermanent},
		{"/bin/sh", ModeTrash},
		{"/sbin/mount", ModeTrash},
		{"/dev/null", ModeTrash},
		{"/Volumes", ModeTrash},
		{home, ModeTrash},
		{filepath.Join(home, "Library"), ModeTrash},
		{filepath.Join(home, "Desktop"), ModeTrash},
		{filepath.Join(home, "Documents"), ModePermanent},
		{filepath.Join(home, ".Trash"), ModeTrash},
		{filepath.Join(home, ".Trash"), ModePermanent},
		{filepath.Join(home, ".Trash", "old.zip"), ModeTrash},
		{filepath.Join(home, ".ssh", "id_ed25519"), ModeTrash},
		{filepath.Join(home, ".gnupg", "pubring.kbx"), ModePermanent},
		{filepath.Join(home, ".aws", "credentials"), ModeTrash},
		{filepath.Join(home, ".kube", "config"), ModeTrash},
		{filepath.Join(home, "Library", "Keychains", "login.keychain-db"), ModePermanent},
		{filepath.Join(home, "proj", ".env"), ModeTrash},
		{filepath.Join(home, "proj", ".env.local"), ModeTrash},
		{filepath.Join(home, "proj", ".env.production"), ModeTrash},
		{filepath.Join(home, "proj", ".env.development"), ModeTrash},
		{filepath.Join(home, "proj", ".env.staging"), ModeTrash},
		{filepath.Join(home, "proj", ".npmrc"), ModeTrash},
		{filepath.Join(home, "proj", ".yarnrc"), ModeTrash},
		{filepath.Join(home, "proj", ".yarnrc.yml"), ModeTrash},
		{filepath.Join(home, "proj", ".pypirc"), ModeTrash},
		{filepath.Join(home, "proj", ".netrc"), ModeTrash},
		{filepath.Join(home, "Library", "Application Support", "com.apple.sharedfilelist", "com.apple.LSSharedFileList.FavoriteItems.sfl3"), ModeTrash},
		{filepath.Join(home, "Library", "Application Support", "com.apple.sharedfilelist", "FavoriteItems.sfl4"), ModePermanent},
		{filepath.Join(home, "proj", ".vscode", "settings.json"), ModeTrash},
		{filepath.Join(home, "proj", ".idea"), ModeTrash},
		{filepath.Join(home, "proj", ".zed", "settings.json"), ModeTrash},
		{filepath.Join(home, "proj", ".git"), ModeTrash},
		{filepath.Join(home, "proj", ".git", "HEAD"), ModePermanent},
	}

	for _, tc := range blocked {
		if _, err := d.ValidateTarget(tc.path, tc.mode); err == nil {
			t.Errorf("ValidateTarget(%q, %q) succeeded, want error", tc.path, tc.mode)
		}
	}

	allowed := []struct {
		path string
		mode DeleteMode
	}{
		{filepath.Join(home, "Library", "Caches", "demo.app"), ModeTrash},
		{filepath.Join(home, ".Trash", "old.zip"), ModePermanent},
		{filepath.Join(home, ".Trash", ".env"), ModePermanent},
		{filepath.Join(home, ".Trash", "old-repo", ".git"), ModePermanent},
		{filepath.Join(home, "proj", ".env.example"), ModeTrash},
		{filepath.Join(home, "proj", ".env.sample"), ModeTrash},
		{filepath.Join(home, "proj", ".env.template"), ModeTrash},
		{filepath.Join(home, "proj", "node_modules"), ModeTrash},
	}

	for _, tc := range allowed {
		if _, err := d.ValidateTarget(tc.path, tc.mode); err != nil {
			t.Errorf("ValidateTarget(%q, %q) failed: %v", tc.path, tc.mode, err)
		}
	}
}

func TestSafeDeleterSymlinkBypassBlocked(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, "Library"), 0o755); err != nil {
		t.Fatal(err)
	}

	linkParent := filepath.Join(root, "alias")
	if err := os.Symlink("/System", linkParent); err != nil {
		t.Fatal(err)
	}

	d := NewSafeDeleter(&mockBackend{}, home, "")
	if _, err := d.ValidateTarget(filepath.Join(linkParent, "Library"), ModePermanent); err == nil {
		t.Fatal("ValidateTarget allowed symlink traversal into /System")
	}
}

func TestSafeDeleterDryRunAndDelete(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	cacheDir := filepath.Join(home, "Library", "Caches", "appcache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	targetFile := filepath.Join(cacheDir, "blob.dat")
	if err := os.WriteFile(targetFile, make([]byte, 8192), 0o644); err != nil {
		t.Fatal(err)
	}

	historyPath := filepath.Join(root, "state", "history.jsonl")
	backend := &mockBackend{}
	d := NewSafeDeleter(backend, home, historyPath)

	rec, err := d.Delete(context.Background(), targetFile, ModeTrash, true)
	if err != nil {
		t.Fatalf("dry-run Delete failed: %v", err)
	}
	if !rec.DryRun {
		t.Fatalf("DryRun = false, want true")
	}
	if _, err := os.Stat(targetFile); err != nil {
		t.Fatalf("dry-run removed file: %v", err)
	}
	if len(backend.trashed) != 0 {
		t.Fatalf("dry-run called Trash backend")
	}

	rec, err = d.Delete(context.Background(), targetFile, ModeTrash, false)
	if err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if rec.DryRun {
		t.Fatalf("DryRun = true, want false")
	}
	if _, err := os.Stat(targetFile); !os.IsNotExist(err) {
		t.Fatalf("targetFile still exists after Delete")
	}
	if len(backend.trashed) != 1 {
		t.Fatalf("backend.trashed count = %d, want 1", len(backend.trashed))
	}

	data, err := os.ReadFile(historyPath)
	if err != nil {
		t.Fatalf("read history failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("history lines = %d, want 2", len(lines))
	}
	var parsed DeleteRecord
	if err := json.Unmarshal([]byte(lines[1]), &parsed); err != nil {
		t.Fatalf("unmarshal history failed: %v", err)
	}
	if parsed.Mode != ModeTrash || parsed.DryRun {
		t.Fatalf("unexpected history record: %+v", parsed)
	}
}

func TestPermanentDeleteReadOnlyTree(t *testing.T) {
	root := t.TempDir()
	lockedDir := filepath.Join(root, "gomod")
	subDir := filepath.Join(lockedDir, "pkg@v1.0.0")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lockedFile := filepath.Join(subDir, "mod.go")
	if err := os.WriteFile(lockedFile, []byte("package mod\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(subDir, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockedDir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Chmod(lockedDir, 0o755)
		_ = os.Chmod(subDir, 0o755)
	}()

	d := NewSafeDeleter(&mockBackend{}, filepath.Join(root, "home"), "")
	if _, err := d.Delete(context.Background(), lockedDir, ModePermanent, false); err != nil {
		t.Fatalf("PermanentDelete read-only tree failed: %v", err)
	}
	if _, err := os.Stat(lockedDir); !os.IsNotExist(err) {
		t.Fatalf("lockedDir still exists after PermanentDelete")
	}
}

func TestVolumeInfoAndLstat(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.bin")
	if err := os.WriteFile(file, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	meta, err := Lstat(file)
	if err != nil {
		t.Fatalf("Lstat failed: %v", err)
	}
	if !meta.IsRegular || meta.IsDir || meta.IsSymlink {
		t.Fatalf("unexpected flags in FileMeta: %+v", meta)
	}
	if meta.ApparentBytes != 4096 {
		t.Fatalf("ApparentBytes = %d, want 4096", meta.ApparentBytes)
	}

	vol, err := VolumeInfo(dir)
	if err != nil {
		t.Fatalf("VolumeInfo failed: %v", err)
	}
	if vol.TotalBytes == 0 {
		t.Fatalf("VolumeInfo TotalBytes = 0")
	}
}

func TestMacBackendTrashFinderFallback(t *testing.T) {
	realMacErr := `2026-12-07 12:12:32.345 trash[87140:58599444] # Error attempting to move /Applications/Admin.app to the trash folder, Error Domain=NSCocoaErrorDomain Code=513 "“Admin.app” couldn` + "\u2019" + `t be moved to the trash because you don` + "\u2019" + `t have permission to access it." UserInfo={NSUnderlyingError=0x778cc68930 {Error Domain=NSOSStatusErrorDomain Code=-5000 "afpAccessDenied: Insufficient access privileges for operation"}}`

	t.Run("trash succeeds without Finder", func(t *testing.T) {
		var trashCalls, finderCalls int
		b := MacBackend{
			hasTrash:      func() bool { return true },
			isInteractive: func() bool { return true },
			runTrash: func(_ context.Context, _ string) (string, error) {
				trashCalls++
				return "", nil
			},
			runFinder: func(_ context.Context, _ string) (string, error) {
				finderCalls++
				return "", nil
			},
		}
		if err := b.Trash(context.Background(), "/Applications/Demo.app"); err != nil {
			t.Fatalf("Trash failed: %v", err)
		}
		if trashCalls != 1 || finderCalls != 0 {
			t.Fatalf("calls trash=%d finder=%d, want 1 and 0", trashCalls, finderCalls)
		}
	})

	t.Run("permission error triggers Finder fallback when interactive", func(t *testing.T) {
		var finderCalls int
		var hadDeadline bool
		b := MacBackend{
			hasTrash:      func() bool { return true },
			isInteractive: func() bool { return true },
			runTrash: func(_ context.Context, _ string) (string, error) {
				return realMacErr, errors.New("exit status 5")
			},
			runFinder: func(ctx context.Context, _ string) (string, error) {
				finderCalls++
				_, hadDeadline = ctx.Deadline()
				return "", nil
			},
		}
		if err := b.Trash(context.Background(), "/Applications/Admin.app"); err != nil {
			t.Fatalf("Trash failed: %v", err)
		}
		if finderCalls != 1 || !hadDeadline {
			t.Fatalf("finderCalls=%d hadDeadline=%t, want 1 and true", finderCalls, hadDeadline)
		}
	})

	t.Run("permission error in non-interactive mode skips Finder", func(t *testing.T) {
		var finderCalls int
		b := MacBackend{
			hasTrash:      func() bool { return true },
			isInteractive: func() bool { return false },
			runTrash: func(_ context.Context, _ string) (string, error) {
				return realMacErr, errors.New("exit status 5")
			},
			runFinder: func(_ context.Context, _ string) (string, error) {
				finderCalls++
				return "", nil
			},
		}
		err := b.Trash(context.Background(), "/Applications/Admin.app")
		if err == nil {
			t.Fatal("expected error in non-interactive mode")
		}
		if finderCalls != 0 {
			t.Fatalf("finderCalls = %d, want 0", finderCalls)
		}
		if !strings.Contains(err.Error(), "interactive terminal") {
			t.Fatalf("error = %q, want mention of interactive terminal", err.Error())
		}
	})

	t.Run("DisableFinderFallback skips Finder", func(t *testing.T) {
		var finderCalls int
		b := MacBackend{
			DisableFinderFallback: true,
			hasTrash:              func() bool { return true },
			isInteractive:         func() bool { return true },
			runTrash: func(_ context.Context, _ string) (string, error) {
				return realMacErr, errors.New("exit status 5")
			},
			runFinder: func(_ context.Context, _ string) (string, error) {
				finderCalls++
				return "", nil
			},
		}
		if err := b.Trash(context.Background(), "/Applications/Admin.app"); err == nil {
			t.Fatal("expected error when fallback disabled")
		}
		if finderCalls != 0 {
			t.Fatalf("finderCalls = %d, want 0", finderCalls)
		}
	})

	t.Run("non-permission error skips Finder", func(t *testing.T) {
		var finderCalls int
		b := MacBackend{
			hasTrash:      func() bool { return true },
			isInteractive: func() bool { return true },
			runTrash: func(_ context.Context, _ string) (string, error) {
				return "No such file or directory", errors.New("exit status 1")
			},
			runFinder: func(_ context.Context, _ string) (string, error) {
				finderCalls++
				return "", nil
			},
		}
		if err := b.Trash(context.Background(), "/Applications/Missing.app"); err == nil {
			t.Fatal("expected error for non-permission failure")
		}
		if finderCalls != 0 {
			t.Fatalf("finderCalls = %d, want 0", finderCalls)
		}
	})

	t.Run("missing trash binary calls Finder directly", func(t *testing.T) {
		var trashCalls, finderCalls int
		b := MacBackend{
			hasTrash:      func() bool { return false },
			isInteractive: func() bool { return false },
			runTrash: func(_ context.Context, _ string) (string, error) {
				trashCalls++
				return "", nil
			},
			runFinder: func(_ context.Context, _ string) (string, error) {
				finderCalls++
				return "", nil
			},
		}
		if err := b.Trash(context.Background(), "/Applications/Demo.app"); err != nil {
			t.Fatalf("Trash failed: %v", err)
		}
		if trashCalls != 0 || finderCalls != 1 {
			t.Fatalf("calls trash=%d finder=%d, want 0 and 1", trashCalls, finderCalls)
		}
	})
}
