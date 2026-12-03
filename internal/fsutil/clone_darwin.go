//go:build darwin

package fsutil

import (
	"encoding/binary"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Extended common attributes belong in forkAttr when FSOPT_ATTR_CMN_EXTENDED is set.
const (
	attrCmnextCloneID  uint32 = 0x00000100
	attrCmnextExtFlags uint32 = 0x00000200
	efSharesAllBlocks  uint64 = 0x00000040
)

type attrList struct {
	bitmapCount uint16
	reserved    uint16
	commonAttr  uint32
	volAttr     uint32
	dirAttr     uint32
	fileAttr    uint32
	forkAttr    uint32
}

// CloneIdentity returns the APFS clone identifier and block-sharing state for path.
// It returns ok == false when the filesystem cannot report clone attributes.
func CloneIdentity(path string) (cloneID uint64, sharesAll bool, ok bool) {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return 0, false, false
	}
	list := attrList{
		bitmapCount: unix.ATTR_BIT_MAP_COUNT,
		forkAttr:    attrCmnextCloneID | attrCmnextExtFlags,
	}
	// Reply holds uint32 byte count, uint64 cloneID, and uint64 extFlags.
	var buf [20]byte
	_, _, errno := unix.Syscall6(
		unix.SYS_GETATTRLIST,
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&list)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(unix.FSOPT_NOFOLLOW|unix.FSOPT_ATTR_CMN_EXTENDED),
		0,
	)
	runtime.KeepAlive(p)
	runtime.KeepAlive(&list)
	if errno != 0 || binary.LittleEndian.Uint32(buf[0:4]) < uint32(len(buf)) {
		return 0, false, false
	}
	cloneID = binary.LittleEndian.Uint64(buf[4:12])
	sharesAll = binary.LittleEndian.Uint64(buf[12:20])&efSharesAllBlocks != 0
	return cloneID, sharesAll, true
}
