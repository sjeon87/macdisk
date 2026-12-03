package projects

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
)

const (
	defaultActiveWindow  = 7 * 24 * time.Hour
	defaultRootMaxDepth  = 6
	explicitRootMaxDepth = 8
)

// SafetyLevel describes removal safety for a project artifact folder.
type SafetyLevel string

const (
	SafetySafe      SafetyLevel = "safe"
	SafetyCaution   SafetyLevel = "caution"
	SafetyActive    SafetyLevel = "active"
	SafetyProtected SafetyLevel = "protected"
)

// ArtifactItem describes one detected project build or dependency directory.
type ArtifactItem struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Path           string        `json:"path"`
	ProjectPath    string        `json:"project_path"`
	ProjectName    string        `json:"project_name"`
	ProfileID      string        `json:"profile_id"`
	Profiles       []string      `json:"profiles,omitempty"`
	Safety         SafetyLevel   `json:"safety"`
	SizeBytes      int64         `json:"size_bytes"`
	FileCount      int64         `json:"file_count"`
	ModTime        time.Time     `json:"mod_time"`
	ProjectModTime time.Time     `json:"project_mod_time"`
	Age            time.Duration `json:"age"`
	Active         bool          `json:"active"`
	Protected      bool          `json:"protected"`
	ProtectReason  string        `json:"protect_reason,omitempty"`
	Note           string        `json:"note,omitempty"`
}

// ProjectGroup aggregates detected artifacts under one project folder.
type ProjectGroup struct {
	ProjectPath string         `json:"project_path"`
	ProjectName string         `json:"project_name"`
	ModTime     time.Time      `json:"mod_time"`
	Age         time.Duration  `json:"age"`
	TotalBytes  int64          `json:"total_bytes"`
	Items       []ArtifactItem `json:"items"`
}

// ScanOptions configures project artifact discovery.
type ScanOptions struct {
	HomeDir      string
	Roots        []string
	Profiles     []string
	MinSize      int64
	MinAge       time.Duration
	MaxDepth     int
	ActiveWindow time.Duration
	Now          time.Time
	Workers      int
}

// ScanResult holds detected project artifact directories and summary counts.
type ScanResult struct {
	Roots          []string       `json:"roots"`
	Profiles       []string       `json:"profiles"`
	Items          []ArtifactItem `json:"items"`
	Projects       []ProjectGroup `json:"projects"`
	TotalBytes     int64          `json:"total_bytes"`
	CleanableBytes int64          `json:"cleanable_bytes"`
	TotalCount     int            `json:"total_count"`
	ProtectedCount int            `json:"protected_count"`
	ActiveCount    int            `json:"active_count"`
}

// CleanOptions configures project artifact removal.
type CleanOptions struct {
	Mode        fsutil.DeleteMode
	DryRun      bool
	AllowActive bool
}

// CleanResult stores the removal result for one project artifact directory.
type CleanResult struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	DryRun     bool   `json:"dry_run"`
	Skipped    bool   `json:"skipped,omitempty"`
	SkipReason string `json:"skip_reason,omitempty"`
	Error      string `json:"error,omitempty"`
}

// CleanReport summarizes a project artifact cleanup run.
type CleanReport struct {
	Results    []CleanResult `json:"results"`
	FreedBytes int64         `json:"freed_bytes"`
	Skipped    int           `json:"skipped,omitempty"`
	Failed     int           `json:"failed"`
}

var defaultRootNames = []string{
	"Projects",
	"projects",
	"sw-projects",
	"Developer",
	"dev",
	"Code",
	"code",
	"GitHub",
	"workspace",
	"work",
	"src",
}

var globalIgnoreDirs = map[string]struct{}{
	".git":         {},
	".svn":         {},
	".hg":          {},
	".Trash":       {},
	"Library":      {},
	".nvm":         {},
	".rustup":      {},
	".pyenv":       {},
	".rbenv":       {},
	".asdf":        {},
	".bun":         {},
	".cargo":       {},
	".cache":       {},
	".vscode":      {},
	".idea":        {},
	"Applications": {},
}

// DefaultRoots returns existing, deduplicated project scan directories under homeDir.
func DefaultRoots(homeDir string) []string {
	if strings.TrimSpace(homeDir) == "" {
		return nil
	}
	candidates := make([]string, 0, len(defaultRootNames))
	for _, name := range defaultRootNames {
		candidates = append(candidates, filepath.Join(homeDir, name))
	}
	return normalizeExistingRoots(candidates)
}

func normalizeExistingRoots(paths []string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		abs, err := filepath.Abs(filepath.Clean(trimmed))
		if err != nil {
			continue
		}
		info, statErr := os.Stat(abs)
		if statErr != nil || !info.IsDir() {
			continue
		}
		key := abs
		if resolved, rerr := filepath.EvalSymlinks(abs); rerr == nil {
			key = resolved
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, abs)
	}
	return out
}

type ruleEntry struct {
	profileID string
	rule      TargetRule
}

type ruleIndex map[string][]ruleEntry

func buildRuleIndex(profiles []Profile) ruleIndex {
	idx := make(ruleIndex)
	for _, p := range profiles {
		for _, r := range p.Rules {
			idx[r.Name] = append(idx[r.Name], ruleEntry{
				profileID: p.ID,
				rule:      r,
			})
		}
	}
	return idx
}

type candidateMatch struct {
	name        string
	path        string
	projectPath string
	profileID   string
	profiles    []string
	caution     bool
	note        string
}

// Scan searches project roots for rebuildable build and dependency folders.
func Scan(ctx context.Context, opts ScanOptions) (*ScanResult, error) {
	home := opts.HomeDir
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	activeWindow := opts.ActiveWindow
	if activeWindow <= 0 {
		activeWindow = defaultActiveWindow
	}

	profiles, err := ResolveProfiles(opts.Profiles)
	if err != nil {
		return nil, err
	}
	profileIDs := make([]string, 0, len(profiles))
	for _, p := range profiles {
		profileIDs = append(profileIDs, p.ID)
	}

	var roots []string
	maxDepth := opts.MaxDepth
	if len(opts.Roots) > 0 {
		roots = normalizeExistingRoots(opts.Roots)
		if maxDepth <= 0 {
			maxDepth = explicitRootMaxDepth
		}
	} else {
		roots = DefaultRoots(home)
		if maxDepth <= 0 {
			maxDepth = defaultRootMaxDepth
		}
	}

	res := &ScanResult{
		Roots:    roots,
		Profiles: profileIDs,
	}
	if len(roots) == 0 {
		return res, nil
	}

	idx := buildRuleIndex(profiles)
	matches, err := discoverMatches(ctx, roots, maxDepth, idx)
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return res, nil
	}

	// Build per-project artifact name map so activity measurement ignores artifact dirs.
	projectArtifacts := make(map[string]map[string]bool)
	for _, m := range matches {
		set, ok := projectArtifacts[m.projectPath]
		if !ok {
			set = make(map[string]bool)
			projectArtifacts[m.projectPath] = set
		}
		set[m.name] = true
	}

	// Measure project activity timestamps once per unique project path.
	projectModTimes := make(map[string]time.Time, len(projectArtifacts))
	for projPath, skipNames := range projectArtifacts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		projectModTimes[projPath] = measureProjectModTime(projPath, skipNames)
	}

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
		if workers < 2 {
			workers = 2
		}
		if workers > 6 {
			workers = 6
		}
	}

	measured := make([]*ArtifactItem, len(matches))
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)

	for i, m := range matches {
		wg.Add(1)
		go func(slot int, cand candidateMatch) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			item, ok := measureCandidate(ctx, cand, projectModTimes[cand.projectPath], now, activeWindow)
			if ok {
				measured[slot] = &item
			}
		}(i, m)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	groupMap := make(map[string]*ProjectGroup)
	for _, it := range measured {
		if it == nil {
			continue
		}
		if opts.MinSize > 0 && it.SizeBytes < opts.MinSize {
			continue
		}
		if opts.MinAge > 0 && it.Age < opts.MinAge {
			continue
		}

		res.Items = append(res.Items, *it)
		res.TotalBytes += it.SizeBytes
		res.TotalCount++
		if it.Protected {
			res.ProtectedCount++
		} else {
			if it.Active {
				res.ActiveCount++
			} else {
				res.CleanableBytes += it.SizeBytes
			}
		}

		grp, exists := groupMap[it.ProjectPath]
		if !exists {
			grp = &ProjectGroup{
				ProjectPath: it.ProjectPath,
				ProjectName: it.ProjectName,
				ModTime:     it.ProjectModTime,
				Age:         it.Age,
			}
			groupMap[it.ProjectPath] = grp
		}
		grp.Items = append(grp.Items, *it)
		grp.TotalBytes += it.SizeBytes
	}

	sortItems(res.Items)

	res.Projects = make([]ProjectGroup, 0, len(groupMap))
	for _, grp := range groupMap {
		sortItems(grp.Items)
		res.Projects = append(res.Projects, *grp)
	}
	sort.Slice(res.Projects, func(i, j int) bool {
		if res.Projects[i].TotalBytes != res.Projects[j].TotalBytes {
			return res.Projects[i].TotalBytes > res.Projects[j].TotalBytes
		}
		return res.Projects[i].ProjectPath < res.Projects[j].ProjectPath
	})

	return res, nil
}

// Clean removes selected project artifact directories with SafeDeleter.
func Clean(ctx context.Context, deleter *fsutil.SafeDeleter, items []ArtifactItem, opts CleanOptions) (CleanReport, error) {
	var report CleanReport
	if deleter == nil {
		return report, fmt.Errorf("deleter is nil")
	}

	mode := opts.Mode
	if mode == "" {
		mode = fsutil.ModeTrash
	}

	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if it.Protected {
			reason := it.ProtectReason
			if reason == "" {
				reason = "protected artifact contents"
			}
			report.Results = append(report.Results, CleanResult{
				Path:       it.Path,
				DryRun:     opts.DryRun,
				Skipped:    true,
				SkipReason: reason,
			})
			report.Skipped++
			continue
		}
		if it.Active && !opts.AllowActive {
			report.Results = append(report.Results, CleanResult{
				Path:       it.Path,
				DryRun:     opts.DryRun,
				Skipped:    true,
				SkipReason: "active project (<7d old)",
			})
			report.Skipped++
			continue
		}

		rec, err := deleter.Delete(ctx, it.Path, mode, opts.DryRun)
		res := CleanResult{
			Path:   it.Path,
			Bytes:  rec.Bytes,
			DryRun: opts.DryRun,
		}
		if err != nil {
			res.Error = err.Error()
			report.Failed++
		} else {
			report.FreedBytes += rec.Bytes
		}
		report.Results = append(report.Results, res)
	}

	return report, nil
}

func discoverMatches(ctx context.Context, roots []string, maxDepth int, idx ruleIndex) ([]candidateMatch, error) {
	var matches []candidateMatch
	seenPaths := make(map[string]struct{})

	type dirTask struct {
		path  string
		depth int
	}

	for _, root := range roots {
		stack := []dirTask{{path: root, depth: 0}}
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]

			if strings.HasSuffix(strings.ToLower(filepath.Base(cur.path)), ".app") {
				continue
			}

			entries, err := os.ReadDir(cur.path)
			if err != nil {
				continue
			}

			siblingSet := make(map[string]struct{}, len(entries))
			for _, e := range entries {
				siblingSet[e.Name()] = struct{}{}
			}

			for _, entry := range entries {
				name := entry.Name()
				fullPath := filepath.Join(cur.path, name)

				meta, lerr := fsutil.Lstat(fullPath)
				if lerr != nil || meta.IsSymlink || !meta.IsDir {
					continue
				}
				if strings.HasSuffix(strings.ToLower(name), ".app") {
					continue
				}

				// Match rules before checking globalIgnoreDirs so Unity "Library" can still match.
				if rules := idx[name]; len(rules) > 0 {
					if m, ok := matchRuleSet(fullPath, cur.path, name, siblingSet, rules); ok {
						canonical := fullPath
						if resolved, rerr := filepath.EvalSymlinks(fullPath); rerr == nil {
							canonical = resolved
						}
						if _, dup := seenPaths[canonical]; !dup {
							seenPaths[canonical] = struct{}{}
							matches = append(matches, m)
						}
						// Do not descend inside a matched artifact directory.
						continue
					}
				}

				if _, ignored := globalIgnoreDirs[name]; ignored {
					continue
				}
				if cur.depth+1 < maxDepth {
					stack = append(stack, dirTask{path: fullPath, depth: cur.depth + 1})
				}
			}
		}
	}

	return matches, nil
}

func matchRuleSet(fullPath, parentDir, name string, siblingSet map[string]struct{}, rules []ruleEntry) (candidateMatch, bool) {
	var childSet map[string]struct{}
	loadedChildren := false

	var matchedProfiles []string
	seenProf := make(map[string]bool)
	caution := false
	note := ""

	for _, re := range rules {
		if !allPresent(re.rule.NextTo, siblingSet) {
			continue
		}
		if len(re.rule.Contains) > 0 {
			if !loadedChildren {
				childSet = readEntryNameSet(fullPath)
				loadedChildren = true
			}
			if !allPresent(re.rule.Contains, childSet) {
				continue
			}
		}
		if !seenProf[re.profileID] {
			seenProf[re.profileID] = true
			matchedProfiles = append(matchedProfiles, re.profileID)
		}
		if re.rule.Caution {
			caution = true
		}
		if note == "" && re.rule.Note != "" {
			note = re.rule.Note
		}
	}

	if len(matchedProfiles) == 0 {
		return candidateMatch{}, false
	}

	return candidateMatch{
		name:        name,
		path:        fullPath,
		projectPath: parentDir,
		profileID:   matchedProfiles[0],
		profiles:    matchedProfiles,
		caution:     caution,
		note:        note,
	}, true
}

func allPresent(reqs []string, have map[string]struct{}) bool {
	for _, r := range reqs {
		if _, ok := have[r]; !ok {
			return false
		}
	}
	return true
}

func readEntryNameSet(dir string) map[string]struct{} {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	set := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		set[e.Name()] = struct{}{}
	}
	return set
}

func measureCandidate(ctx context.Context, cand candidateMatch, projectMod time.Time, now time.Time, activeWindow time.Duration) (ArtifactItem, bool) {
	res, err := scanner.Scan(ctx, cand.path, scanner.ScanOptions{Workers: 2})
	if err != nil || res.Root == nil {
		return ArtifactItem{}, false
	}

	protected, protectReason := checkArtifactSafety(ctx, cand.path)
	modTime := res.Root.ModTime
	if projectMod.IsZero() {
		projectMod = modTime
	}

	age := now.Sub(projectMod)
	if age < 0 {
		age = 0
	}
	active := age < activeWindow

	safety := SafetySafe
	if protected {
		safety = SafetyProtected
	} else if active {
		safety = SafetyActive
	} else if cand.caution {
		safety = SafetyCaution
	}

	return ArtifactItem{
		ID:             cand.path,
		Name:           cand.name,
		Path:           cand.path,
		ProjectPath:    cand.projectPath,
		ProjectName:    filepath.Base(cand.projectPath),
		ProfileID:      cand.profileID,
		Profiles:       cand.profiles,
		Safety:         safety,
		SizeBytes:      res.Root.AllocatedBytes,
		FileCount:      res.Root.FileCount,
		ModTime:        modTime,
		ProjectModTime: projectMod,
		Age:            age,
		Active:         active,
		Protected:      protected,
		ProtectReason:  protectReason,
		Note:           cand.note,
	}, true
}

func checkArtifactSafety(ctx context.Context, artifactPath string) (bool, string) {
	var protectReason string
	stopWalk := fs.SkipAll

	_ = filepath.WalkDir(artifactPath, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return stopWalk
		}
		if err != nil {
			return nil
		}
		if p == artifactPath {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" {
				protectReason = "contains nested .git repository"
				return stopWalk
			}
			return nil
		}
		if isProtectedKeyFile(name) {
			protectReason = "contains key material (" + name + ")"
			return stopWalk
		}
		return nil
	})

	return protectReason != "", protectReason
}

func isProtectedKeyFile(name string) bool {
	lower := strings.ToLower(name)
	if lower == "id_rsa" || lower == "id_ed25519" {
		return true
	}
	return strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".key")
}

func measureProjectModTime(projectDir string, artifactNames map[string]bool) time.Time {
	var maxMod time.Time
	consider := func(t time.Time) {
		if t.After(maxMod) {
			maxMod = t
		}
	}

	if meta, err := fsutil.Lstat(projectDir); err == nil {
		consider(meta.ModTime)
	}
	for _, gitRel := range []string{filepath.Join(".git", "index"), filepath.Join(".git", "HEAD")} {
		if meta, err := fsutil.Lstat(filepath.Join(projectDir, gitRel)); err == nil {
			consider(meta.ModTime)
		}
	}

	entries, err := os.ReadDir(projectDir)
	if err != nil {
		return maxMod
	}
	for _, e := range entries {
		name := e.Name()
		if artifactNames[name] || name == ".git" || name == ".DS_Store" {
			continue
		}
		childPath := filepath.Join(projectDir, name)
		meta, lerr := fsutil.Lstat(childPath)
		if lerr != nil {
			continue
		}
		consider(meta.ModTime)
		// Inspect one level inside source folders so edits without top-level mtime changes are visible.
		if meta.IsDir && !meta.IsSymlink {
			if _, ignored := globalIgnoreDirs[name]; ignored {
				continue
			}
			subEntries, serr := os.ReadDir(childPath)
			if serr != nil {
				continue
			}
			for _, se := range subEntries {
				if se.Name() == ".DS_Store" {
					continue
				}
				if sm, slerr := fsutil.Lstat(filepath.Join(childPath, se.Name())); slerr == nil {
					consider(sm.ModTime)
				}
			}
		}
	}
	return maxMod
}

func sortItems(items []ArtifactItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].SizeBytes != items[j].SizeBytes {
			return items[i].SizeBytes > items[j].SizeBytes
		}
		return items[i].Path < items[j].Path
	})
}
