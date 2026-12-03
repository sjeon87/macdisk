//go:build darwin

package fsutil

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const purgeableJXAScript = `ObjC.import("Foundation");
function run(argv) {
	if (!argv || argv.length === 0) {
		return "0";
	}
	var u = $.NSURL.fileURLWithPath(argv[0]);
	var r = u.resourceValuesForKeysError($(["NSURLVolumeAvailableCapacityForImportantUsageKey", "NSURLVolumeAvailableCapacityKey"]), null);
	if (!r) {
		return "0";
	}
	var impObj = r.objectForKey("NSURLVolumeAvailableCapacityForImportantUsageKey");
	var availObj = r.objectForKey("NSURLVolumeAvailableCapacityKey");
	if (!impObj || !availObj) {
		return "0";
	}
	var imp = Number(ObjC.unwrap(impObj));
	var avail = Number(ObjC.unwrap(availObj));
	if (isNaN(imp) || isNaN(avail)) {
		return "0";
	}
	var diff = imp - avail;
	if (diff <= 0) {
		return "0";
	}
	return String(Math.floor(diff));
}`

// PurgeableSpace returns APFS purgeable space bytes for the volume containing path.
func PurgeableSpace(ctx context.Context, path string) (uint64, error) {
	if strings.TrimSpace(path) == "" {
		path = "/"
	}
	absPath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return 0, err
	}

	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	// Pass absPath in argv so path characters never enter the JavaScript source.
	cmd := exec.CommandContext(cctx, "osascript", "-l", "JavaScript", "-e", purgeableJXAScript, absPath)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	val, parseErr := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if parseErr != nil {
		return 0, parseErr
	}
	return val, nil
}
