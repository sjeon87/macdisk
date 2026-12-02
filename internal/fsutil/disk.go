package fsutil

import (
	"bytes"

	"golang.org/x/sys/unix"
)

// VolumeStats stores disk space values for a mounted volume.
type VolumeStats struct {
	MountPath  string
	TotalBytes uint64
	AvailBytes uint64
	FreeBytes  uint64
	UsedBytes  uint64
}

// VolumeInfo reads volume space statistics for the filesystem that contains path.
func VolumeInfo(path string) (VolumeStats, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return VolumeStats{}, err
	}

	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	avail := st.Bavail * bsize
	free := st.Bfree * bsize
	var used uint64
	if total > avail {
		used = total - avail
	}

	mountBytes := st.Mntonname[:]
	if idx := bytes.IndexByte(mountBytes, 0); idx >= 0 {
		mountBytes = mountBytes[:idx]
	}

	return VolumeStats{
		MountPath:  string(mountBytes),
		TotalBytes: total,
		AvailBytes: avail,
		FreeBytes:  free,
		UsedBytes:  used,
	}, nil
}
