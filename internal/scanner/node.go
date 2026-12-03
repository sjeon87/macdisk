package scanner

import (
	"sort"
	"strings"
	"time"
)

// SortField selects how directory children are ordered.
type SortField int

const (
	SortSize SortField = iota
	SortName
	SortModTime
	SortCount
)

// String returns the label for a SortField.
func (s SortField) String() string {
	switch s {
	case SortSize:
		return "Size"
	case SortName:
		return "Name"
	case SortModTime:
		return "Modified"
	case SortCount:
		return "Count"
	default:
		return "Size"
	}
}

// Node represents a directory or file entry in a scanned tree.
type Node struct {
	Name           string
	Path           string
	Parent         *Node
	Children       []*Node
	IsDir          bool
	AllocatedBytes int64
	ApparentBytes  int64
	FileCount      int64
	DirCount       int64
	ModTime        time.Time
	Dev            uint64
	Ino            uint64
	IsDataless     bool
}

// Size returns allocated bytes or apparent bytes when useApparent is true.
func (n *Node) Size(useApparent bool) int64 {
	if n == nil {
		return 0
	}
	if useApparent {
		return n.ApparentBytes
	}
	return n.AllocatedBytes
}

// SortChildren sorts direct children of n in place by the selected field.
func (n *Node) SortChildren(by SortField, useApparent bool) {
	if n == nil || len(n.Children) < 2 {
		return
	}
	sort.SliceStable(n.Children, func(i, j int) bool {
		a, b := n.Children[i], n.Children[j]
		switch by {
		case SortName:
			la := strings.ToLower(a.Name)
			lb := strings.ToLower(b.Name)
			if la != lb {
				return la < lb
			}
			return a.Name < b.Name
		case SortModTime:
			if !a.ModTime.Equal(b.ModTime) {
				return a.ModTime.After(b.ModTime)
			}
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		case SortCount:
			ca := a.FileCount + a.DirCount
			cb := b.FileCount + b.DirCount
			if ca != cb {
				return ca > cb
			}
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		case SortSize:
			fallthrough
		default:
			sa := a.Size(useApparent)
			sb := b.Size(useApparent)
			if sa != sb {
				return sa > sb
			}
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
	})
}

// RemoveChild detaches child from n and subtracts its counts and byte totals from all ancestors.
func (n *Node) RemoveChild(child *Node) bool {
	if n == nil || child == nil {
		return false
	}
	idx := -1
	for i, c := range n.Children {
		if c == child {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}

	n.Children = append(n.Children[:idx], n.Children[idx+1:]...)
	child.Parent = nil

	for cur := n; cur != nil; cur = cur.Parent {
		cur.AllocatedBytes -= child.AllocatedBytes
		if cur.AllocatedBytes < 0 {
			cur.AllocatedBytes = 0
		}
		cur.ApparentBytes -= child.ApparentBytes
		if cur.ApparentBytes < 0 {
			cur.ApparentBytes = 0
		}
		cur.FileCount -= child.FileCount
		if cur.FileCount < 0 {
			cur.FileCount = 0
		}
		cur.DirCount -= child.DirCount
		if cur.DirCount < 0 {
			cur.DirCount = 0
		}
	}
	return true
}
