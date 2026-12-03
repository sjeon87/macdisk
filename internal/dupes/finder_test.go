package dupes

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeon/macdisk/internal/scanner"
)

func TestFindDuplicatesPartialAndFullHash(t *testing.T) {
	root := t.TempDir()

	// Create identical 32 KiB files so partial hash runs too.
	payloadA := bytes.Repeat([]byte("A"), 32*1024)
	payloadB := make([]byte, 32*1024)
	copy(payloadB, payloadA)
	payloadB[16*1024] = 'Z' // Differs only in the middle bytes.

	older := filepath.Join(root, "dup_old.bin")
	newer := filepath.Join(root, "dup_new.bin")
	diffMid := filepath.Join(root, "diff_mid.bin")
	hardlink := filepath.Join(root, "hardlink.bin")
	tinyA := filepath.Join(root, "tiny1.txt")
	tinyB := filepath.Join(root, "tiny2.txt")

	if err := os.WriteFile(older, payloadA, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, payloadA, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(diffMid, payloadB, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(older, hardlink); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tinyA, []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tinyB, []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTime := time.Now().Add(-48 * time.Hour)
	newTime := time.Now().Add(-1 * time.Hour)
	_ = os.Chtimes(older, oldTime, oldTime)
	_ = os.Chtimes(newer, newTime, newTime)

	res, err := Find(context.Background(), root, Options{MinSize: 1024})
	if err != nil {
		t.Fatalf("Find failed: %v", err)
	}
	if len(res.Groups) != 1 {
		t.Fatalf("groups count = %d, want 1 (%+v)", len(res.Groups), res.Groups)
	}
	grp := res.Groups[0]
	if len(grp.Files) != 2 {
		t.Fatalf("duplicate files count = %d, want 2 (hardlink must be excluded)", len(grp.Files))
	}
	if grp.ReclaimableBytes != 32*1024 {
		t.Fatalf("ReclaimableBytes = %d, want %d", grp.ReclaimableBytes, 32*1024)
	}
	if grp.Files[0].Path != older {
		t.Fatalf("oldest file first = %q, want %q", grp.Files[0].Path, older)
	}

	keepOld := SelectKeepOldest(res.Groups)
	if keepOld[older] || !keepOld[newer] {
		t.Fatalf("SelectKeepOldest unexpected map: %+v", keepOld)
	}
	keepNew := SelectKeepNewest(res.Groups)
	if !keepNew[older] || keepNew[newer] {
		t.Fatalf("SelectKeepNewest unexpected map: %+v", keepNew)
	}
}

func TestFindDuplicatesZeroFilledDifferentSizes(t *testing.T) {
	root := t.TempDir()
	zero32 := make([]byte, 32*1024)
	zero64 := make([]byte, 64*1024)

	for _, name := range []string{"z32_a.bin", "z32_b.bin"} {
		if err := os.WriteFile(filepath.Join(root, name), zero32, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"z64_a.bin", "z64_b.bin"} {
		if err := os.WriteFile(filepath.Join(root, name), zero64, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res, err := Find(context.Background(), root, Options{MinSize: 1024})
	if err != nil {
		t.Fatalf("Find failed: %v", err)
	}
	if len(res.Groups) != 2 {
		t.Fatalf("groups count = %d, want 2 (%+v)", len(res.Groups), res.Groups)
	}
	if res.TotalReclaimable != 32*1024+64*1024 {
		t.Fatalf("TotalReclaimable = %d, want %d", res.TotalReclaimable, 32*1024+64*1024)
	}
}

func TestFindDuplicatesSkipsDatalessFiles(t *testing.T) {
	now := time.Now()
	root := &scanner.Node{
		Name:  "root",
		Path:  "/nonexistent",
		IsDir: true,
		Children: []*scanner.Node{
			{
				Name:          "cloud_a.bin",
				Path:          "/nonexistent/cloud_a.bin",
				ApparentBytes: 64 * 1024,
				ModTime:       now,
				IsDataless:    true,
			},
			{
				Name:          "cloud_b.bin",
				Path:          "/nonexistent/cloud_b.bin",
				ApparentBytes: 64 * 1024,
				ModTime:       now,
				IsDataless:    true,
			},
		},
	}

	res, err := FindFromTree(context.Background(), root, Options{MinSize: 1024})
	if err != nil {
		t.Fatalf("FindFromTree failed: %v", err)
	}
	if res.SkippedDataless != 2 {
		t.Fatalf("SkippedDataless = %d, want 2", res.SkippedDataless)
	}
	if res.TotalFilesScanned != 0 || len(res.Groups) != 0 {
		t.Fatalf("expected 0 scanned candidates and 0 groups for dataless files: %+v", res)
	}
}
