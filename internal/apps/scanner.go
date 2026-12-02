package apps

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
)

// Config configures installed app and ~/Library scanning paths.
type Config struct {
	HomeDir       string
	AppDirs       []string
	SystemAppDirs []string
}

// DefaultConfig returns standard macOS app and user Library directories.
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
	}
}

// Artifact describes one ~/Library item linked to an app or orphan identifier.
type Artifact struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	SizeBytes int64  `json:"size_bytes"`
}

// AppInfo describes an installed macOS application and its ~/Library artifacts.
type AppInfo struct {
	Name       string     `json:"name"`
	BundleID   string     `json:"bundle_id"`
	Version    string     `json:"version"`
	BundlePath string     `json:"bundle_path"`
	BundleSize int64      `json:"bundle_size"`
	Artifacts  []Artifact `json:"artifacts"`
	TotalSize  int64      `json:"total_size"`
}

// OrphanGroup describes ~/Library artifacts with no matching installed app.
type OrphanGroup struct {
	Identifier string     `json:"identifier"`
	Artifacts  []Artifact `json:"artifacts"`
	TotalSize  int64      `json:"total_size"`
}

// ScanResult holds installed apps and orphaned ~/Library leftovers.
type ScanResult struct {
	Apps    []AppInfo     `json:"apps"`
	Orphans []OrphanGroup `json:"orphans"`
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

var nameMatchKinds = map[string]bool{
	"Application Support": true,
	"Caches":              true,
	"Logs":                true,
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
	HelperIDs  []string
	Version    string
	Path       string
	IsSystem   bool
}

// Scan discovers installed apps, matches ~/Library artifacts, and groups orphaned leftovers.
func Scan(ctx context.Context, cfg Config) (*ScanResult, error) {
	userBundles, extraSystem := discoverBundles(cfg.AppDirs, false)
	systemBundles, _ := discoverBundles(cfg.SystemAppDirs, true)
	systemBundles = append(systemBundles, extraSystem...)

	entries := indexLibraryEntries(cfg.HomeDir)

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
	}
	for _, b := range userBundles {
		addBundleIDs(b)
	}
	for _, b := range systemBundles {
		addBundleIDs(b)
	}

	// Claim system app entries first so system leftovers do not appear as orphans.
	for _, b := range systemBundles {
		for i := range entries {
			if matchesBundle(entries[i], b) {
				entries[i].Claimed = true
			}
		}
	}

	apps := make([]AppInfo, len(userBundles))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)

	// Measure bundle sizes and match artifacts for user apps.
	matchedIndices := make([][]int, len(userBundles))
	for i, b := range userBundles {
		for j := range entries {
			if matchesBundle(entries[j], b) {
				entries[j].Claimed = true
				matchedIndices[i] = append(matchedIndices[i], j)
			}
		}
	}

	// Measure sizes of all matched entries and app bundles in parallel.
	measureEntrySizes(ctx, entries, func(e *libraryEntry) bool {
		return e.Claimed
	})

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
			bundleSize := measureDirOrFile(ctx, bundle.Path)
			info := AppInfo{
				Name:       bundle.Name,
				BundleID:   bundle.BundleID,
				Version:    bundle.Version,
				BundlePath: bundle.Path,
				BundleSize: bundleSize,
				TotalSize:  bundleSize,
			}
			for _, ei := range matchedIndices[idx] {
				ent := entries[ei]
				art := Artifact{
					Path:      ent.Path,
					Kind:      ent.Kind,
					SizeBytes: ent.SizeBytes,
				}
				info.Artifacts = append(info.Artifacts, art)
				info.TotalSize += ent.SizeBytes
			}
			sortArtifacts(info.Artifacts)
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

	measureIndices(ctx, entries, orphanByIdx)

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
		Apps:    apps,
		Orphans: orphans,
	}, nil
}

func discoverBundles(dirs []string, isSystem bool) ([]discoveredBundle, []discoveredBundle) {
	var bundles []discoveredBundle
	var extraSystem []discoveredBundle
	seenPaths := make(map[string]struct{})

	var scanDir func(dir string, depth int)
	scanDir = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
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
			hid := strings.TrimSpace(hMeta.BundleID)
			if hid == "" {
				continue
			}
			lowerHID := strings.ToLower(hid)
			if _, ok := seenHelpers[lowerHID]; !ok {
				seenHelpers[lowerHID] = struct{}{}
				helperIDs = append(helperIDs, hid)
			}
		}
	}

	return discoveredBundle{
		Name:       name,
		Stem:       stem,
		Display:    meta.DisplayName,
		BundleName: meta.Name,
		BundleID:   strings.TrimSpace(meta.BundleID),
		HelperIDs:  helperIDs,
		Version:    strings.TrimSpace(meta.ShortVersion),
		Path:       bundlePath,
		IsSystem:   isSystem,
	}
}

func indexLibraryEntries(homeDir string) []libraryEntry {
	if homeDir == "" {
		return nil
	}
	libRoot := filepath.Join(homeDir, "Library")
	var out []libraryEntry
	for _, loc := range libraryLocations {
		dirPath := filepath.Join(libRoot, loc.RelPath)
		entries, err := os.ReadDir(dirPath)
		if err != nil {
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

func measureEntrySizes(ctx context.Context, entries []libraryEntry, pred func(*libraryEntry) bool) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i := range entries {
		if entries[i].Measured || !pred(&entries[i]) {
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
			entries[idx].SizeBytes = measureDirOrFile(ctx, entries[idx].Path)
			entries[idx].Measured = true
		}(i)
	}
	wg.Wait()
}

func measureIndices(ctx context.Context, entries []libraryEntry, idxMap map[int]string) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for idx := range idxMap {
		if entries[idx].Measured {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			entries[i].SizeBytes = measureDirOrFile(ctx, entries[i].Path)
			entries[i].Measured = true
		}(idx)
	}
	wg.Wait()
}

func measureDirOrFile(ctx context.Context, path string) int64 {
	res, err := scanner.Scan(ctx, path, scanner.ScanOptions{Workers: 2})
	if err != nil || res.Root == nil {
		return 0
	}
	return res.Root.AllocatedBytes
}

func sortArtifacts(arts []Artifact) {
	sort.Slice(arts, func(i, j int) bool {
		if arts[i].SizeBytes != arts[j].SizeBytes {
			return arts[i].SizeBytes > arts[j].SizeBytes
		}
		return arts[i].Path < arts[j].Path
	})
}
