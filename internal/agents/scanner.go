package agents

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
)

const defaultActiveWindow = time.Hour

type detectorFunc func(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary

// Scan discovers installed AI agent directories and measures cleanable and protected artifacts.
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

	detectors := []detectorFunc{
		detectCodex,
		detectAntigravityCLI,
		detectAntigravityIDE,
		detectGeminiCLI,
		detectHermes,
		detectClaudeCode,
		detectOpenCode,
		detectCodeium,
		detectCursor,
		detectClaudeDesktop,
		detectCopilot,
		detectPi,
	}

	summaries := make([]AgentSummary, len(detectors))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)

	for i, fn := range detectors {
		wg.Add(1)
		go func(idx int, detect detectorFunc) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			summaries[idx] = detect(ctx, home, now, activeWindow)
		}(i, fn)
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	res := &ScanResult{}
	for _, sum := range summaries {
		if !sum.Detected || (sum.TotalBytes == 0 && sum.ProtectedBytes == 0) {
			continue
		}
		res.Agents = append(res.Agents, sum)
		res.TotalCleanable += sum.TotalBytes
		res.TotalSessions += sum.SessionCount
		res.TotalProtected += sum.ProtectedBytes
	}

	sort.Slice(res.Agents, func(i, j int) bool {
		if res.Agents[i].TotalBytes != res.Agents[j].TotalBytes {
			return res.Agents[i].TotalBytes > res.Agents[j].TotalBytes
		}
		if res.Agents[i].ProtectedBytes != res.Agents[j].ProtectedBytes {
			return res.Agents[i].ProtectedBytes > res.Agents[j].ProtectedBytes
		}
		return res.Agents[i].Name < res.Agents[j].Name
	})

	return res, nil
}

// Clean removes selected AI agent items with SafeDeleter.
func Clean(ctx context.Context, deleter *fsutil.SafeDeleter, items []SessionItem, opts CleanOptions) (CleanReport, error) {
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
		if it.Active && !opts.AllowActive {
			report.Failed++
			report.Results = append(report.Results, CleanResult{
				ItemID:  it.ID,
				AgentID: it.AgentID,
				Path:    it.PrimaryPath,
				DryRun:  opts.DryRun,
				Error:   "active session (<1h old) skipped",
			})
			continue
		}

		if it.DeleteChildren {
			entries, err := os.ReadDir(it.PrimaryPath)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				report.Failed++
				report.Results = append(report.Results, CleanResult{
					ItemID:  it.ID,
					AgentID: it.AgentID,
					Path:    it.PrimaryPath,
					DryRun:  opts.DryRun,
					Error:   err.Error(),
				})
				continue
			}
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return report, err
				}
				childPath := filepath.Join(it.PrimaryPath, entry.Name())
				rec, derr := deleter.Delete(ctx, childPath, mode, opts.DryRun)
				appendCleanResult(&report, it.ID, it.AgentID, childPath, rec.Bytes, opts.DryRun, derr)
			}
			continue
		}

		paths := it.Paths
		if len(paths) == 0 && it.PrimaryPath != "" {
			paths = []string{it.PrimaryPath}
		}
		for _, p := range paths {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			rec, derr := deleter.Delete(ctx, p, mode, opts.DryRun)
			appendCleanResult(&report, it.ID, it.AgentID, p, rec.Bytes, opts.DryRun, derr)
		}
	}

	return report, nil
}

func appendCleanResult(report *CleanReport, itemID, agentID, path string, bytes int64, dryRun bool, err error) {
	res := CleanResult{
		ItemID:  itemID,
		AgentID: agentID,
		Path:    path,
		Bytes:   bytes,
		DryRun:  dryRun,
	}
	if err != nil {
		res.Error = err.Error()
		report.Failed++
	} else {
		report.FreedBytes += bytes
	}
	report.Results = append(report.Results, res)
}

func detectCodex(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, ".codex")
	sum := initSummary("codex", "Codex", root)
	if !sum.Detected {
		return sum
	}

	// Sessions: walk ~/.codex/sessions for *.jsonl.
	sessionsDir := filepath.Join(root, "sessions")
	_ = filepath.WalkDir(sessionsDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || ctx.Err() != nil {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		sz, _, mod, ok := measurePath(ctx, p)
		if !ok {
			return nil
		}
		title := strings.TrimSuffix(d.Name(), ".jsonl")
		sum.Items = append(sum.Items, makeFileItem("codex", "Codex", "session:"+title, KindSession, SafetyCaution, title, p, []string{p}, sz, 1, mod, now, activeWindow))
		return nil
	})

	// Archived sessions: direct *.jsonl in ~/.codex/archived_sessions.
	archivedDir := filepath.Join(root, "archived_sessions")
	if entries, err := os.ReadDir(archivedDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				continue
			}
			p := filepath.Join(archivedDir, entry.Name())
			sz, _, mod, ok := measurePath(ctx, p)
			if !ok {
				continue
			}
			title := strings.TrimSuffix(entry.Name(), ".jsonl")
			sum.Items = append(sum.Items, makeFileItem("codex", "Codex", "archive:"+title, KindArchive, SafetySafe, title, p, []string{p}, sz, 1, mod, now, activeWindow))
		}
	}

	addDirChildrenItem(ctx, &sum, "cache", KindCache, SafetySafe, "Codex Cache", filepath.Join(root, "cache"), now)
	addDirChildrenItem(ctx, &sum, "shell-snapshots", KindCache, SafetySafe, "Shell Snapshots", filepath.Join(root, "shell_snapshots"), now)
	addDirChildrenItem(ctx, &sum, "generated-images", KindSnapshot, SafetyCaution, "Generated Images", filepath.Join(root, "generated_images"), now)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"sessions":          true,
		"archived_sessions": true,
		"cache":             true,
		"shell_snapshots":   true,
		"generated_images":  true,
	})
	return finalizeSummary(sum)
}

func detectAntigravityCLI(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	return detectAntigravityFamily(ctx, "antigravity-cli", "Antigravity CLI", filepath.Join(home, ".gemini", "antigravity-cli"), now, activeWindow)
}

func detectAntigravityIDE(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	return detectAntigravityFamily(ctx, "antigravity", "Antigravity IDE", filepath.Join(home, ".gemini", "antigravity"), now, activeWindow)
}

func detectAntigravityFamily(ctx context.Context, id, name, root string, now time.Time, activeWindow time.Duration) AgentSummary {
	sum := initSummary(id, name, root)
	if !sum.Detected {
		return sum
	}

	type convGroup struct {
		uuid        string
		primaryPath string
		paths       []string
		sizeBytes   int64
		itemCount   int64
		modTime     time.Time
	}

	groups := make(map[string]*convGroup)
	getGroup := func(uuid string) *convGroup {
		g, ok := groups[uuid]
		if !ok {
			g = &convGroup{uuid: uuid}
			groups[uuid] = g
		}
		return g
	}

	convDir := filepath.Join(root, "conversations")
	if entries, err := os.ReadDir(convDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			stem, ok := extractConversationStem(entry.Name())
			if !ok {
				continue
			}
			p := filepath.Join(convDir, entry.Name())
			sz, cnt, mod, mok := measurePath(ctx, p)
			if !mok {
				continue
			}
			g := getGroup(stem)
			g.paths = append(g.paths, p)
			g.sizeBytes += sz
			g.itemCount += cnt
			if g.primaryPath == "" || strings.HasSuffix(entry.Name(), ".db") || strings.HasSuffix(entry.Name(), ".pb") {
				g.primaryPath = p
			}
			if mod.After(g.modTime) {
				g.modTime = mod
			}
		}
	}

	brainDir := filepath.Join(root, "brain")
	if entries, err := os.ReadDir(brainDir); err == nil {
		for _, entry := range entries {
			eName := entry.Name()
			if eName == ".DS_Store" || !entry.IsDir() {
				continue
			}
			p := filepath.Join(brainDir, eName)
			sz, cnt, mod, mok := measurePath(ctx, p)
			if !mok {
				continue
			}
			g := getGroup(eName)
			g.paths = append(g.paths, p)
			g.sizeBytes += sz
			g.itemCount += cnt
			if g.primaryPath == "" {
				g.primaryPath = p
			}
			if mod.After(g.modTime) {
				g.modTime = mod
			}
		}
	}

	for _, g := range groups {
		if g.sizeBytes == 0 && len(g.paths) == 0 {
			continue
		}
		sum.Items = append(sum.Items, makeFileItem(id, name, "conv:"+g.uuid, KindSession, SafetyCaution, g.uuid, g.primaryPath, g.paths, g.sizeBytes, g.itemCount, g.modTime, now, activeWindow))
	}

	addDirChildrenItem(ctx, &sum, "log", KindLog, SafetySafe, name+" Logs", filepath.Join(root, "log"), now)
	addDirChildrenItem(ctx, &sum, "cache", KindCache, SafetySafe, name+" Cache", filepath.Join(root, "cache"), now)
	addDirChildrenItem(ctx, &sum, "browser-recordings", KindLog, SafetySafe, "Browser Recordings", filepath.Join(root, "browser_recordings"), now)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"conversations":      true,
		"brain":              true,
		"log":                true,
		"cache":              true,
		"browser_recordings": true,
	})
	return finalizeSummary(sum)
}

func extractConversationStem(name string) (string, bool) {
	for _, suf := range []string{".db-wal", ".db-shm", ".db", ".pb"} {
		if strings.HasSuffix(name, suf) {
			stem := strings.TrimSuffix(name, suf)
			if stem != "" {
				return stem, true
			}
		}
	}
	return "", false
}

func detectGeminiCLI(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, ".gemini")
	sum := initSummary("gemini-cli", "Gemini CLI", root)
	if !sum.Detected {
		return sum
	}

	addDirChildrenItem(ctx, &sum, "tmp", KindCache, SafetySafe, "Gemini CLI Temp Cache", filepath.Join(root, "tmp"), now)

	histDir := filepath.Join(root, "history")
	addDirectSessionEntries(ctx, &sum, "hist", KindSession, SafetyCaution, histDir, now, activeWindow)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"tmp":             true,
		"history":         true,
		"antigravity":     true,
		"antigravity-cli": true,
	})
	return finalizeSummary(sum)
}

func detectHermes(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, ".hermes")
	sum := initSummary("hermes", "Hermes", root)
	if !sum.Detected {
		return sum
	}

	sessionsDir := filepath.Join(root, "sessions")
	if entries, err := os.ReadDir(sessionsDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			eName := entry.Name()
			p := filepath.Join(sessionsDir, eName)
			sz, _, mod, ok := measurePath(ctx, p)
			if !ok {
				continue
			}
			if eName == "sessions.json" {
				sum.ProtectedBytes += sz
				continue
			}
			switch {
			case strings.HasPrefix(eName, "request_dump_") && strings.HasSuffix(eName, ".json"):
				title := strings.TrimSuffix(eName, ".json")
				sum.Items = append(sum.Items, makeFileItem("hermes", "Hermes", "dump:"+title, KindArchive, SafetySafe, title, p, []string{p}, sz, 1, mod, now, activeWindow))
			case strings.HasPrefix(eName, "session_") && strings.HasSuffix(eName, ".json"):
				title := strings.TrimSuffix(eName, ".json")
				sum.Items = append(sum.Items, makeFileItem("hermes", "Hermes", "session:"+title, KindSession, SafetyCaution, title, p, []string{p}, sz, 1, mod, now, activeWindow))
			default:
				sum.ProtectedBytes += sz
			}
		}
	}

	addDirChildrenItem(ctx, &sum, "cache", KindCache, SafetySafe, "Hermes Cache", filepath.Join(root, "cache"), now)
	addDirChildrenItem(ctx, &sum, "audio-cache", KindCache, SafetySafe, "Hermes Audio Cache", filepath.Join(root, "audio_cache"), now)
	addDirChildrenItem(ctx, &sum, "logs", KindLog, SafetySafe, "Hermes Logs", filepath.Join(root, "logs"), now)
	addDirChildrenItem(ctx, &sum, "checkpoints", KindSnapshot, SafetyCaution, "Hermes Checkpoints", filepath.Join(root, "checkpoints"), now)
	addDirChildrenItem(ctx, &sum, "state-snapshots", KindSnapshot, SafetyCaution, "State Snapshots", filepath.Join(root, "state-snapshots"), now)

	sum.ProtectedBytes += sumProtectedChildren(ctx, root, map[string]bool{
		"sessions":        true,
		"cache":           true,
		"audio_cache":     true,
		"logs":            true,
		"checkpoints":     true,
		"state-snapshots": true,
	})
	return finalizeSummary(sum)
}

func detectClaudeCode(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, ".claude")
	sum := initSummary("claude-code", "Claude Code", root)
	if !sum.Detected {
		return sum
	}

	projectsDir := filepath.Join(root, "projects")
	if projEntries, err := os.ReadDir(projectsDir); err == nil {
		for _, proj := range projEntries {
			if !proj.IsDir() {
				continue
			}
			projPath := filepath.Join(projectsDir, proj.Name())
			files, rerr := os.ReadDir(projPath)
			if rerr != nil {
				continue
			}
			dirSet := make(map[string]bool)
			for _, f := range files {
				if f.IsDir() {
					dirSet[f.Name()] = true
				}
			}
			for _, f := range files {
				if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
					continue
				}
				stem := strings.TrimSuffix(f.Name(), ".jsonl")
				jsonlPath := filepath.Join(projPath, f.Name())
				sz, cnt, mod, ok := measurePath(ctx, jsonlPath)
				if !ok {
					continue
				}
				paths := []string{jsonlPath}
				if dirSet[stem] {
					sibPath := filepath.Join(projPath, stem)
					if ssz, scnt, smod, sok := measurePath(ctx, sibPath); sok {
						paths = append(paths, sibPath)
						sz += ssz
						cnt += scnt
						if smod.After(mod) {
							mod = smod
						}
					}
				}
				title := proj.Name() + "/" + stem
				sum.Items = append(sum.Items, makeFileItem("claude-code", "Claude Code", "proj:"+title, KindSession, SafetyCaution, title, jsonlPath, paths, sz, cnt, mod, now, activeWindow))
			}
		}
	}

	addDirectSessionEntries(ctx, &sum, "session", KindSession, SafetyCaution, filepath.Join(root, "sessions"), now, activeWindow)

	addDirChildrenItem(ctx, &sum, "cache", KindCache, SafetySafe, "Claude Cache", filepath.Join(root, "cache"), now)
	addDirChildrenItem(ctx, &sum, "shell-snapshots", KindCache, SafetySafe, "Shell Snapshots", filepath.Join(root, "shell-snapshots"), now)
	addDirChildrenItem(ctx, &sum, "paste-cache", KindCache, SafetySafe, "Paste Cache", filepath.Join(root, "paste-cache"), now)
	addDirChildrenItem(ctx, &sum, "debug", KindLog, SafetySafe, "Debug Logs", filepath.Join(root, "debug"), now)
	addDirChildrenItem(ctx, &sum, "file-history", KindSnapshot, SafetyCaution, "File History", filepath.Join(root, "file-history"), now)
	addDirChildrenItem(ctx, &sum, "backups", KindSnapshot, SafetyCaution, "Backups", filepath.Join(root, "backups"), now)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"projects":        true,
		"sessions":        true,
		"cache":           true,
		"shell-snapshots": true,
		"paste-cache":     true,
		"debug":           true,
		"file-history":    true,
		"backups":         true,
	})
	return finalizeSummary(sum)
}

func detectOpenCode(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, ".local", "share", "opencode")
	sum := initSummary("opencode", "OpenCode", root)
	if !sum.Detected {
		return sum
	}

	addDirectSessionEntries(ctx, &sum, "snapshot", KindSnapshot, SafetyCaution, filepath.Join(root, "snapshot"), now, activeWindow)
	addDirChildrenItem(ctx, &sum, "log", KindLog, SafetySafe, "OpenCode Logs", filepath.Join(root, "log"), now)
	addDirChildrenItem(ctx, &sum, "tool-output", KindCache, SafetySafe, "Tool Output Cache", filepath.Join(root, "tool-output"), now)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"snapshot":    true,
		"log":         true,
		"tool-output": true,
	})
	return finalizeSummary(sum)
}

func detectCodeium(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, ".codeium")
	sum := initSummary("codeium", "Windsurf / Codeium", root)
	if !sum.Detected {
		return sum
	}

	addDirChildrenItem(ctx, &sum, "ws-browser", KindCache, SafetySafe, "Windsurf Browser Cache", filepath.Join(root, "windsurf", "ws-browser"), now)
	addDirChildrenItem(ctx, &sum, "implicit", KindCache, SafetySafe, "Implicit Context Cache", filepath.Join(root, "implicit"), now)
	addDirectSessionEntries(ctx, &sum, "cascade", KindSession, SafetyCaution, filepath.Join(root, "cascade"), now, activeWindow)
	addDirChildrenItem(ctx, &sum, "code-tracker", KindSnapshot, SafetyCaution, "Code Tracker", filepath.Join(root, "code_tracker"), now)
	addDirChildrenItem(ctx, &sum, "database", KindSnapshot, SafetyCaution, "Codeium Database", filepath.Join(root, "database"), now)
	addDirChildrenItem(ctx, &sum, "windsurf-database", KindSnapshot, SafetyCaution, "Windsurf Database", filepath.Join(root, "windsurf", "database"), now)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"implicit":     true,
		"cascade":      true,
		"code_tracker": true,
		"database":     true,
		"windsurf":     true,
	})
	sum.ProtectedBytes += sumProtectedChildren(ctx, filepath.Join(root, "windsurf"), map[string]bool{
		"ws-browser": true,
		"database":   true,
	})
	return finalizeSummary(sum)
}

func detectCursor(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, "Library", "Application Support", "Cursor")
	sum := initSummary("cursor", "Cursor", root)
	if !sum.Detected {
		return sum
	}

	addDirChildrenItem(ctx, &sum, "logs", KindLog, SafetySafe, "Cursor Logs", filepath.Join(root, "logs"), now)
	addDirChildrenItem(ctx, &sum, "cached-data", KindCache, SafetySafe, "Cursor CachedData", filepath.Join(root, "CachedData"), now)
	addDirChildrenItem(ctx, &sum, "cached-vsix", KindCache, SafetySafe, "Cached Extensions", filepath.Join(root, "CachedExtensionVSIXs"), now)

	wsDir := filepath.Join(root, "User", "workspaceStorage")
	addDirectSessionEntries(ctx, &sum, "workspace", KindSnapshot, SafetyCaution, wsDir, now, activeWindow)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"logs":                 true,
		"CachedData":           true,
		"CachedExtensionVSIXs": true,
		"User":                 true,
	})
	sum.ProtectedBytes += sumProtectedChildren(ctx, filepath.Join(root, "User"), map[string]bool{
		"workspaceStorage": true,
	})
	return finalizeSummary(sum)
}

func detectClaudeDesktop(ctx context.Context, home string, now time.Time, _ time.Duration) AgentSummary {
	root := filepath.Join(home, "Library", "Application Support", "Claude")
	sum := initSummary("claude-desktop", "Claude Desktop", root)
	if !sum.Detected {
		return sum
	}

	addDirChildrenItem(ctx, &sum, "logs", KindLog, SafetySafe, "Claude Desktop Logs", filepath.Join(root, "logs"), now)
	addDirChildrenItem(ctx, &sum, "cache", KindCache, SafetySafe, "Claude Desktop Cache", filepath.Join(root, "Cache"), now)
	addDirChildrenItem(ctx, &sum, "code-cache", KindCache, SafetySafe, "Claude Code Cache", filepath.Join(root, "Code Cache"), now)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"logs":       true,
		"Cache":      true,
		"Code Cache": true,
	})
	return finalizeSummary(sum)
}

func detectCopilot(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, ".copilot")
	sum := initSummary("copilot", "GitHub Copilot", root)
	if !sum.Detected {
		return sum
	}

	addDirChildrenItem(ctx, &sum, "logs", KindLog, SafetySafe, "Copilot Logs", filepath.Join(root, "logs"), now)
	addDirectSessionEntries(ctx, &sum, "session", KindSession, SafetyCaution, filepath.Join(root, "session-state"), now, activeWindow)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"logs":          true,
		"session-state": true,
	})
	return finalizeSummary(sum)
}

func detectPi(ctx context.Context, home string, now time.Time, activeWindow time.Duration) AgentSummary {
	root := filepath.Join(home, ".pi", "agent")
	sum := initSummary("pi", "Pi Agent", root)
	if !sum.Detected {
		return sum
	}

	addDirectSessionEntries(ctx, &sum, "session", KindSession, SafetyCaution, filepath.Join(root, "sessions"), now, activeWindow)

	sum.ProtectedBytes = sumProtectedChildren(ctx, root, map[string]bool{
		"sessions": true,
	})
	return finalizeSummary(sum)
}

func initSummary(id, name, root string) AgentSummary {
	_, err := fsutil.Lstat(root)
	return AgentSummary{
		ID:       id,
		Name:     name,
		RootPath: root,
		Detected: err == nil,
	}
}

func addDirectSessionEntries(ctx context.Context, sum *AgentSummary, prefix string, kind ItemKind, safety SafetyLevel, dir string, now time.Time, activeWindow time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == ".DS_Store" {
			continue
		}
		p := filepath.Join(dir, name)
		sz, cnt, mod, ok := measurePath(ctx, p)
		if !ok || sz == 0 {
			continue
		}
		sum.Items = append(sum.Items, makeFileItem(sum.ID, sum.Name, prefix+":"+name, kind, safety, name, p, []string{p}, sz, cnt, mod, now, activeWindow))
	}
}

func addDirChildrenItem(ctx context.Context, sum *AgentSummary, itemID string, kind ItemKind, safety SafetyLevel, title, dirPath string, now time.Time) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return
	}
	var totalBytes int64
	var totalCount int64
	var maxMod time.Time
	for _, entry := range entries {
		if entry.Name() == ".DS_Store" {
			continue
		}
		sz, cnt, mod, ok := measurePath(ctx, filepath.Join(dirPath, entry.Name()))
		if !ok {
			continue
		}
		totalBytes += sz
		totalCount += cnt
		if mod.After(maxMod) {
			maxMod = mod
		}
	}
	if totalBytes == 0 {
		return
	}
	age := time.Duration(0)
	if !maxMod.IsZero() {
		age = now.Sub(maxMod)
		if age < 0 {
			age = 0
		}
	}
	sum.Items = append(sum.Items, SessionItem{
		ID:             itemID,
		AgentID:        sum.ID,
		AgentName:      sum.Name,
		Kind:           kind,
		Safety:         safety,
		Title:          title,
		PrimaryPath:    dirPath,
		Paths:          []string{dirPath},
		DeleteChildren: true,
		SizeBytes:      totalBytes,
		ItemCount:      totalCount,
		ModTime:        maxMod,
		Age:            age,
	})
}

func makeFileItem(agentID, agentName, itemID string, kind ItemKind, baseSafety SafetyLevel, title, primary string, paths []string, size, count int64, modTime, now time.Time, activeWindow time.Duration) SessionItem {
	age := time.Duration(0)
	active := false
	safety := baseSafety
	if !modTime.IsZero() {
		age = now.Sub(modTime)
		if age < 0 {
			age = 0
		}
		if (kind == KindSession || kind == KindArchive) && age < activeWindow {
			active = true
			safety = SafetyActive
		}
	}
	return SessionItem{
		ID:          itemID,
		AgentID:     agentID,
		AgentName:   agentName,
		Kind:        kind,
		Safety:      safety,
		Title:       title,
		PrimaryPath: primary,
		Paths:       paths,
		SizeBytes:   size,
		ItemCount:   count,
		ModTime:     modTime,
		Age:         age,
		Active:      active,
	}
}

func sumProtectedChildren(ctx context.Context, dir string, exclude map[string]bool) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		if exclude[entry.Name()] {
			continue
		}
		sz, _, _, ok := measurePath(ctx, filepath.Join(dir, entry.Name()))
		if ok {
			total += sz
		}
	}
	return total
}

func measurePath(ctx context.Context, path string) (bytes int64, count int64, modTime time.Time, ok bool) {
	meta, err := fsutil.Lstat(path)
	if err != nil {
		return 0, 0, time.Time{}, false
	}
	if !meta.IsDir {
		return meta.AllocatedBytes, 1, meta.ModTime, true
	}
	res, serr := scanner.Scan(ctx, path, scanner.ScanOptions{Workers: 2})
	if serr != nil || res.Root == nil {
		return 0, 0, time.Time{}, false
	}
	cnt := res.Root.FileCount
	if cnt == 0 {
		cnt = 1
	}
	return res.Root.AllocatedBytes, cnt, res.Root.ModTime, true
}

func finalizeSummary(sum AgentSummary) AgentSummary {
	for _, it := range sum.Items {
		sum.TotalBytes += it.SizeBytes
		switch it.Kind {
		case KindSession, KindArchive:
			sum.SessionBytes += it.SizeBytes
			sum.SessionCount++
		case KindCache, KindLog:
			sum.CacheLogBytes += it.SizeBytes
		case KindSnapshot:
			sum.SnapshotBytes += it.SizeBytes
		}
		if it.Active {
			sum.ActiveCount++
		}
	}
	sort.Slice(sum.Items, func(i, j int) bool {
		if sum.Items[i].SizeBytes != sum.Items[j].SizeBytes {
			return sum.Items[i].SizeBytes > sum.Items[j].SizeBytes
		}
		return sum.Items[i].Title < sum.Items[j].Title
	})
	return sum
}
