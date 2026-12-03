package installers

import (
	"archive/zip"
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

func writeZipFixture(t *testing.T, path string, entries []string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, name := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("payload")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestScanInstallersFixturesAndZipInspection(t *testing.T) {
	home := t.TempDir()
	downloads := filepath.Join(home, "Downloads")
	hbDownloads := filepath.Join(home, "Library", "Caches", "Homebrew", "downloads")
	if err := os.MkdirAll(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hbDownloads, 0o755); err != nil {
		t.Fatal(err)
	}

	dmgPath := filepath.Join(downloads, "Tool.dmg")
	pkgPath := filepath.Join(hbDownloads, "Setup.pkg")
	if err := os.WriteFile(dmgPath, make([]byte, 16384), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pkgPath, make([]byte, 8192), 0o644); err != nil {
		t.Fatal(err)
	}

	appZipPath := filepath.Join(downloads, "MyApp.zip")
	writeZipFixture(t, appZipPath, []string{"MyApp.app/Contents/Info.plist", "MyApp.app/Contents/MacOS/MyApp"})

	normalZipPath := filepath.Join(downloads, "docs.zip")
	writeZipFixture(t, normalZipPath, []string{"notes/readme.md", "notes/data.csv"})

	corruptZipPath := filepath.Join(downloads, "broken.zip")
	if err := os.WriteFile(corruptZipPath, []byte("not-a-zip"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTime := time.Now().Add(-30 * 24 * time.Hour)
	for _, p := range []string{dmgPath, pkgPath, appZipPath, normalZipPath, corruptZipPath} {
		_ = os.Chtimes(p, oldTime, oldTime)
	}

	res, err := Scan(context.Background(), ScanOptions{
		HomeDir: home,
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	got := make(map[string]InstallerItem)
	for _, it := range res.Items {
		got[it.Path] = it
	}
	if len(got) != 3 {
		t.Fatalf("found %d installers, want 3 (dmg, pkg, app zip): %+v", len(got), res.Items)
	}
	if got[dmgPath].Kind != "dmg" || got[dmgPath].Source != "Downloads" {
		t.Fatalf("unexpected dmg item: %+v", got[dmgPath])
	}
	if got[pkgPath].Kind != "pkg" || got[pkgPath].Source != "Homebrew" {
		t.Fatalf("unexpected pkg item: %+v", got[pkgPath])
	}
	if got[appZipPath].Kind != "zip" {
		t.Fatalf("unexpected app zip item: %+v", got[appZipPath])
	}
	if _, ok := got[normalZipPath]; ok {
		t.Fatalf("non-installer zip matched unexpectedly")
	}
	if _, ok := got[corruptZipPath]; ok {
		t.Fatalf("corrupt zip matched unexpectedly")
	}

	// Clean dry-run and real Trash clean.
	backend := &mockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")
	dryRep, err := Clean(context.Background(), deleter, res.Items, CleanOptions{Mode: fsutil.ModeTrash, DryRun: true})
	if err != nil || dryRep.Failed != 0 || len(backend.trashed) != 0 {
		t.Fatalf("unexpected dry-run clean report: %+v err=%v", dryRep, err)
	}

	rep, err := Clean(context.Background(), deleter, res.Items[:1], CleanOptions{Mode: fsutil.ModeTrash})
	if err != nil || rep.Failed != 0 || len(backend.trashed) != 1 {
		t.Fatalf("unexpected clean report: %+v err=%v", rep, err)
	}
}
