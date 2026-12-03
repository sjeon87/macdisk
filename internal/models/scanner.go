package models

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
)

const safetyCaution = "caution"

// ModelItem describes one local AI or LLM model entry.
type ModelItem struct {
	ID          string        `json:"id"`
	ProviderID  string        `json:"provider_id"`
	Provider    string        `json:"provider"`
	Name        string        `json:"name"`
	Safety      string        `json:"safety"`
	PrimaryPath string        `json:"primary_path"`
	Paths       []string      `json:"paths"`
	SharedBlobs bool          `json:"shared_blobs,omitempty"`
	Hint        string        `json:"hint,omitempty"`
	SizeBytes   int64         `json:"size_bytes"`
	FileCount   int64         `json:"file_count"`
	ModTime     time.Time     `json:"mod_time"`
	Age         time.Duration `json:"age"`
}

// ProviderSummary aggregates local models for one AI runtime or tool.
type ProviderSummary struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	RootPaths  []string    `json:"root_paths"`
	TotalBytes int64       `json:"total_bytes"`
	ModelCount int         `json:"model_count"`
	Items      []ModelItem `json:"items"`
}

// ScanOptions configures local AI model scanning.
type ScanOptions struct {
	HomeDir string
	Now     time.Time
}

// ScanResult holds all discovered local AI models grouped by provider and sorted by size.
type ScanResult struct {
	Providers  []ProviderSummary `json:"providers"`
	Items      []ModelItem       `json:"items"`
	TotalBytes int64             `json:"total_bytes"`
	TotalCount int               `json:"total_count"`
}

// CleanOptions configures local AI model cleanup.
type CleanOptions struct {
	Mode   fsutil.DeleteMode
	DryRun bool
}

// CleanResult stores the removal outcome for one model path.
type CleanResult struct {
	ModelID    string `json:"model_id"`
	ProviderID string `json:"provider_id"`
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	DryRun     bool   `json:"dry_run"`
	Error      string `json:"error,omitempty"`
}

// CleanReport summarizes a local AI model cleanup run.
type CleanReport struct {
	Results    []CleanResult `json:"results"`
	FreedBytes int64         `json:"freed_bytes"`
	Failed     int           `json:"failed"`
}

// Scan discovers local AI model stores under homeDir.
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

	res := &ScanResult{}
	if strings.TrimSpace(home) == "" {
		return res, nil
	}

	seenRoots := make(map[string]struct{})
	dedupDirs := func(candidates []string) []string {
		var out []string
		for _, p := range candidates {
			abs, err := filepath.Abs(filepath.Clean(p))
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
			if _, dup := seenRoots[key]; dup {
				continue
			}
			seenRoots[key] = struct{}{}
			out = append(out, abs)
		}
		return out
	}

	libSupport := filepath.Join(home, "Library", "Application Support")
	libCaches := filepath.Join(home, "Library", "Caches")
	libContainers := filepath.Join(home, "Library", "Containers")

	specs := []struct {
		id   string
		name string
		dirs []string
		scan func(context.Context, string, string, []string, time.Time) ([]ModelItem, error)
	}{
		{
			id:   "ollama",
			name: "Ollama",
			dirs: dedupDirs([]string{
				filepath.Join(home, ".ollama", "models"),
				filepath.Join(home, ".local", "share", "ollama", "models"),
			}),
			scan: scanOllamaRoots,
		},
		{
			id:   "huggingface",
			name: "Hugging Face",
			dirs: dedupDirs([]string{
				filepath.Join(home, ".cache", "huggingface", "hub"),
				filepath.Join(home, ".cache", "huggingface", "datasets"),
			}),
			scan: scanHuggingFaceRoots,
		},
		{
			id:   "lm-studio",
			name: "LM Studio",
			dirs: dedupDirs([]string{
				filepath.Join(home, ".cache", "lm-studio", "models"),
				filepath.Join(home, ".lmstudio", "models"),
			}),
			scan: scanTwoLevelModelRoots,
		},
		{
			id:   "mlx",
			name: "MLX",
			dirs: dedupDirs([]string{
				filepath.Join(home, ".cache", "mlx"),
			}),
			scan: scanDirectEntryRoots,
		},
		{
			id:   "pytorch",
			name: "PyTorch Hub",
			dirs: dedupDirs([]string{
				filepath.Join(home, ".cache", "torch", "hub", "checkpoints"),
			}),
			scan: scanDirectEntryRoots,
		},
		{
			id:   "vllm",
			name: "vLLM",
			dirs: dedupDirs([]string{
				filepath.Join(home, ".cache", "vllm"),
			}),
			scan: scanDirectEntryRoots,
		},
		{
			id:   "whisper",
			name: "Whisper / Voice AI",
			dirs: dedupDirs([]string{
				filepath.Join(home, ".cache", "whisper"),
				filepath.Join(libSupport, "superwhisper", "models"),
				filepath.Join(libSupport, "com.goodsnooze.MacWhisper", "models"),
				filepath.Join(libCaches, "WhisperKit"),
			}),
			scan: scanDirectEntryRoots,
		},
		{
			id:   "other-ai",
			name: "Other AI Models",
			dirs: dedupDirs([]string{
				filepath.Join(home, "jan", "models"),
				filepath.Join(libSupport, "nomic.ai", "GPT4All"),
				filepath.Join(libSupport, "DiffusionBee"),
				filepath.Join(libContainers, "com.liuliu.draw-things", "Data", "Documents", "Models"),
			}),
			scan: scanDirectEntryRoots,
		},
	}

	for _, spec := range specs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(spec.dirs) == 0 {
			continue
		}
		items, err := spec.scan(ctx, spec.id, spec.name, spec.dirs, now)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			continue
		}
		sortModelItems(items)
		var total int64
		for _, it := range items {
			total += it.SizeBytes
		}
		res.Providers = append(res.Providers, ProviderSummary{
			ID:         spec.id,
			Name:       spec.name,
			RootPaths:  spec.dirs,
			TotalBytes: total,
			ModelCount: len(items),
			Items:      items,
		})
		res.Items = append(res.Items, items...)
		res.TotalBytes += total
	}

	sort.Slice(res.Providers, func(i, j int) bool {
		if res.Providers[i].TotalBytes != res.Providers[j].TotalBytes {
			return res.Providers[i].TotalBytes > res.Providers[j].TotalBytes
		}
		return res.Providers[i].Name < res.Providers[j].Name
	})
	sortModelItems(res.Items)
	res.TotalCount = len(res.Items)
	return res, nil
}

type ollamaManifestJSON struct {
	Config struct {
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	} `json:"config"`
	Layers []struct {
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	} `json:"layers"`
}

type parsedOllamaManifest struct {
	name         string
	manifestPath string
	digests      []string
	modTime      time.Time
}

func scanOllamaRoots(ctx context.Context, providerID, providerName string, roots []string, now time.Time) ([]ModelItem, error) {
	var items []ModelItem
	for _, root := range roots {
		manifestsDir := filepath.Join(root, "manifests")
		blobsDir := filepath.Join(root, "blobs")

		var parsed []parsedOllamaManifest
		blobRefCounts := make(map[string]int)

		err := filepath.WalkDir(manifestsDir, func(p string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil || d.IsDir() {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") || d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			meta, lerr := fsutil.Lstat(p)
			if lerr != nil || !meta.IsRegular || meta.IsDataless {
				return nil
			}
			data, rerr := os.ReadFile(p)
			if rerr != nil {
				return nil
			}
			var mf ollamaManifestJSON
			if jerr := json.Unmarshal(data, &mf); jerr != nil {
				return nil
			}
			digestSet := make(map[string]struct{})
			var digests []string
			addDigest := func(dg string) {
				dg = strings.TrimSpace(dg)
				if !strings.HasPrefix(dg, "sha256:") {
					return
				}
				if _, ok := digestSet[dg]; ok {
					return
				}
				digestSet[dg] = struct{}{}
				digests = append(digests, dg)
			}
			addDigest(mf.Config.Digest)
			for _, layer := range mf.Layers {
				addDigest(layer.Digest)
			}
			if len(digests) == 0 {
				return nil
			}
			for _, dg := range digests {
				blobRefCounts[dg]++
			}
			rel, _ := filepath.Rel(manifestsDir, p)
			parsed = append(parsed, parsedOllamaManifest{
				name:         formatOllamaName(rel),
				manifestPath: p,
				digests:      digests,
				modTime:      meta.ModTime,
			})
			return nil
		})
		if err != nil {
			return nil, err
		}

		for _, pm := range parsed {
			paths := []string{pm.manifestPath}
			var totalSize int64
			var fileCount int64 = 1
			maxMod := pm.modTime
			shared := false

			for _, dg := range pm.digests {
				blobName := "sha256-" + strings.TrimPrefix(dg, "sha256:")
				blobPath := filepath.Join(blobsDir, blobName)
				meta, lerr := fsutil.Lstat(blobPath)
				if lerr != nil || meta.IsDataless || !meta.IsRegular {
					continue
				}
				sz := meta.AllocatedBytes
				if sz == 0 {
					sz = meta.ApparentBytes
				}
				totalSize += sz
				fileCount++
				if meta.ModTime.After(maxMod) {
					maxMod = meta.ModTime
				}
				if blobRefCounts[dg] > 1 {
					shared = true
				} else {
					// Include a blob path only when no other manifest references that digest.
					paths = append(paths, blobPath)
				}
			}

			age := now.Sub(maxMod)
			if age < 0 {
				age = 0
			}
			hint := ""
			if shared {
				hint = "Shared blobs protected. Run: ollama rm " + pm.name
			}

			items = append(items, ModelItem{
				ID:          providerID + ":" + pm.name + ":" + pm.manifestPath,
				ProviderID:  providerID,
				Provider:    providerName,
				Name:        pm.name,
				Safety:      safetyCaution,
				PrimaryPath: pm.manifestPath,
				Paths:       paths,
				SharedBlobs: shared,
				Hint:        hint,
				SizeBytes:   totalSize,
				FileCount:   fileCount,
				ModTime:     maxMod,
				Age:         age,
			})
		}
	}
	return items, nil
}

func formatOllamaName(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) >= 4 && parts[0] == "registry.ollama.ai" {
		parts = parts[1:]
	}
	if len(parts) == 3 && parts[0] == "library" {
		return parts[1] + ":" + parts[2]
	}
	if len(parts) >= 2 {
		tag := parts[len(parts)-1]
		model := strings.Join(parts[:len(parts)-1], "/")
		return model + ":" + tag
	}
	return filepath.ToSlash(rel)
}

func scanHuggingFaceRoots(ctx context.Context, providerID, providerName string, roots []string, now time.Time) ([]ModelItem, error) {
	var items []ModelItem
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		isHub := filepath.Base(root) == "hub"
		for _, entry := range entries {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			if isHub && !strings.HasPrefix(name, "models--") && !strings.HasPrefix(name, "datasets--") && !strings.HasPrefix(name, "spaces--") {
				continue
			}
			p := filepath.Join(root, name)
			display := formatHFName(name)
			if it, ok := measureModelEntry(ctx, providerID, providerName, display, p, now); ok {
				items = append(items, it)
			}
		}
	}
	return items, nil
}

func formatHFName(name string) string {
	for _, prefix := range []string{"models--", "datasets--", "spaces--"} {
		if strings.HasPrefix(name, prefix) {
			trimmed := strings.TrimPrefix(name, prefix)
			repo := strings.ReplaceAll(trimmed, "--", "/")
			if prefix == "models--" {
				return repo
			}
			return strings.TrimSuffix(prefix, "s--") + ": " + repo
		}
	}
	return name
}

func scanTwoLevelModelRoots(ctx context.Context, providerID, providerName string, roots []string, now time.Time) ([]ModelItem, error) {
	var items []ModelItem
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			p := filepath.Join(root, name)
			meta, lerr := fsutil.Lstat(p)
			if lerr != nil || meta.IsSymlink {
				continue
			}
			if !meta.IsDir {
				if it, ok := measureModelEntry(ctx, providerID, providerName, name, p, now); ok {
					items = append(items, it)
				}
				continue
			}

			subEntries, serr := os.ReadDir(p)
			if serr != nil {
				continue
			}
			hasModelFiles := false
			var subDirs []string
			for _, se := range subEntries {
				sName := se.Name()
				if strings.HasPrefix(sName, ".") {
					continue
				}
				if se.IsDir() {
					subDirs = append(subDirs, sName)
				} else {
					lower := strings.ToLower(sName)
					if strings.HasSuffix(lower, ".gguf") || strings.HasSuffix(lower, ".safetensors") || strings.HasSuffix(lower, ".bin") {
						hasModelFiles = true
					}
				}
			}
			if hasModelFiles || len(subDirs) == 0 {
				if it, ok := measureModelEntry(ctx, providerID, providerName, name, p, now); ok {
					items = append(items, it)
				}
				continue
			}
			for _, sd := range subDirs {
				subPath := filepath.Join(p, sd)
				if it, ok := measureModelEntry(ctx, providerID, providerName, name+"/"+sd, subPath, now); ok {
					items = append(items, it)
				}
			}
		}
	}
	return items, nil
}

func scanDirectEntryRoots(ctx context.Context, providerID, providerName string, roots []string, now time.Time) ([]ModelItem, error) {
	var items []ModelItem
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			p := filepath.Join(root, name)
			if it, ok := measureModelEntry(ctx, providerID, providerName, name, p, now); ok {
				items = append(items, it)
			}
		}
	}
	return items, nil
}

func measureModelEntry(ctx context.Context, providerID, providerName, displayName, path string, now time.Time) (ModelItem, bool) {
	meta, err := fsutil.Lstat(path)
	if err != nil || meta.IsSymlink || meta.IsDataless {
		return ModelItem{}, false
	}
	var sizeBytes int64
	var fileCount int64
	modTime := meta.ModTime

	if meta.IsDir {
		sres, serr := scanner.Scan(ctx, path, scanner.ScanOptions{Workers: 2})
		if serr != nil || sres.Root == nil || sres.Root.AllocatedBytes == 0 {
			return ModelItem{}, false
		}
		sizeBytes = sres.Root.AllocatedBytes
		fileCount = sres.Root.FileCount
		modTime = sres.Root.ModTime
	} else {
		if !meta.IsRegular {
			return ModelItem{}, false
		}
		sizeBytes = meta.AllocatedBytes
		if sizeBytes == 0 {
			sizeBytes = meta.ApparentBytes
		}
		if sizeBytes == 0 {
			return ModelItem{}, false
		}
		fileCount = 1
	}

	age := now.Sub(modTime)
	if age < 0 {
		age = 0
	}

	return ModelItem{
		ID:          providerID + ":" + path,
		ProviderID:  providerID,
		Provider:    providerName,
		Name:        displayName,
		Safety:      safetyCaution,
		PrimaryPath: path,
		Paths:       []string{path},
		SizeBytes:   sizeBytes,
		FileCount:   fileCount,
		ModTime:     modTime,
		Age:         age,
	}, true
}

// Clean removes selected local AI model paths using SafeDeleter.
func Clean(ctx context.Context, deleter *fsutil.SafeDeleter, items []ModelItem, opts CleanOptions) (CleanReport, error) {
	var report CleanReport
	if deleter == nil {
		return report, fmt.Errorf("deleter is nil")
	}
	mode := opts.Mode
	if mode == "" {
		mode = fsutil.ModeTrash
	}

	seenPaths := make(map[string]bool)
	for _, it := range items {
		paths := it.Paths
		if len(paths) == 0 && it.PrimaryPath != "" {
			paths = []string{it.PrimaryPath}
		}
		for _, p := range paths {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			if seenPaths[p] {
				continue
			}
			seenPaths[p] = true
			rec, err := deleter.Delete(ctx, p, mode, opts.DryRun)
			res := CleanResult{
				ModelID:    it.ID,
				ProviderID: it.ProviderID,
				Path:       p,
				Bytes:      rec.Bytes,
				DryRun:     opts.DryRun,
			}
			if err != nil {
				res.Error = err.Error()
				report.Failed++
			} else {
				report.FreedBytes += rec.Bytes
			}
			report.Results = append(report.Results, res)
		}
	}
	return report, nil
}

func sortModelItems(items []ModelItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].SizeBytes != items[j].SizeBytes {
			return items[i].SizeBytes > items[j].SizeBytes
		}
		return items[i].PrimaryPath < items[j].PrimaryPath
	})
}
