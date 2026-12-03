package large

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeon/macdisk/internal/scanner"
)

func TestFindFromTreeFiltersAndSorts(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	root := &scanner.Node{
		Name:  "root",
		Path:  "/root",
		IsDir: true,
		Children: []*scanner.Node{
			{
				Name:           "recent_huge.iso",
				Path:           "/root/recent_huge.iso",
				AllocatedBytes: 1000,
				ApparentBytes:  1000,
				ModTime:        now.Add(-24 * time.Hour),
			},
			{
				Name:           "old_medium.tar",
				Path:           "/root/old_medium.tar",
				AllocatedBytes: 400,
				ApparentBytes:  400,
				ModTime:        now.Add(-400 * 24 * time.Hour),
			},
			{
				Name:           "tiny_old.log",
				Path:           "/root/tiny_old.log",
				AllocatedBytes: 50,
				ApparentBytes:  50,
				ModTime:        now.Add(-500 * 24 * time.Hour),
			},
		},
	}

	bySize := FindFromTree(root, Options{MinSize: 100, SortBy: SortSize, Now: now})
	if len(bySize) != 2 || bySize[0].Name != "recent_huge.iso" {
		t.Fatalf("unexpected SortSize output: %+v", bySize)
	}

	byScore := FindFromTree(root, Options{MinSize: 100, SortBy: SortScore, Now: now})
	if len(byScore) != 2 || byScore[0].Name != "old_medium.tar" {
		t.Fatalf("unexpected SortScore output: %+v", byScore)
	}

	byAge := FindFromTree(root, Options{MinSize: 100, MinAge: 30 * 24 * time.Hour, SortBy: SortAge, Now: now})
	if len(byAge) != 1 || byAge[0].Name != "old_medium.tar" {
		t.Fatalf("unexpected MinAge output: %+v", byAge)
	}

	limited := FindFromTree(root, Options{MinSize: 10, Limit: 1, SortBy: SortSize, Now: now})
	if len(limited) != 1 {
		t.Fatalf("expected Limit 1, got %d", len(limited))
	}
}

func TestFindStandalone(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(f, make([]byte, 8192), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, _, err := Find(context.Background(), dir, Options{MinSize: 4096, UseApparent: true})
	if err != nil {
		t.Fatalf("Find failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "big.bin" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestFindFromTreeSkipsDatalessByDefault(t *testing.T) {
	now := time.Now()
	root := &scanner.Node{
		Name:  "root",
		Path:  "/root",
		IsDir: true,
		Children: []*scanner.Node{
			{
				Name:           "cloud_only.mov",
				Path:           "/root/cloud_only.mov",
				AllocatedBytes: 0,
				ApparentBytes:  500 * 1024 * 1024,
				ModTime:        now.Add(-60 * 24 * time.Hour),
				IsDataless:     true,
			},
			{
				Name:           "local_file.mov",
				Path:           "/root/local_file.mov",
				AllocatedBytes: 200 * 1024 * 1024,
				ApparentBytes:  200 * 1024 * 1024,
				ModTime:        now.Add(-60 * 24 * time.Hour),
				IsDataless:     false,
			},
		},
	}

	excluded := FindFromTree(root, Options{MinSize: 100 * 1024 * 1024, UseApparent: true, Now: now})
	if len(excluded) != 1 || excluded[0].Name != "local_file.mov" {
		t.Fatalf("expected dataless file to be excluded, got %+v", excluded)
	}

	included := FindFromTree(root, Options{MinSize: 100 * 1024 * 1024, UseApparent: true, IncludeDataless: true, Now: now})
	if len(included) != 2 || included[0].Name != "cloud_only.mov" {
		t.Fatalf("expected dataless file to be included when IncludeDataless is true, got %+v", included)
	}
}
