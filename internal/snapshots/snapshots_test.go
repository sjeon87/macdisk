package snapshots

import (
	"context"
	"strings"
	"testing"
)

type mockRunner struct {
	listOutput  string
	listErr     error
	thinOutput  string
	thinErr     error
	purgeable   uint64
	thinCalled  bool
	lastMount   string
	lastBytes   uint64
	lastUrgency int
}

func (m *mockRunner) ListLocalSnapshots(_ context.Context, mountPoint string) (string, error) {
	m.lastMount = mountPoint
	return m.listOutput, m.listErr
}

func (m *mockRunner) ThinLocalSnapshots(_ context.Context, mountPoint string, purgeBytes uint64, urgency int) (string, error) {
	m.thinCalled = true
	m.lastMount = mountPoint
	m.lastBytes = purgeBytes
	m.lastUrgency = urgency
	return m.thinOutput, m.thinErr
}

func (m *mockRunner) PurgeableSpace(context.Context, string) (uint64, error) {
	return m.purgeable, nil
}

func TestParseSnapshotsLocalizedAndTransientFiltering(t *testing.T) {
	raw := strings.Join([]string{
		"디스크 /의 스냅샷:",
		"Snapshots for disk /:",
		"com.apple.TimeMachine.2026-12-01-093000.local",
		"com.apple.os.update-MSUPrepareUpdate",
		"com.apple.mobile.softwareupdate",
		"com.bombich.ccc.ABC123.2026-12-02-010000",
		"com.synology.ActiveBackup.9999",
	}, "\n")

	snaps := ParseSnapshots(raw)
	if len(snaps) != 3 {
		t.Fatalf("parsed %d snapshots, want 3: %+v", len(snaps), snaps)
	}
	if snaps[0].Kind != KindTimeMachine || snaps[0].CreatedAt.IsZero() {
		t.Fatalf("unexpected Time Machine snapshot: %+v", snaps[0])
	}
	if snaps[1].Kind != KindThirdParty || snaps[1].Owner != "com.bombich.ccc" {
		t.Fatalf("unexpected CCC snapshot: %+v", snaps[1])
	}
	if snaps[2].Kind != KindThirdParty || snaps[2].Owner != "com.synology.ActiveBackup" {
		t.Fatalf("unexpected Synology snapshot: %+v", snaps[2])
	}
}

func TestScanAndThinSnapshots(t *testing.T) {
	runner := &mockRunner{
		listOutput: "Snapshots for disk /:\ncom.apple.TimeMachine.2026-12-02-120000.local\ncom.bombich.ccc.1234\n",
		thinOutput: "Thinned local snapshots:\ncom.apple.TimeMachine.2026-12-02-120000.local\n",
		purgeable:  2 * 1024 * 1024 * 1024,
	}

	res, err := Scan(context.Background(), runner, "/")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if res.TimeMachineCount != 1 || res.ThirdPartyCount != 1 {
		t.Fatalf("unexpected counts: tm=%d tp=%d", res.TimeMachineCount, res.ThirdPartyCount)
	}
	if res.Volume.PurgeableBytes != runner.purgeable {
		t.Fatalf("PurgeableBytes = %d, want %d", res.Volume.PurgeableBytes, runner.purgeable)
	}

	dryRep, err := Thin(context.Background(), runner, ThinOptions{
		MountPoint: "/",
		Bytes:      5 * 1024 * 1024 * 1024,
		Urgency:    4,
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("Thin dry-run failed: %v", err)
	}
	if runner.thinCalled || !dryRep.DryRun {
		t.Fatalf("dry-run called ThinLocalSnapshots")
	}

	rep, err := Thin(context.Background(), runner, ThinOptions{
		MountPoint: "/",
		Bytes:      5 * 1024 * 1024 * 1024,
		Urgency:    3,
	})
	if err != nil {
		t.Fatalf("Thin failed: %v", err)
	}
	if !runner.thinCalled || runner.lastBytes != 5*1024*1024*1024 || runner.lastUrgency != 3 {
		t.Fatalf("unexpected thin args: %+v", runner)
	}
	if len(rep.ThinnedSnapshots) != 1 || rep.ThinnedSnapshots[0] != "com.apple.TimeMachine.2026-12-02-120000.local" {
		t.Fatalf("unexpected thinned snapshots: %+v", rep)
	}

	if _, err := Thin(context.Background(), runner, ThinOptions{MountPoint: "/", Urgency: 5}); err == nil {
		t.Fatalf("expected error for invalid urgency 5")
	}
}
