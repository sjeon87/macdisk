//go:build darwin

package fsutil

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// FileMeta stores file metadata from lstat without following symlinks.
type FileMeta struct {
	AllocatedBytes int64
	ApparentBytes  int64
	Dev            uint64
	Ino            uint64
	Nlink          uint64
	Mode           os.FileMode
	ModTime        time.Time
	IsDir          bool
	IsSymlink      bool
	IsRegular      bool
	IsDataless     bool
}

// Lstat reads file metadata for path without following symbolic links.
func Lstat(path string) (FileMeta, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return FileMeta{}, err
	}

	blocks := st.Blocks
	if blocks < 0 {
		blocks = 0
	}

	kind := st.Mode & unix.S_IFMT
	return FileMeta{
		AllocatedBytes: blocks * 512,
		ApparentBytes:  st.Size,
		Dev:            uint64(st.Dev),
		Ino:            st.Ino,
		Nlink:          uint64(st.Nlink),
		Mode:           os.FileMode(st.Mode & 0o7777),
		ModTime:        time.Unix(st.Mtim.Sec, st.Mtim.Nsec),
		IsDir:          kind == unix.S_IFDIR,
		IsSymlink:      kind == unix.S_IFLNK,
		IsRegular:      kind == unix.S_IFREG,
		IsDataless:     (st.Flags & unix.SF_DATALESS) != 0,
	}, nil
}
