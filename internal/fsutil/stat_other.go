//go:build !darwin

package fsutil

import (
	"os"
	"syscall"
	"time"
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
	info, err := os.Lstat(path)
	if err != nil {
		return FileMeta{}, err
	}

	mode := info.Mode()
	meta := FileMeta{
		AllocatedBytes: info.Size(),
		ApparentBytes:  info.Size(),
		Mode:           mode.Perm(),
		ModTime:        info.ModTime(),
		IsDir:          info.IsDir(),
		IsSymlink:      mode&os.ModeSymlink != 0,
		IsRegular:      mode.IsRegular(),
	}

	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		blocks := st.Blocks
		if blocks < 0 {
			blocks = 0
		}
		meta.AllocatedBytes = int64(blocks) * 512
		meta.Dev = uint64(st.Dev)
		meta.Ino = uint64(st.Ino)
		meta.Nlink = uint64(st.Nlink)
	}
	return meta, nil
}
