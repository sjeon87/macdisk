package apps

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

type mockAppActiveChecker struct {
	procs map[string]bool
}

func (m mockAppActiveChecker) ActiveProcess(names []string) (string, bool) {
	for _, n := range names {
		if m.procs[n] {
			return n, true
		}
	}
	return "", false
}

func (mockAppActiveChecker) ActiveBrowserLock(string) (bool, string) {
	return false, ""
}

func TestScanSharedDataAppGroupsVendorAndSystemClaimed(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	appDir := filepath.Join(root, "Applications")
	sysAppDir := filepath.Join(root, "SystemApplications")

	makeApp := func(baseDir, dirName string, meta BundleMeta) string {
		bPath := filepath.Join(baseDir, dirName)
		writePlist(t, filepath.Join(bPath, "Contents", "Info.plist"), meta, plist.XMLFormat)
		if err := os.WriteFile(filepath.Join(bPath, "Contents", "binary"), make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
		return bPath
	}

	wordPath := makeApp(appDir, "Microsoft Word.app", BundleMeta{
		BundleID: "com.microsoft.Word",
		Name:     "Microsoft Word",
	})
	excelPath := makeApp(appDir, "Microsoft Excel.app", BundleMeta{
		BundleID: "com.microsoft.Excel",
		Name:     "Microsoft Excel",
	})
	ktmPath := makeApp(appDir, "Messenger.app", BundleMeta{
		BundleID: "com.example.Messenger",
		Name:     "Messenger",
	})
	makeApp(appDir, "SuiteOne.app", BundleMeta{
		BundleID: "com.suite.shared.one",
		Name:     "SuiteOne",
	})
	makeApp(appDir, "SuiteTwo.app", BundleMeta{
		BundleID: "com.suite.shared.two",
		Name:     "SuiteTwo",
	})
	makeApp(appDir, "Google.app", BundleMeta{
		BundleID: "com.google.Google",
		Name:     "Google",
	})
	makeApp(appDir, "Google Chrome.app", BundleMeta{
		BundleID: "com.google.Chrome",
		Name:     "Google Chrome",
	})
	makeApp(appDir, "SuiteUser.app", BundleMeta{
		BundleID: "com.vendor.suite.user",
		Name:     "SuiteUser",
	})
	makeApp(sysAppDir, "SuiteSystem.app", BundleMeta{
		BundleID: "com.vendor.suite.sys",
		Name:     "SuiteSystem",
	})

	lib := filepath.Join(home, "Library")
	mustWrite := func(rel string, size int) string {
		p := filepath.Join(lib, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	officeGroup := filepath.Join(lib, "Group Containers", "UBF8T346G9.Office")
	mustWrite(filepath.Join("Group Containers", "UBF8T346G9.Office", "shared.db"), 8192)
	ktmGroup := filepath.Join(lib, "Group Containers", "L75WVXX68A.KTM")
	mustWrite(filepath.Join("Group Containers", "L75WVXX68A.KTM", "ktm.db"), 4096)
	suitePrefixDir := filepath.Join(lib, "Group Containers", "group.com.suite.shared")
	mustWrite(filepath.Join("Group Containers", "group.com.suite.shared", "prefs.db"), 4096)
	googleVendorDir := filepath.Join(lib, "Application Support", "Google")
	mustWrite(filepath.Join("Application Support", "Google", "updater.dat"), 4096)
	sysClaimedDir := filepath.Join(lib, "Application Support", "com.vendor.suite")
	mustWrite(filepath.Join("Application Support", "com.vendor.suite", "shared.dat"), 4096)

	res, err := Scan(context.Background(), Config{
		HomeDir:       home,
		AppDirs:       []string{appDir},
		SystemAppDirs: []string{sysAppDir},
		AppGroupsReader: func(_ context.Context, bundlePath string) ([]string, error) {
			switch bundlePath {
			case wordPath, excelPath:
				return []string{"UBF8T346G9.Office"}, nil
			case ktmPath:
				return []string{"L75WVXX68A.KTM"}, nil
			default:
				return nil, nil
			}
		},
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	byID := make(map[string]AppInfo, len(res.Apps))
	for _, a := range res.Apps {
		byID[a.BundleID] = a
	}

	// Shared App Group across Word and Excel.
	word := byID["com.microsoft.Word"]
	if len(word.Artifacts) != 0 {
		t.Fatalf("Word removable artifacts = %+v, want none", word.Artifacts)
	}
	if len(word.SharedArtifacts) != 1 || word.SharedArtifacts[0].Path != officeGroup {
		t.Fatalf("Word shared artifacts = %+v, want %s", word.SharedArtifacts, officeGroup)
	}
	if !reflect.DeepEqual(word.SharedArtifacts[0].SharedWith, []string{"Microsoft Excel"}) {
		t.Fatalf("Word SharedWith = %+v, want [Microsoft Excel]", word.SharedArtifacts[0].SharedWith)
	}
	if word.TotalSize != word.BundleSize {
		t.Fatalf("Word TotalSize = %d, want BundleSize %d (exclude shared)", word.TotalSize, word.BundleSize)
	}

	// Exclusive App Group on Messenger.
	ktm := byID["com.example.Messenger"]
	if len(ktm.SharedArtifacts) != 0 {
		t.Fatalf("Messenger shared artifacts = %+v, want none", ktm.SharedArtifacts)
	}
	if len(ktm.Artifacts) != 1 || ktm.Artifacts[0].Path != ktmGroup {
		t.Fatalf("Messenger artifacts = %+v, want %s", ktm.Artifacts, ktmGroup)
	}

	// Shared 3-segment prefix across SuiteOne and SuiteTwo.
	s1 := byID["com.suite.shared.one"]
	if len(s1.Artifacts) != 0 || len(s1.SharedArtifacts) != 1 || s1.SharedArtifacts[0].Path != suitePrefixDir {
		t.Fatalf("SuiteOne artifacts=%+v shared=%+v, want shared %s", s1.Artifacts, s1.SharedArtifacts, suitePrefixDir)
	}
	if !reflect.DeepEqual(s1.SharedArtifacts[0].SharedWith, []string{"SuiteTwo"}) {
		t.Fatalf("SuiteOne SharedWith = %+v, want [SuiteTwo]", s1.SharedArtifacts[0].SharedWith)
	}

	// Shared vendor folder for Google.app + Google Chrome.app.
	google := byID["com.google.Google"]
	if len(google.Artifacts) != 0 {
		t.Fatalf("Google removable artifacts = %+v, want none", google.Artifacts)
	}
	if len(google.SharedArtifacts) != 1 || google.SharedArtifacts[0].Path != googleVendorDir {
		t.Fatalf("Google shared artifacts = %+v, want %s", google.SharedArtifacts, googleVendorDir)
	}
	if !reflect.DeepEqual(google.SharedArtifacts[0].SharedWith, []string{"Google Chrome"}) {
		t.Fatalf("Google SharedWith = %+v, want [Google Chrome]", google.SharedArtifacts[0].SharedWith)
	}

	// System-claimed entry matching a user app.
	suiteUser := byID["com.vendor.suite.user"]
	if len(suiteUser.Artifacts) != 0 {
		t.Fatalf("SuiteUser removable artifacts = %+v, want none", suiteUser.Artifacts)
	}
	if len(suiteUser.SharedArtifacts) != 1 || suiteUser.SharedArtifacts[0].Path != sysClaimedDir {
		t.Fatalf("SuiteUser shared artifacts = %+v, want %s", suiteUser.SharedArtifacts, sysClaimedDir)
	}
	if !reflect.DeepEqual(suiteUser.SharedArtifacts[0].SharedWith, []string{"macOS System"}) {
		t.Fatalf("SuiteUser SharedWith = %+v, want [macOS System]", suiteUser.SharedArtifacts[0].SharedWith)
	}

	if len(res.Orphans) != 0 {
		t.Fatalf("Orphans = %+v, want none", res.Orphans)
	}
}

func TestScanSystemLibraryActiveAndPermissionErrors(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	appDir := filepath.Join(root, "Applications")
	sysLib := filepath.Join(root, "SystemLibrary")

	dockerBundle := filepath.Join(appDir, "Docker.app")
	writePlist(t, filepath.Join(dockerBundle, "Contents", "Info.plist"), BundleMeta{
		BundleID:   "com.docker.docker",
		Name:       "Docker",
		Executable: "Docker",
	}, plist.XMLFormat)
	launchServiceTool := filepath.Join(dockerBundle, "Contents", "Library", "LaunchServices", "com.docker.vmnetd")
	if err := os.MkdirAll(filepath.Dir(launchServiceTool), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launchServiceTool, []byte("helper"), 0o755); err != nil {
		t.Fatal(err)
	}
	bundleDaemonPlist := filepath.Join(dockerBundle, "Contents", "Library", "LaunchDaemons", "com.docker.socket.plist")
	if err := os.MkdirAll(filepath.Dir(bundleDaemonPlist), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundleDaemonPlist, []byte("plist"), 0o644); err != nil {
		t.Fatal(err)
	}

	writeSys := func(rel string, size int) {
		p := filepath.Join(sysLib, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSys(filepath.Join("PrivilegedHelperTools", "com.docker.vmnetd"), 4096)
	writeSys(filepath.Join("LaunchDaemons", "com.docker.socket.plist"), 4096)
	writeSys(filepath.Join("Application Support", "Docker", "config.json"), 4096)
	// Apple entry must not attach.
	writeSys(filepath.Join("LaunchDaemons", "com.apple.example.plist"), 4096)

	// Unreadable ~/Library/WebKit directory to test PermissionErrors.
	restrictedDir := filepath.Join(home, "Library", "WebKit")
	if err := os.MkdirAll(restrictedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var restrictedActive bool
	if os.Geteuid() != 0 {
		if err := os.Chmod(restrictedDir, 0o000); err == nil {
			restrictedActive = true
			defer func() { _ = os.Chmod(restrictedDir, 0o755) }()
		}
	}

	res, err := Scan(context.Background(), Config{
		HomeDir:          home,
		AppDirs:          []string{appDir},
		SystemLibraryDir: sysLib,
		ActiveCheck:      mockAppActiveChecker{procs: map[string]bool{"Docker": true}},
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(res.Apps) != 1 {
		t.Fatalf("Apps count = %d, want 1", len(res.Apps))
	}

	docker := res.Apps[0]
	if !docker.Active || !strings.Contains(docker.ActiveReason, "Docker") {
		t.Fatalf("Docker Active=%t Reason=%q, want active", docker.Active, docker.ActiveReason)
	}
	if len(docker.Artifacts) != 0 {
		t.Fatalf("Docker removable artifacts = %+v, want none", docker.Artifacts)
	}
	if len(docker.SystemArtifacts) != 3 {
		t.Fatalf("Docker SystemArtifacts = %d, want 3 (%+v)", len(docker.SystemArtifacts), docker.SystemArtifacts)
	}
	if len(res.Orphans) != 0 {
		t.Fatalf("Orphans = %+v, want none", res.Orphans)
	}
	if restrictedActive && res.PermissionErrors == 0 {
		t.Fatalf("PermissionErrors = 0, want > 0 for unreadable dir")
	}
}
