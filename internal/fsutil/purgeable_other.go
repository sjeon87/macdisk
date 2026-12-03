//go:build !darwin

package fsutil

import "context"

// PurgeableSpace returns 0 on non-Darwin platforms.
func PurgeableSpace(context.Context, string) (uint64, error) {
	return 0, nil
}
