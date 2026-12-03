package models

import (
	"context"
	"encoding/json"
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

func writeSizedModelFile(t *testing.T, path string, size int, mod time.Time) {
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

func writeOllamaManifest(t *testing.T, path string, cfgDigest string, layerDigests []string, mod time.Time) {
	t.Helper()
	var mf ollamaManifestJSON
	mf.Config.Digest = cfgDigest
	for _, dg := range layerDigests {
		mf.Layers = append(mf.Layers, struct {
			Digest string `json:"digest"`
			Size   int64  `json:"size"`
		}{Digest: dg})
	}
	data, err := json.Marshal(mf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(path, mod, mod)
}

func TestScanAndCleanOllamaSharedBlobsAndHuggingFace(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	oldTime := now.Add(-20 * 24 * time.Hour)

	// Ollama fixtures: two tags sharing one layer blob and each owning a distinct config blob.
	ollamaRoot := filepath.Join(home, ".ollama", "models")
	sharedDigest := "sha256:shared1111"
	cfgA := "sha256:cfgaaaa1111"
	cfgB := "sha256:cfgbbbb2222"

	sharedBlob := filepath.Join(ollamaRoot, "blobs", "sha256-shared1111")
	blobA := filepath.Join(ollamaRoot, "blobs", "sha256-cfgaaaa1111")
	blobB := filepath.Join(ollamaRoot, "blobs", "sha256-cfgbbbb2222")
	writeSizedModelFile(t, sharedBlob, 32768, oldTime)
	writeSizedModelFile(t, blobA, 8192, oldTime)
	writeSizedModelFile(t, blobB, 8192, oldTime)

	mfA := filepath.Join(ollamaRoot, "manifests", "registry.ollama.ai", "library", "llama3", "latest")
	mfB := filepath.Join(ollamaRoot, "manifests", "registry.ollama.ai", "library", "llama3", "q4")
	writeOllamaManifest(t, mfA, cfgA, []string{sharedDigest}, oldTime)
	writeOllamaManifest(t, mfB, cfgB, []string{sharedDigest}, oldTime)

	// Hugging Face hub model fixture.
	hfDir := filepath.Join(home, ".cache", "huggingface", "hub", "models--org--demo-model")
	writeSizedModelFile(t, filepath.Join(hfDir, "snapshots", "1", "weights.bin"), 16384, oldTime)

	res, err := Scan(context.Background(), ScanOptions{
		HomeDir: home,
		Now:     now,
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(res.Providers) != 2 || len(res.Items) != 3 {
		t.Fatalf("unexpected scan summary: providers=%d items=%d (%+v)", len(res.Providers), len(res.Items), res)
	}

	var itemA, itemHF ModelItem
	for _, it := range res.Items {
		if it.Name == "llama3:latest" {
			itemA = it
		}
		if it.ProviderID == "huggingface" {
			itemHF = it
		}
	}
	if itemA.Name == "" || !itemA.SharedBlobs || itemA.Hint == "" || itemA.Safety != safetyCaution {
		t.Fatalf("unexpected Ollama itemA: %+v", itemA)
	}
	for _, p := range itemA.Paths {
		if p == sharedBlob {
			t.Fatalf("shared blob leaked into itemA.Paths: %v", itemA.Paths)
		}
	}
	if itemHF.Name != "org/demo-model" || itemHF.SizeBytes == 0 {
		t.Fatalf("unexpected HF item: %+v", itemHF)
	}

	backend := &mockBackend{}
	deleter := fsutil.NewSafeDeleter(backend, home, "")

	dryRep, err := Clean(context.Background(), deleter, []ModelItem{itemA}, CleanOptions{Mode: fsutil.ModeTrash, DryRun: true})
	if err != nil || dryRep.Failed != 0 || len(backend.trashed) != 0 {
		t.Fatalf("dry-run clean failed: rep=%+v err=%v", dryRep, err)
	}

	rep, err := Clean(context.Background(), deleter, []ModelItem{itemA}, CleanOptions{Mode: fsutil.ModeTrash})
	if err != nil || rep.Failed != 0 {
		t.Fatalf("Clean failed: rep=%+v err=%v", rep, err)
	}
	if _, err := os.Stat(sharedBlob); err != nil {
		t.Fatalf("shared Ollama blob was deleted when removing one manifest: %v", err)
	}
	if _, err := os.Stat(blobA); !os.IsNotExist(err) {
		t.Fatalf("unshared blobA still exists after clean")
	}
	if _, err := os.Stat(mfA); !os.IsNotExist(err) {
		t.Fatalf("manifestA still exists after clean")
	}
}
