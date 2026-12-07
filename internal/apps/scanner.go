package apps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
)

// Config configures installed app, ~/Library, and /Library scan paths.
type Config struct {
	HomeDir          string
	AppDirs          []string
	SystemAppDirs    []string
	SystemLibraryDir string
	ActiveCheck      fsutil.ActiveChecker
	AppGroupsReader  func(ctx context.Context, bundlePath string) ([]string, error)
}

// DefaultConfig returns standard macOS app, user Library, and system Library directories.
func DefaultConfig(homeDir string) Config {
	return Config{
		HomeDir: homeDir,
		AppDirs: []string{
			"/Applications",
			filepath.Join(homeDir, "Applications"),
		},
		SystemAppDirs: []string{
			"/System/Applications",
			"/System/Applications/Utilities",
		},
		SystemLibraryDir: "/Library",
	}
}

// Artifact describes one Library item linked to an app or orphan identifier.
type Artifact struct {
	Path       string   `json:"path"`
	Kind       string   `json:"kind"`
	SizeBytes  int64    `json:"size_bytes"`
	SharedWith []string `json:"shared_with,omitempty"`
}

// AppInfo describes an installed macOS application and its Library artifacts.
type AppInfo struct {
	Name            string     `json:"name"`
	BundleID        string     `json:"bundle_id"`
	Version         string     `json:"version"`
	Executable      string     `json:"executable,omitempty"`
	BundlePath      string     `json:"bundle_path"`
	BundleSize      int64      `json:"bundle_size"`
	Artifacts       []Artifact `json:"artifacts"`
	SharedArtifacts []Artifact `json:"shared_artifacts,omitempty"`
	SystemArtifacts []Artifact `json:"system_artifacts,omitempty"`
	TotalSize       int64      `json:"total_size"`
	Active          bool       `json:"active,omitempty"`
	ActiveReason    string     `json:"active_reason,omitempty"`
}

// OrphanGroup describes ~/Library artifacts with no matching installed app.
type OrphanGroup struct {
	Identifier string     `json:"identifier"`
	Artifacts  []Artifact `json:"artifacts"`
	TotalSize  int64      `json:"total_size"`
}

// ScanResult holds installed apps and orphaned ~/Library leftovers.
type ScanResult struct {
	Apps             []AppInfo     `json:"apps"`
	Orphans          []OrphanGroup `json:"orphans"`
	PermissionErrors int64         `json:"permission_errors,omitempty"`
}

type libraryLocation struct {
	Kind    string
	RelPath string
}

var libraryLocations = []libraryLocation{
	{Kind: "Application Support", RelPath: "Application Support"},
	{Kind: "Caches", RelPath: "Caches"},
	{Kind: "Preferences", RelPath: "Preferences"},
	{Kind: "Preferences/ByHost", RelPath: filepath.Join("Preferences", "ByHost")},
	{Kind: "Saved Application State", RelPath: "Saved Application State"},
	{Kind: "Logs", RelPath: "Logs"},
	{Kind: "Containers", RelPath: "Containers"},
	{Kind: "Group Containers", RelPath: "Group Containers"},
	{Kind: "HTTPStorages", RelPath: "HTTPStorages"},
	{Kind: "WebKit", RelPath: "WebKit"},
	{Kind: "Application Scripts", RelPath: "Application Scripts"},
	{Kind: "LaunchAgents", RelPath: "LaunchAgents"},
}

var systemLibraryLocations = []libraryLocation{
	{Kind: "System Application Support", RelPath: "Application Support"},
	{Kind: "System Caches", RelPath: "Caches"},
	{Kind: "System Preferences", RelPath: "Preferences"},
	{Kind: "System Logs", RelPath: "Logs"},
	{Kind: "System LaunchAgents", RelPath: "LaunchAgents"},
	{Kind: "System LaunchDaemons", RelPath: "LaunchDaemons"},
	{Kind: "PrivilegedHelperTools", RelPath: "PrivilegedHelperTools"},
}

var nameMatchKinds = map[string]bool{
	"Application Support":        true,
	"Caches":                     true,
	"Logs":                       true,
	"System Application Support": true,
	"System Caches":              true,
	"System Logs":                true,
}

var (
	reverseDNSRegex = regexp.MustCompile(`^[A-Za-z0-9-]+\.[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	byHostUUIDRegex = regexp.MustCompile(`\.[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)
	byHostHexRegex  = regexp.MustCompile(`\.[0-9A-Fa-f]{12,}$`)
	teamPrefixRegex = regexp.MustCompile(`^[A-Z0-9]{10}\.(.+)$`)
)

type libraryEntry struct {
	Name      string
	LowerName string
	Path      string
	Kind      string
	IsDir     bool
	SizeBytes int64
	Measured  bool
	Claimed   bool
}

type discoveredBundle struct {
	Name       string
	Stem       string
	Display    string
	BundleName string
	BundleID   string
	Executable string
	HelperIDs  []string
	AppGroups  []string
	Version    string
	Path       string
	IsSystem   bool
}

type sharedMatch struct {
	entryIdx   int
	sharedWith []string
}

// Scan discovers installed apps, matches Library artifacts, protects shared data, and groups orphans.
func Scan(ctx context.Context, cfg Config) (*ScanResult, error) {
	var permErrors atomic.Int64

	userBundles, extraSystem := discoverBundles(cfg.AppDirs, false, &permErrors)
	systemBundles, _ := discoverBundles(cfg.SystemAppDirs, true, &permErrors)
	systemBundles = append(systemBundles, extraSystem...)

	if err := populateAppGroups(ctx, userBundles, cfg.AppGroupsReader); err != nil {
		return nil, err
	}

	var entries []libraryEntry
	if strings.TrimSpace(cfg.HomeDir) != "" {
		entries = indexLibraryDir(filepath.Join(cfg.HomeDir, "Library"), libraryLocations, &permErrors)
	}

	installedIDs := make(map[string]struct{})
	addBundleIDs := func(b discoveredBundle) {
		if b.BundleID != "" {
			installedIDs[strings.ToLower(b.BundleID)] = struct{}{}
		}
		for _, hid := range b.HelperIDs {
			if hid != "" {
				installedIDs[strings.ToLower(hid)] = struct{}{}
			}
		}
		for _, g := range b.AppGroups {
			lg := strings.ToLower(strings.TrimSpace(g))
			if lg == "" {
				continue
			}
			installedIDs[lg] = struct{}{}
			if normID, ok := normalizeLibraryIdentifier("Group Containers", g); ok {
				installedIDs[strings.ToLower(normID)] = struct{}{}
			}
		}
	}
	for _, b := range userBundles {
		addBundleIDs(b)
	}
	for _, b := range systemBundles {
		addBundleIDs(b)
	}

	vendorApps := buildVendorApps(userBundles, systemBundles)

	// Claim system app entries first so system leftovers do not appear as orphans.
	claimedBySystem := make([]bool, len(entries))
	for _, b := range systemBundles {
		for j := range entries {
			if matchesBundle(entries[j], b) {
				claimedBySystem[j] = true
				entries[j].Claimed = true
			}
		}
	}

	matchedUserApps := make([][]int, len(entries))
	for i, b := range userBundles {
		for j := range entries {
			if matchesBundle(entries[j], b) {
				matchedUserApps[j] = append(matchedUserApps[j], i)
			}
		}
	}

	removableIndices := make([][]int, len(userBundles))
	sharedEntries := make([][]sharedMatch, len(userBundles))
	for j := range entries {
		owners := matchedUserApps[j]
		if claimedBySystem[j] {
			entries[j].Claimed = true
			for _, u := range owners {
				sharedWith := []string{"macOS System"}
				for _, other := range owners {
					if other != u && !containsFold(sharedWith, userBundles[other].Name) {
						sharedWith = append(sharedWith, userBundles[other].Name)
					}
				}
				sort.Strings(sharedWith)
				sharedEntries[u] = append(sharedEntries[u], sharedMatch{entryIdx: j, sharedWith: sharedWith})
			}
			continue
		}
		if len(owners) >= 2 {
			entries[j].Claimed = true
			for _, u := range owners {
				sharedWith := collectOtherOwnerNames(userBundles, owners, u)
				sharedEntries[u] = append(sharedEntries[u], sharedMatch{entryIdx: j, sharedWith: sharedWith})
			}
			continue
		}
		if len(owners) == 1 {
			entries[j].Claimed = true
			u := owners[0]
			if vOwners, shared := sharedVendorOwners(entries[j], userBundles[u], vendorApps); shared {
				sharedEntries[u] = append(sharedEntries[u], sharedMatch{entryIdx: j, sharedWith: vOwners})
			} else {
				removableIndices[u] = append(removableIndices[u], j)
			}
		}
	}

	// Measure sizes of all matched user entries (removable and shared) in parallel.
	measureEntrySizes(ctx, entries, func(e *libraryEntry) bool {
		return e.Claimed
	}, &permErrors)

	systemArtsByApp := scanSystemLibrary(ctx, cfg.SystemLibraryDir, systemBundles, userBundles, vendorApps, &permErrors)

	apps := make([]AppInfo, len(userBundles))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)

	for i, b := range userBundles {
		wg.Add(1)
		go func(idx int, bundle discoveredBundle) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			bundleSize := measureDirOrFile(ctx, bundle.Path, &permErrors)
			info := AppInfo{
				Name:            bundle.Name,
				BundleID:        bundle.BundleID,
				Version:         bundle.Version,
				Executable:      bundle.Executable,
				BundlePath:      bundle.Path,
				BundleSize:      bundleSize,
				TotalSize:       bundleSize,
				SystemArtifacts: systemArtsByApp[idx],
			}
			for _, ei := range removableIndices[idx] {
				ent := entries[ei]
				art := Artifact{
					Path:      ent.Path,
					Kind:      ent.Kind,
					SizeBytes: ent.SizeBytes,
				}
				info.Artifacts = append(info.Artifacts, art)
				info.TotalSize += ent.SizeBytes
			}
			for _, sm := range sharedEntries[idx] {
				ent := entries[sm.entryIdx]
				info.SharedArtifacts = append(info.SharedArtifacts, Artifact{
					Path:       ent.Path,
					Kind:       ent.Kind,
					SizeBytes:  ent.SizeBytes,
					SharedWith: sm.sharedWith,
				})
			}
			sortArtifacts(info.Artifacts)
			sortArtifacts(info.SharedArtifacts)
			sortArtifacts(info.SystemArtifacts)
			if reason, active := ActiveAppReason(info, cfg.ActiveCheck); active {
				info.Active = true
				info.ActiveReason = reason
			}
			apps[idx] = info
		}(i, b)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Identify orphan reverse-DNS entries and measure only those.
	orphanByIdx := make(map[int]string)
	for i := range entries {
		if entries[i].Claimed || entries[i].Kind == "LaunchAgents" {
			continue
		}
		id, ok := normalizeLibraryIdentifier(entries[i].Kind, entries[i].Name)
		if !ok {
			continue
		}
		lowerID := strings.ToLower(id)
		if isExcludedSystemOrFrameworkID(lowerID) {
			continue
		}
		if matchesAnyInstalledID(lowerID, installedIDs) {
			continue
		}
		orphanByIdx[i] = id
	}

	measureIndices(ctx, entries, orphanByIdx, &permErrors)

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	orphanGroupsMap := make(map[string]*OrphanGroup)
	for idx, id := range orphanByIdx {
		lowerID := strings.ToLower(id)
		grp, exists := orphanGroupsMap[lowerID]
		if !exists {
			grp = &OrphanGroup{Identifier: id}
			orphanGroupsMap[lowerID] = grp
		}
		ent := entries[idx]
		grp.Artifacts = append(grp.Artifacts, Artifact{
			Path:      ent.Path,
			Kind:      ent.Kind,
			SizeBytes: ent.SizeBytes,
		})
		grp.TotalSize += ent.SizeBytes
	}

	orphans := make([]OrphanGroup, 0, len(orphanGroupsMap))
	for _, grp := range orphanGroupsMap {
		if grp.TotalSize == 0 {
			continue
		}
		sortArtifacts(grp.Artifacts)
		orphans = append(orphans, *grp)
	}

	sort.Slice(apps, func(i, j int) bool {
		if apps[i].TotalSize != apps[j].TotalSize {
			return apps[i].TotalSize > apps[j].TotalSize
		}
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})

	sort.Slice(orphans, func(i, j int) bool {
		if orphans[i].TotalSize != orphans[j].TotalSize {
			return orphans[i].TotalSize > orphans[j].TotalSize
		}
		return strings.ToLower(orphans[i].Identifier) < strings.ToLower(orphans[j].Identifier)
	})

	return &ScanResult{
		Apps:             apps,
		Orphans:          orphans,
		PermissionErrors: permErrors.Load(),
	}, nil
}

// ActiveAppReason returns a running-process reason when app has an active process.
func ActiveAppReason(app AppInfo, checker fsutil.ActiveChecker) (string, bool) {
	if checker == nil {
		return "", false
	}
	if bc, ok := checker.(fsutil.BundleActiveChecker); ok {
		if proc, active := bc.ActiveBundle(app.BundlePath); active {
			return fmt.Sprintf("process %s is running", proc), true
		}
		return "", false
	}
	var names []string
	if exe := strings.TrimSpace(app.Executable); exe != "" {
		names = append(names, exe)
	}
	if name := strings.TrimSpace(app.Name); name != "" && !strings.EqualFold(name, app.Executable) {
		names = append(names, name)
	}
	if proc, active := checker.ActiveProcess(names); active {
		return fmt.Sprintf("process %s is running", proc), true
	}
	return "", false
}

func populateAppGroups(ctx context.Context, bundles []discoveredBundle, reader func(context.Context, string) ([]string, error)) error {
	if len(bundles) == 0 {
		return nil
	}
	if reader == nil {
		reader = defaultReadAppGroups
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i := range bundles {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			groups, err := reader(ctx, bundles[idx].Path)
			if err == nil && len(groups) > 0 {
				bundles[idx].AppGroups = groups
			}
		}(i)
	}
	wg.Wait()
	return ctx.Err()
}

func buildVendorApps(userBundles, systemBundles []discoveredBundle) map[string][]string {
	sets := make(map[string]map[string]struct{})
	add := func(b discoveredBundle) {
		parts := strings.Split(strings.ToLower(strings.TrimSpace(b.BundleID)), ".")
		if len(parts) < 3 || parts[0] == "" || parts[1] == "" {
			return
		}
		name := strings.TrimSpace(b.Name)
		if name == "" {
			return
		}
		prefix := parts[0] + "." + parts[1]
		if sets[prefix] == nil {
			sets[prefix] = make(map[string]struct{})
		}
		sets[prefix][name] = struct{}{}
	}
	for _, b := range userBundles {
		add(b)
	}
	for _, b := range systemBundles {
		add(b)
	}

	out := make(map[string][]string, len(sets))
	for prefix, names := range sets {
		list := make([]string, 0, len(names))
		for n := range names {
			list = append(list, n)
		}
		sort.Strings(list)
		out[prefix] = list
	}
	return out
}

func sharedVendorOwners(ent libraryEntry, b discoveredBundle, vendorApps map[string][]string) ([]string, bool) {
	if !nameMatchKinds[ent.Kind] {
		return nil, false
	}
	parts := strings.Split(strings.ToLower(strings.TrimSpace(b.BundleID)), ".")
	if len(parts) < 3 || parts[0] == "" || parts[1] == "" {
		return nil, false
	}
	if ent.LowerName != parts[1] {
		return nil, false
	}
	owners := vendorApps[parts[0]+"."+parts[1]]
	if len(owners) < 2 {
		return nil, false
	}
	var others []string
	for _, owner := range owners {
		if !strings.EqualFold(owner, b.Name) {
			others = append(others, owner)
		}
	}
	if len(others) == 0 {
		return nil, false
	}
	sort.Strings(others)
	return others, true
}

func collectOtherOwnerNames(bundles []discoveredBundle, owners []int, selfIdx int) []string {
	var out []string
	for _, other := range owners {
		if other == selfIdx {
			continue
		}
		name := strings.TrimSpace(bundles[other].Name)
		if name != "" && !containsFold(out, name) {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		for _, other := range owners {
			if other != selfIdx && bundles[other].BundleID != "" {
				out = append(out, bundles[other].BundleID)
			}
		}
	}
	sort.Strings(out)
	return out
}

func containsFold(items []string, target string) bool {
	for _, it := range items {
		if strings.EqualFold(it, target) {
			return true
		}
	}
	return false
}

func scanSystemLibrary(
	ctx context.Context,
	sysLibDir string,
	systemBundles []discoveredBundle,
	userBundles []discoveredBundle,
	vendorApps map[string][]string,
	permErrors *atomic.Int64,
) [][]Artifact {
	out := make([][]Artifact, len(userBundles))
	if strings.TrimSpace(sysLibDir) == "" || len(userBundles) == 0 {
		return out
	}

	sysEntries := indexLibraryDir(sysLibDir, systemLibraryLocations, permErrors)
	if len(sysEntries) == 0 {
		return out
	}

	sysMatchedUserApps := make([][]int, len(sysEntries))
	for j := range sysEntries {
		if id, ok := normalizeLibraryIdentifier(sysEntries[j].Kind, sysEntries[j].Name); ok {
			if isExcludedSystemOrFrameworkID(strings.ToLower(id)) {
				continue
			}
		}
		sysClaimed := false
		for _, sb := range systemBundles {
			if matchesBundle(sysEntries[j], sb) {
				sysClaimed = true
				break
			}
		}
		if sysClaimed {
			continue
		}
		for i, ub := range userBundles {
			if matchesBundle(sysEntries[j], ub) {
				sysMatchedUserApps[j] = append(sysMatchedUserApps[j], i)
			}
		}
		if len(sysMatchedUserApps[j]) > 0 {
			sysEntries[j].Claimed = true
		}
	}

	measureEntrySizes(ctx, sysEntries, func(e *libraryEntry) bool {
		return e.Claimed
	}, permErrors)

	for j := range sysEntries {
		owners := sysMatchedUserApps[j]
		if len(owners) == 0 {
			continue
		}
		ent := sysEntries[j]
		for _, u := range owners {
			var sharedWith []string
			if len(owners) >= 2 {
				sharedWith = collectOtherOwnerNames(userBundles, owners, u)
			} else if vOwners, shared := sharedVendorOwners(ent, userBundles[u], vendorApps); shared {
				sharedWith = vOwners
			}
			out[u] = append(out[u], Artifact{
				Path:       ent.Path,
				Kind:       ent.Kind,
				SizeBytes:  ent.SizeBytes,
				SharedWith: sharedWith,
			})
		}
	}
	return out
}

func discoverBundles(dirs []string, isSystem bool, permErrors *atomic.Int64) ([]discoveredBundle, []discoveredBundle) {
	var bundles []discoveredBundle
	var extraSystem []discoveredBundle
	seenPaths := make(map[string]struct{})

	var scanDir func(dir string, depth int)
	scanDir = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if isPermissionError(err) && permErrors != nil {
				permErrors.Add(1)
			}
			return
		}
		for _, entry := range entries {
			name := entry.Name()
			fullPath := filepath.Join(dir, name)
			if strings.HasSuffix(name, ".app") {
				if _, dup := seenPaths[fullPath]; dup {
					continue
				}
				seenPaths[fullPath] = struct{}{}
				if !isSystem && entry.Type()&os.ModeSymlink != 0 {
					if resolved, rerr := filepath.EvalSymlinks(fullPath); rerr == nil && strings.HasPrefix(resolved, "/System/") {
						extraSystem = append(extraSystem, loadBundle(resolved, name, true))
						continue
					}
				}
				bundles = append(bundles, loadBundle(fullPath, name, isSystem))
				continue
			}
			if depth < 1 && entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
				scanDir(fullPath, depth+1)
			}
		}
	}

	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		scanDir(dir, 0)
	}
	return bundles, extraSystem
}

var helperSubdirs = []string{
	filepath.Join("Contents", "Library", "LoginItems"),
	filepath.Join("Contents", "PlugIns"),
	filepath.Join("Contents", "XPCServices"),
	filepath.Join("Contents", "Helpers"),
	filepath.Join("Contents", "Frameworks"),
}

func loadBundle(bundlePath, dirName string, isSystem bool) discoveredBundle {
	stem := strings.TrimSuffix(dirName, ".app")
	meta, err := ReadInfoPlist(filepath.Join(bundlePath, "Contents", "Info.plist"))
	name := stem
	if err == nil {
		if meta.DisplayName != "" {
			name = meta.DisplayName
		} else if meta.Name != "" {
			name = meta.Name
		}
	}

	var helperIDs []string
	seenHelpers := make(map[string]struct{})
	addHelperID := func(raw string) {
		hid := strings.TrimSpace(raw)
		if hid == "" {
			return
		}
		lowerHID := strings.ToLower(hid)
		if _, ok := seenHelpers[lowerHID]; !ok {
			seenHelpers[lowerHID] = struct{}{}
			helperIDs = append(helperIDs, hid)
		}
	}

	for _, rel := range helperSubdirs {
		subDir := filepath.Join(bundlePath, rel)
		entries, rerr := os.ReadDir(subDir)
		if rerr != nil {
			continue
		}
		for _, entry := range entries {
			eName := entry.Name()
			if !strings.HasSuffix(eName, ".app") && !strings.HasSuffix(eName, ".appex") && !strings.HasSuffix(eName, ".xpc") {
				continue
			}
			hMeta, herr := ReadInfoPlist(filepath.Join(subDir, eName, "Contents", "Info.plist"))
			if herr != nil {
				continue
			}
			addHelperID(hMeta.BundleID)
		}
	}

	if entries, rerr := os.ReadDir(filepath.Join(bundlePath, "Contents", "Library", "LaunchServices")); rerr == nil {
		for _, entry := range entries {
			eName := entry.Name()
			if reverseDNSRegex.MatchString(eName) {
				addHelperID(eName)
			}
		}
	}
	for _, rel := range []string{
		filepath.Join("Contents", "Library", "LaunchDaemons"),
		filepath.Join("Contents", "Library", "LaunchAgents"),
	} {
		entries, rerr := os.ReadDir(filepath.Join(bundlePath, rel))
		if rerr != nil {
			continue
		}
		for _, entry := range entries {
			eName := entry.Name()
			if len(eName) <= len(".plist") || !strings.HasSuffix(strings.ToLower(eName), ".plist") {
				continue
			}
			stemID := eName[:len(eName)-len(".plist")]
			if reverseDNSRegex.MatchString(stemID) {
				addHelperID(stemID)
			}
		}
	}

	return discoveredBundle{
		Name:       name,
		Stem:       stem,
		Display:    meta.DisplayName,
		BundleName: meta.Name,
		BundleID:   strings.TrimSpace(meta.BundleID),
		Executable: strings.TrimSpace(meta.Executable),
		HelperIDs:  helperIDs,
		Version:    strings.TrimSpace(meta.ShortVersion),
		Path:       bundlePath,
		IsSystem:   isSystem,
	}
}

func indexLibraryDir(libRoot string, locs []libraryLocation, permErrors *atomic.Int64) []libraryEntry {
	if strings.TrimSpace(libRoot) == "" {
		return nil
	}
	var out []libraryEntry
	for _, loc := range locs {
		dirPath := filepath.Join(libRoot, loc.RelPath)
		entries, err := os.ReadDir(dirPath)
		if err != nil {
			if isPermissionError(err) && permErrors != nil {
				permErrors.Add(1)
			}
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == ".DS_Store" {
				continue
			}
			fullPath := filepath.Join(dirPath, name)
			meta, lerr := fsutil.Lstat(fullPath)
			if lerr != nil {
				if isPermissionError(lerr) && permErrors != nil {
					permErrors.Add(1)
				}
				continue
			}
			out = append(out, libraryEntry{
				Name:      name,
				LowerName: strings.ToLower(name),
				Path:      fullPath,
				Kind:      loc.Kind,
				IsDir:     meta.IsDir,
				SizeBytes: meta.AllocatedBytes,
				Measured:  !meta.IsDir,
			})
		}
	}
	return out
}

func matchesBundle(ent libraryEntry, b discoveredBundle) bool {
	bundleIDs := make([]string, 0, 1+len(b.HelperIDs))
	if b.BundleID != "" {
		bundleIDs = append(bundleIDs, strings.ToLower(b.BundleID))
	}
	for _, hid := range b.HelperIDs {
		if hid != "" {
			bundleIDs = append(bundleIDs, strings.ToLower(hid))
		}
	}

	ln := ent.LowerName
	for _, bid := range bundleIDs {
		if ln == bid ||
			ln == bid+".plist" ||
			ln == bid+".savedstate" ||
			ln == bid+".binarycookies" ||
			(strings.HasPrefix(ln, bid+".") && strings.HasSuffix(ln, ".plist")) {
			return true
		}
	}

	if ent.Kind == "Group Containers" {
		for _, g := range b.AppGroups {
			lg := strings.ToLower(strings.TrimSpace(g))
			if lg != "" && ln == lg {
				return true
			}
		}
	}

	if normID, ok := normalizeLibraryIdentifier(ent.Kind, ent.Name); ok {
		lowerNorm := strings.ToLower(normID)
		for _, bid := range bundleIDs {
			if lowerNorm == bid || strings.HasPrefix(lowerNorm, bid+".") {
				return true
			}
			if strings.Count(lowerNorm, ".") >= 2 && strings.HasPrefix(bid, lowerNorm+".") {
				return true
			}
		}
	}

	if !nameMatchKinds[ent.Kind] {
		return false
	}

	candidates := []string{b.Stem, b.Name, b.Display, b.BundleName}
	for _, cand := range candidates {
		c := strings.TrimSpace(cand)
		if len([]rune(c)) < 4 {
			continue
		}
		if ent.LowerName == strings.ToLower(c) {
			return true
		}
	}
	return false
}

func normalizeLibraryIdentifier(kind, name string) (string, bool) {
	trimmed := name
	lower := strings.ToLower(trimmed)

	switch {
	case strings.HasSuffix(lower, ".savedstate"):
		trimmed = trimmed[:len(trimmed)-len(".savedState")]
	case strings.HasSuffix(lower, ".binarycookies"):
		trimmed = trimmed[:len(trimmed)-len(".binarycookies")]
	case strings.HasSuffix(lower, ".plist"):
		trimmed = trimmed[:len(trimmed)-len(".plist")]
		if kind == "Preferences/ByHost" {
			trimmed = byHostUUIDRegex.ReplaceAllString(trimmed, "")
			trimmed = byHostHexRegex.ReplaceAllString(trimmed, "")
		}
	}

	for i := 0; i < 3; i++ {
		low := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(low, "group."):
			trimmed = trimmed[len("group."):]
		case strings.HasPrefix(low, "groups."):
			trimmed = trimmed[len("groups."):]
		case strings.HasPrefix(low, "systemgroup."):
			trimmed = trimmed[len("systemgroup."):]
		default:
			if matches := teamPrefixRegex.FindStringSubmatch(trimmed); len(matches) == 2 && strings.Count(matches[1], ".") >= 2 {
				trimmed = matches[1]
				continue
			}
			goto doneStrip
		}
	}
doneStrip:

	if !reverseDNSRegex.MatchString(trimmed) {
		return "", false
	}
	return trimmed, true
}

func isExcludedSystemOrFrameworkID(lowerID string) bool {
	return strings.HasPrefix(lowerID, "com.apple.") ||
		strings.HasPrefix(lowerID, "apple.") ||
		lowerID == "com.apple" ||
		strings.HasPrefix(lowerID, "is.workflow.") ||
		strings.HasPrefix(lowerID, "org.cups.") ||
		strings.HasPrefix(lowerID, "org.sparkle-project.")
}

func matchesAnyInstalledID(lowerID string, installedIDs map[string]struct{}) bool {
	if _, ok := installedIDs[lowerID]; ok {
		return true
	}
	hasThreeSegments := strings.Count(lowerID, ".") >= 2
	for bid := range installedIDs {
		if strings.HasPrefix(lowerID, bid+".") {
			return true
		}
		if hasThreeSegments && strings.HasPrefix(bid, lowerID+".") {
			return true
		}
	}
	return false
}

func measureEntrySizes(ctx context.Context, entries []libraryEntry, pred func(*libraryEntry) bool, permErrors *atomic.Int64) {
	measureEntriesByIndex(ctx, entries, func(i int) bool {
		return pred(&entries[i])
	}, permErrors)
}

func measureIndices(ctx context.Context, entries []libraryEntry, idxMap map[int]string, permErrors *atomic.Int64) {
	measureEntriesByIndex(ctx, entries, func(i int) bool {
		_, ok := idxMap[i]
		return ok
	}, permErrors)
}

func measureEntriesByIndex(ctx context.Context, entries []libraryEntry, pred func(int) bool, permErrors *atomic.Int64) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i := range entries {
		if entries[i].Measured || !pred(i) {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			entries[idx].SizeBytes = measureDirOrFile(ctx, entries[idx].Path, permErrors)
			entries[idx].Measured = true
		}(i)
	}
	wg.Wait()
}

func measureDirOrFile(ctx context.Context, path string, permErrors *atomic.Int64) int64 {
	res, err := scanner.Scan(ctx, path, scanner.ScanOptions{Workers: 2})
	if err != nil {
		if isPermissionError(err) && permErrors != nil {
			permErrors.Add(1)
		}
		return 0
	}
	if res == nil || res.Root == nil {
		return 0
	}
	if res.PermissionErrors > 0 && permErrors != nil {
		permErrors.Add(res.PermissionErrors)
	}
	return res.Root.AllocatedBytes
}

func isPermissionError(err error) bool {
	return os.IsPermission(err) || errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES)
}

func sortArtifacts(arts []Artifact) {
	sort.Slice(arts, func(i, j int) bool {
		if arts[i].SizeBytes != arts[j].SizeBytes {
			return arts[i].SizeBytes > arts[j].SizeBytes
		}
		return arts[i].Path < arts[j].Path
	})
}
