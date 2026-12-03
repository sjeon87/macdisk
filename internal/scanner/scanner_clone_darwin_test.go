//go:build darwin

package scanner

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestScanAPFSCloneDeduplication(t *testing.T) {
	root := t.TempDir()
	const fileSize = 128 * 1024

	orig := filepath.Join(root, "orig.bin")
	clone := filepath.Join(root, "clone.bin")
	if err := os.WriteFile(orig, bytes.Repeat([]byte("C"), fileSize), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("cp", "-c", orig, clone).Run(); err != nil {
		t.Skipf("APFS clone via cp -c unavailable in temp dir: %v", err)
	}

	res, err := Scan(context.Background(), root, ScanOptions{Workers: 2})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if res.Root.ApparentBytes != 2*fileSize {
		t.Fatalf("ApparentBytes = %d, want %d", res.Root.ApparentBytes, 2*fileSize)
	}
	if res.Root.AllocatedBytes >= 2*fileSize {
		t.Fatalf("AllocatedBytes = %d, want < %d after APFS clone deduplication", res.Root.AllocatedBytes, 2*fileSize)
	}
}
