//go:build !darwin

package fsutil

// CloneIdentity reports APFS clone identity on Darwin. On other platforms it returns ok == false.
func CloneIdentity(string) (cloneID uint64, sharesAll bool, ok bool) {
	return 0, false, false
}
