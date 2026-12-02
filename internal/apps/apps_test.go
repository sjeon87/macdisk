package apps

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"howett.net/plist"
)

func writePlist(t *testing.T, path string, meta BundleMeta, format int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	enc := plist.NewEncoderForFormat(f, format)
	if err := enc.Encode(meta); err != nil {
		t.Fatal(err)
	}
}

func TestReadInfoPlistXMLAndBinary(t *testing.T) {
	dir := t.TempDir()
	xmlPath := filepath.Join(dir, "xml.plist")
	binPath := filepath.Join(dir, "bin.plist")

	want := BundleMeta{
		BundleID:     "com.example.Demo",
		Name:         "Demo",
		DisplayName:  "Demo App",
		ShortVersion: "1.2.3",
		Executable:   "Demo",
	}

	writePlist(t, xmlPath, want, plist.XMLFormat)
	writePlist(t, binPath, want, plist.BinaryFormat)

	for _, p := range []string{xmlPath, binPath} {
		got, err := ReadInfoPlist(p)
		if err != nil {
			t.Fatalf("ReadInfoPlist(%s) failed: %v", p, err)
		}
		if got != want {
			t.Fatalf("ReadInfoPlist(%s) = %+v, want %+v", p, got, want)
		}
	}
}

func TestScanAppsMatchingShortNameAndOrphans(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	appDir := filepath.Join(root, "Applications")
	sysAppDir := filepath.Join(root, "SystemApplications")

	// Installed user app "Demo" (4+ chars) + binary plist + embedded helper.
	demoBundle := filepath.Join(appDir, "Demo.app")
	writePlist(t, filepath.Join(demoBundle, "Contents", "Info.plist"), BundleMeta{
		BundleID:     "com.example.Demo",
		Name:         "Demo",
		ShortVersion: "2.0",
	}, plist.BinaryFormat)
	writePlist(t, filepath.Join(demoBundle, "Contents", "XPCServices", "DemoHelper.xpc", "Contents", "Info.plist"), BundleMeta{
		BundleID: "com.example.DemoHelper",
		Name:     "DemoHelper",
	}, plist.XMLFormat)
	if err := os.WriteFile(filepath.Join(demoBundle, "Contents", "binary"), make([]byte, 8192), 0o644); err != nil {
		t.Fatal(err)
	}

	// Short-named app "Go" (< 4 chars) to verify short-name false-positive guard.
	goBundle := filepath.Join(appDir, "Go.app")
	writePlist(t, filepath.Join(goBundle, "Contents", "Info.plist"), BundleMeta{
		BundleID:     "com.short.Go",
		Name:         "Go",
		ShortVersion: "1.0",
	}, plist.XMLFormat)

	// System app Safari.
	safariBundle := filepath.Join(sysAppDir, "Safari.app")
	writePlist(t, filepath.Join(safariBundle, "Contents", "Info.plist"), BundleMeta{
		BundleID: "com.apple.Safari",
		Name:     "Safari",
	}, plist.XMLFormat)

	lib := filepath.Join(home, "Library")
	mustWrite := func(rel string, size int) {
		p := filepath.Join(lib, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Artifacts for Demo.app.
	mustWrite(filepath.Join("Application Support", "Demo", "state.db"), 4096)
	mustWrite(filepath.Join("Caches", "com.example.Demo", "cache.bin"), 4096)
	mustWrite(filepath.Join("Caches", "com.example.DemoHelper", "helper.bin"), 4096)
	mustWrite(filepath.Join("Preferences", "com.example.Demo.plist"), 4096)
	mustWrite(filepath.Join("Preferences", "ByHost", "com.example.Demo.12345678-1234-1234-1234-1234567890AB.plist"), 4096)
	mustWrite(filepath.Join("Saved Application State", "com.example.Demo.savedState", "window.data"), 4096)
	mustWrite(filepath.Join("Group Containers", "group.com.example.Demo", "shared.db"), 4096)
	mustWrite(filepath.Join("Application Scripts", "6N38VWS5BX.com.example.Demo", "script.scpt"), 4096)

	// Unrelated "Go" folder must NOT attach to Go.app (< 4 chars).
	mustWrite(filepath.Join("Application Support", "Go", "unrelated.dat"), 4096)

	// Apple cache and Apple group script must NOT appear in orphans.
	mustWrite(filepath.Join("Caches", "com.apple.Safari", "Cache.db"), 4096)
	mustWrite(filepath.Join("Application Scripts", "group.com.apple.Maps", "map.scpt"), 4096)

	// User-authored LaunchAgent must NOT appear in orphans.
	mustWrite(filepath.Join("LaunchAgents", "com.user.customjob.plist"), 4096)

	// Empty 0-byte orphan stub must NOT appear in orphans.
	if err := os.MkdirAll(filepath.Join(lib, "Application Scripts", "com.empty.Orphan"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Orphaned leftover app artifacts.
	mustWrite(filepath.Join("Application Support", "com.removed.App", "data.db"), 8192)
	mustWrite(filepath.Join("Preferences", "com.removed.App.plist"), 4096)
	mustWrite(filepath.Join("Saved Application State", "com.removed.App.savedState", "data"), 4096)
	mustWrite(filepath.Join("Group Containers", "EQHXZ8M8AV.group.com.removed.Drive", "drive.db"), 4096)

	res, err := Scan(context.Background(), Config{
		HomeDir:       home,
		AppDirs:       []string{appDir},
		SystemAppDirs: []string{sysAppDir},
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	if len(res.Apps) != 2 {
		t.Fatalf("Apps count = %d, want 2", len(res.Apps))
	}

	var demoInfo, goInfo AppInfo
	for _, a := range res.Apps {
		switch a.BundleID {
		case "com.example.Demo":
			demoInfo = a
		case "com.short.Go":
			goInfo = a
		}
	}

	if len(demoInfo.Artifacts) != 8 {
		t.Fatalf("Demo artifacts = %d, want 8 (%+v)", len(demoInfo.Artifacts), demoInfo.Artifacts)
	}
	if len(goInfo.Artifacts) != 0 {
		t.Fatalf("Go.app (<4 chars) should not match folder 'Go', got %+v", goInfo.Artifacts)
	}

	if len(res.Orphans) != 2 {
		t.Fatalf("Orphans count = %d, want 2 (%+v)", len(res.Orphans), res.Orphans)
	}
	if res.Orphans[0].Identifier != "com.removed.App" {
		t.Fatalf("Orphan[0] identifier = %q, want com.removed.App", res.Orphans[0].Identifier)
	}
	if len(res.Orphans[0].Artifacts) != 3 {
		t.Fatalf("Orphan[0] artifacts = %d, want 3", len(res.Orphans[0].Artifacts))
	}
	if res.Orphans[1].Identifier != "com.removed.Drive" {
		t.Fatalf("Orphan[1] identifier = %q, want com.removed.Drive", res.Orphans[1].Identifier)
	}
}
