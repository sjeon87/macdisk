package snapshots

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeon/macdisk/internal/fsutil"
)

const (
	defaultMountPoint = "/"
	defaultThinBytes  = 10 * 1024 * 1024 * 1024
)

// Kind identifies the source of a local APFS snapshot.
type Kind string

const (
	KindTimeMachine Kind = "timemachine"
	KindThirdParty  Kind = "third-party"
)

// Snapshot describes one local APFS snapshot reported by tmutil.
type Snapshot struct {
	Name      string    `json:"name"`
	Kind      Kind      `json:"kind"`
	Owner     string    `json:"owner"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

// ScanResult holds volume space metrics and local APFS snapshots for a mount point.
type ScanResult struct {
	MountPoint       string             `json:"mount_point"`
	Volume           fsutil.VolumeStats `json:"volume"`
	Snapshots        []Snapshot         `json:"snapshots"`
	TimeMachineCount int                `json:"time_machine_count"`
	ThirdPartyCount  int                `json:"third_party_count"`
	Warning          string             `json:"warning,omitempty"`
}

// ThinOptions configures local Time Machine snapshot thinning.
type ThinOptions struct {
	MountPoint string
	Bytes      uint64
	Urgency    int
	DryRun     bool
}

// ThinReport summarizes a tmutil thinlocalsnapshots run.
type ThinReport struct {
	MountPoint       string             `json:"mount_point"`
	RequestedBytes   uint64             `json:"requested_bytes"`
	Urgency          int                `json:"urgency"`
	DryRun           bool               `json:"dry_run"`
	Before           fsutil.VolumeStats `json:"before"`
	After            fsutil.VolumeStats `json:"after"`
	FreedApproxBytes uint64             `json:"freed_approx_bytes"`
	ThinnedSnapshots []string           `json:"thinned_snapshots,omitempty"`
	Output           string             `json:"output,omitempty"`
}

// Runner abstracts macOS tmutil and purgeable space queries for testing.
type Runner interface {
	ListLocalSnapshots(ctx context.Context, mountPoint string) (string, error)
	ThinLocalSnapshots(ctx context.Context, mountPoint string, purgeBytes uint64, urgency int) (string, error)
	PurgeableSpace(ctx context.Context, mountPoint string) (uint64, error)
}

// MacRunner executes /usr/bin/tmutil and APFS purgeable space queries on macOS.
type MacRunner struct{}

// ListLocalSnapshots returns the stdout of tmutil listlocalsnapshots.
func (MacRunner) ListLocalSnapshots(ctx context.Context, mountPoint string) (string, error) {
	if _, err := os.Stat("/usr/bin/tmutil"); err != nil {
		return "", err
	}
	if strings.TrimSpace(mountPoint) == "" {
		mountPoint = defaultMountPoint
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "/usr/bin/tmutil", "listlocalsnapshots", mountPoint).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return "", err
		}
		return "", fmt.Errorf("tmutil listlocalsnapshots failed: %s", msg)
	}
	return string(out), nil
}

// ThinLocalSnapshots runs tmutil thinlocalsnapshots for mountPoint.
func (MacRunner) ThinLocalSnapshots(ctx context.Context, mountPoint string, purgeBytes uint64, urgency int) (string, error) {
	if _, err := os.Stat("/usr/bin/tmutil"); err != nil {
		return "", err
	}
	if strings.TrimSpace(mountPoint) == "" {
		mountPoint = defaultMountPoint
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(
		cctx,
		"/usr/bin/tmutil",
		"thinlocalsnapshots",
		mountPoint,
		strconv.FormatUint(purgeBytes, 10),
		strconv.Itoa(urgency),
	).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return "", err
		}
		return "", fmt.Errorf("tmutil thinlocalsnapshots failed: %s", msg)
	}
	return string(out), nil
}

// PurgeableSpace returns APFS purgeable space bytes on mountPoint.
func (MacRunner) PurgeableSpace(ctx context.Context, mountPoint string) (uint64, error) {
	return fsutil.PurgeableSpace(ctx, mountPoint)
}

var (
	reverseDNSNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)+$`)
	timeMachineRe    = regexp.MustCompile(`^com\.apple\.TimeMachine\.(\d{4}-\d{2}-\d{2}-\d{6})(?:\..*)?$`)
)

// ParseSnapshots parses reverse-DNS local snapshots from tmutil listlocalsnapshots output.
func ParseSnapshots(output string) []Snapshot {
	var out []Snapshot
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if !reverseDNSNameRe.MatchString(line) {
			continue
		}
		if matches := timeMachineRe.FindStringSubmatch(line); len(matches) == 2 {
			created, _ := time.ParseInLocation("2006-01-02-150405", matches[1], time.Local)
			out = append(out, Snapshot{
				Name:      line,
				Kind:      KindTimeMachine,
				Owner:     "Time Machine",
				CreatedAt: created,
			})
			continue
		}
		if strings.HasPrefix(line, "com.apple.") {
			// Skip transient Apple system snapshots such as update staging snapshots.
			continue
		}
		out = append(out, Snapshot{
			Name:  line,
			Kind:  KindThirdParty,
			Owner: extractOwnerPrefix(line),
		})
	}
	return out
}

func extractOwnerPrefix(name string) string {
	lastDot := strings.LastIndex(name, ".")
	if lastDot <= 0 {
		return name
	}
	trimmed := name[:lastDot]
	parts := strings.Split(trimmed, ".")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	return strings.Join(parts, ".")
}

// Scan inspects volume stats, purgeable space, and local APFS snapshots for mountPoint.
func Scan(ctx context.Context, runner Runner, mountPoint string) (*ScanResult, error) {
	if runner == nil {
		runner = MacRunner{}
	}
	if strings.TrimSpace(mountPoint) == "" {
		mountPoint = defaultMountPoint
	}

	vol, err := readVolumeWithPurgeable(ctx, runner, mountPoint)
	if err != nil {
		return nil, err
	}

	out, listErr := runner.ListLocalSnapshots(ctx, mountPoint)
	if listErr != nil {
		return &ScanResult{
			MountPoint: mountPoint,
			Volume:     vol,
			Warning:    listErr.Error(),
		}, listErr
	}

	snaps := ParseSnapshots(out)
	var tmCount, tpCount int
	for _, s := range snaps {
		if s.Kind == KindTimeMachine {
			tmCount++
		} else {
			tpCount++
		}
	}

	return &ScanResult{
		MountPoint:       mountPoint,
		Volume:           vol,
		Snapshots:        snaps,
		TimeMachineCount: tmCount,
		ThirdPartyCount:  tpCount,
	}, nil
}

// Thin requests macOS to thin local Time Machine snapshots on mountPoint.
func Thin(ctx context.Context, runner Runner, opts ThinOptions) (ThinReport, error) {
	if runner == nil {
		runner = MacRunner{}
	}
	mountPoint := strings.TrimSpace(opts.MountPoint)
	if mountPoint == "" {
		mountPoint = defaultMountPoint
	}
	purgeBytes := opts.Bytes
	if purgeBytes == 0 {
		purgeBytes = defaultThinBytes
	}
	urgency := opts.Urgency
	if urgency == 0 {
		urgency = 4
	}
	if urgency < 1 || urgency > 4 {
		return ThinReport{}, fmt.Errorf("urgency must be between 1 and 4, got %d", urgency)
	}

	before, err := readVolumeWithPurgeable(ctx, runner, mountPoint)
	if err != nil {
		return ThinReport{}, err
	}

	report := ThinReport{
		MountPoint:     mountPoint,
		RequestedBytes: purgeBytes,
		Urgency:        urgency,
		DryRun:         opts.DryRun,
		Before:         before,
		After:          before,
	}
	if opts.DryRun {
		return report, nil
	}

	out, err := runner.ThinLocalSnapshots(ctx, mountPoint, purgeBytes, urgency)
	if err != nil {
		return report, err
	}
	report.Output = strings.TrimSpace(out)
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if reverseDNSNameRe.MatchString(trimmed) {
			report.ThinnedSnapshots = append(report.ThinnedSnapshots, trimmed)
		}
	}

	if after, aerr := readVolumeWithPurgeable(ctx, runner, mountPoint); aerr == nil {
		report.After = after
		if after.AvailBytes > before.AvailBytes {
			report.FreedApproxBytes = after.AvailBytes - before.AvailBytes
		}
	}
	return report, nil
}

func readVolumeWithPurgeable(ctx context.Context, runner Runner, mountPoint string) (fsutil.VolumeStats, error) {
	vol, err := fsutil.VolumeInfo(mountPoint)
	if err != nil {
		return fsutil.VolumeStats{}, err
	}
	if p, perr := runner.PurgeableSpace(ctx, mountPoint); perr == nil {
		vol.PurgeableBytes = p
	}
	return vol, nil
}
