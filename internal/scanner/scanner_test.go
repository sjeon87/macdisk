package scanner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanAggregationAndHardlinks(t *testing.T) {
	root := t.TempDir()
	subA := filepath.Join(root, "alpha")
	subB := filepath.Join(root, "beta")
	if err := os.MkdirAll(subA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subB, 0o755); err != nil {
		t.Fatal(err)
	}

	f1 := filepath.Join(subA, "one.bin")
	f2 := filepath.Join(subB, "two.bin")
	fLink := filepath.Join(subB, "hardlink.bin")
	if err := os.WriteFile(f1, make([]byte, 8192), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, make([]byte, 16384), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f1, fLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(subA, filepath.Join(subB, "loop_link")); err != nil {
		t.Fatal(err)
	}

	res, err := Scan(context.Background(), root, ScanOptions{Workers: 4})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if res.Canceled {
		t.Fatalf("Scan reported Canceled = true")
	}
	if res.Root.ApparentBytes != 8192+16384 {
		t.Fatalf("ApparentBytes = %d, want %d", res.Root.ApparentBytes, 8192+16384)
	}
	if res.Root.FileCount != 3 {
		t.Fatalf("FileCount = %d, want 3", res.Root.FileCount)
	}
	if res.Root.DirCount != 3 {
		t.Fatalf("DirCount = %d, want 3", res.Root.DirCount)
	}
	if len(res.Root.Children) != 2 {
		t.Fatalf("Children count = %d, want 2", len(res.Root.Children))
	}
	if res.Root.Children[0].Name != "beta" {
		t.Fatalf("first child = %q, want %q", res.Root.Children[0].Name, "beta")
	}
}

func TestScanDeepTreeNoDeadlock(t *testing.T) {
	root := t.TempDir()
	cur := root
	for i := 0; i < 40; i++ {
		cur = filepath.Join(cur, fmt.Sprintf("d%02d", i))
		if err := os.MkdirAll(cur, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cur, "f.txt"), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := Scan(ctx, root, ScanOptions{Workers: 4})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if res.Root.FileCount != 40 {
		t.Fatalf("FileCount = %d, want 40", res.Root.FileCount)
	}
}

func TestScanCancel(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 10; i++ {
		sub := filepath.Join(root, fmt.Sprintf("dir_%d", i))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "item.bin"), make([]byte, 1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := Scan(ctx, root, ScanOptions{Workers: 4})
	if err != nil {
		t.Fatalf("Scan returned error on cancel: %v", err)
	}
	if !res.Canceled {
		t.Fatalf("Canceled = false, want true")
	}
}

func TestNodeSortAndRemoveChild(t *testing.T) {
	root := &Node{Name: "root", Path: "/root", IsDir: true}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	c1 := &Node{
		Name:    "zeta",
		Path:    "/root/zeta",
		Parent:  root,
		IsDir:   true,
		ModTime: now.Add(-48 * time.Hour),
	}
	c1.Children = []*Node{
		{Name: "a.bin", Path: "/root/zeta/a.bin", Parent: c1, AllocatedBytes: 100, ApparentBytes: 100, FileCount: 1, ModTime: now.Add(-48 * time.Hour)},
		{Name: "b.bin", Path: "/root/zeta/b.bin", Parent: c1, AllocatedBytes: 0, ApparentBytes: 0, FileCount: 1, ModTime: now.Add(-48 * time.Hour)},
	}
	c2 := &Node{
		Name:    "alpha",
		Path:    "/root/alpha",
		Parent:  root,
		IsDir:   true,
		ModTime: now,
	}
	c2.Children = []*Node{
		{Name: "big.bin", Path: "/root/alpha/big.bin", Parent: c2, AllocatedBytes: 500, ApparentBytes: 400, FileCount: 1, ModTime: now},
	}
	root.Children = []*Node{c1, c2}
	aggregateTree(root)

	root.SortChildren(SortName, false)
	if root.Children[0] != c2 {
		t.Fatalf("SortName put %q first", root.Children[0].Name)
	}

	root.SortChildren(SortSize, true)
	if root.Children[0] != c2 {
		t.Fatalf("SortSize put %q first", root.Children[0].Name)
	}

	if ok := root.RemoveChild(c2); !ok {
		t.Fatalf("RemoveChild returned false")
	}
	if root.AllocatedBytes != 100 || root.ApparentBytes != 100 || root.FileCount != 2 || root.DirCount != 2 {
		t.Fatalf("unexpected totals after RemoveChild: %+v", root)
	}
	if c2.Parent != nil {
		t.Fatalf("removed child kept Parent pointer")
	}
}
