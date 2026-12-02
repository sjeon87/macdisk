package support

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func boolPtr(v bool) *bool {
	return &v
}

func mapEnv(vars map[string]string) func(string) string {
	return func(k string) string {
		return vars[k]
	}
}

func TestMaybePrintTUISummary_ThresholdAndTTY(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	// Below 1 GiB threshold: does not print or create support.json.
	var buf bytes.Buffer
	printed, err := MaybePrintTUISummary(&buf, DefaultMinFreedBytes-1, Options{
		HomeDir: home,
		Now:     func() time.Time { return now },
		Getenv:  mapEnv(nil),
		IsTTY:   boolPtr(true),
	})
	if err != nil || printed || buf.Len() != 0 {
		t.Fatalf("below threshold printed=%t err=%v out=%q", printed, err, buf.String())
	}
	if _, statErr := os.Stat(DefaultStatePath(home)); !os.IsNotExist(statErr) {
		t.Fatalf("expected no state file below threshold, got err=%v", statErr)
	}

	// Default bytes.Buffer without IsTTY override is not a TTY.
	printed, err = MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: home,
		Now:     func() time.Time { return now },
		Getenv:  mapEnv(nil),
	})
	if err != nil || printed || buf.Len() != 0 {
		t.Fatalf("non-TTY buffer printed=%t err=%v out=%q", printed, err, buf.String())
	}

	// Explicit IsTTY=false does not print.
	printed, err = MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: home,
		Now:     func() time.Time { return now },
		Getenv:  mapEnv(nil),
		IsTTY:   boolPtr(false),
	})
	if err != nil || printed || buf.Len() != 0 {
		t.Fatalf("explicit non-TTY printed=%t err=%v out=%q", printed, err, buf.String())
	}
}

func TestMaybePrintTUISummary_EnvFlags(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	for _, env := range []map[string]string{
		{DisableEnv: "1"},
		{"CI": "true"},
	} {
		home := t.TempDir()
		var buf bytes.Buffer
		printed, err := MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
			HomeDir: home,
			Now:     func() time.Time { return now },
			Getenv:  mapEnv(env),
			IsTTY:   boolPtr(true),
		})
		if err != nil || printed || buf.Len() != 0 {
			t.Fatalf("env %v should suppress notice: printed=%t err=%v out=%q", env, printed, err, buf.String())
		}
	}

	// Explicit false/0 values must still allow printing.
	home := t.TempDir()
	var buf bytes.Buffer
	printed, err := MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: home,
		Now:     func() time.Time { return now },
		Getenv:  mapEnv(map[string]string{DisableEnv: "0", "CI": "false"}),
		IsTTY:   boolPtr(true),
	})
	if err != nil || !printed {
		t.Fatalf("env false/0 should allow notice: printed=%t err=%v", printed, err)
	}
}

func TestMaybePrintTUISummary_OutputCooldownAndTermDumb(t *testing.T) {
	home := t.TempDir()
	t0 := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	var buf bytes.Buffer
	printed, err := MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: home,
		Now:     func() time.Time { return t0 },
		Getenv:  mapEnv(map[string]string{"TERM": "xterm-256color"}),
		IsTTY:   boolPtr(true),
	})
	if err != nil || !printed {
		t.Fatalf("first run failed: printed=%t err=%v", printed, err)
	}
	out := buf.String()
	for _, want := range []string{"2.0 GiB", URL, "\x1b]8;;", DisableEnv + "=1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q missing %q", out, want)
		}
	}

	raw, err := os.ReadFile(DefaultStatePath(home))
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	if st.ShownCount != 1 {
		t.Fatalf("ShownCount = %d, want 1", st.ShownCount)
	}

	// 29 days later: blocked by 30-day cooldown.
	buf.Reset()
	t29 := t0.Add(29 * 24 * time.Hour)
	printed, err = MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: home,
		Now:     func() time.Time { return t29 },
		Getenv:  mapEnv(map[string]string{"TERM": "xterm-256color"}),
		IsTTY:   boolPtr(true),
	})
	if err != nil || printed || buf.Len() != 0 {
		t.Fatalf("day 29 should skip: printed=%t err=%v out=%q", printed, err, buf.String())
	}

	// 30 days later with TERM=dumb: prints plain URL without OSC 8 and updates ShownCount to 2.
	buf.Reset()
	t30 := t0.Add(30 * 24 * time.Hour)
	printed, err = MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: home,
		Now:     func() time.Time { return t30 },
		Getenv:  mapEnv(map[string]string{"TERM": "dumb"}),
		IsTTY:   boolPtr(true),
	})
	if err != nil || !printed {
		t.Fatalf("day 30 should print: printed=%t err=%v", printed, err)
	}
	out = buf.String()
	if !strings.Contains(out, URL) {
		t.Fatalf("dumb output missing URL: %q", out)
	}
	if strings.Contains(out, "\x1b]8;;") {
		t.Fatalf("TERM=dumb should not emit OSC 8 sequence: %q", out)
	}

	raw, err = os.ReadFile(DefaultStatePath(home))
	if err != nil {
		t.Fatalf("read state after second run: %v", err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("unmarshal state after second run: %v", err)
	}
	if st.ShownCount != 2 {
		t.Fatalf("ShownCount = %d, want 2", st.ShownCount)
	}
}

func TestMaybePrintTUISummary_CorruptUnwritableAndRecordShown(t *testing.T) {
	// Corrupt state file fails silently without printing.
	homeCorrupt := t.TempDir()
	statePath := DefaultStatePath(homeCorrupt)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	printed, err := MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: homeCorrupt,
		Getenv:  mapEnv(nil),
		IsTTY:   boolPtr(true),
	})
	if err != nil || printed || buf.Len() != 0 {
		t.Fatalf("corrupt state should fail silently: printed=%t err=%v out=%q", printed, err, buf.String())
	}

	// Parent path as a regular file cannot hold state and does not print.
	blockingFile := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	printed, err = MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		StatePath: filepath.Join(blockingFile, "support.json"),
		Getenv:    mapEnv(nil),
		IsTTY:     boolPtr(true),
	})
	if err != nil || printed || buf.Len() != 0 {
		t.Fatalf("regular-file parent should not print: printed=%t err=%v out=%q", printed, err, buf.String())
	}

	// Read-only state directory returns save error without printing.
	if os.Geteuid() != 0 {
		roDir := filepath.Join(t.TempDir(), "readonly")
		if err := os.MkdirAll(roDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) })

		buf.Reset()
		printed, err = MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
			StatePath: filepath.Join(roDir, "sub", "support.json"),
			Getenv:    mapEnv(nil),
			IsTTY:     boolPtr(true),
		})
		if err == nil || printed || buf.Len() != 0 {
			t.Fatalf("read-only dir expected error without print: printed=%t err=%v out=%q", printed, err, buf.String())
		}
	}

	// RecordShown blocks subsequent MaybePrintTUISummary within cooldown.
	homeRecorded := t.TempDir()
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	if err := RecordShown(DefaultStatePath(homeRecorded), now); err != nil {
		t.Fatalf("RecordShown failed: %v", err)
	}
	buf.Reset()
	printed, err = MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: homeRecorded,
		Now:     func() time.Time { return now.Add(24 * time.Hour) },
		Getenv:  mapEnv(nil),
		IsTTY:   boolPtr(true),
	})
	if err != nil || printed || buf.Len() != 0 {
		t.Fatalf("RecordShown did not enforce cooldown: printed=%t err=%v out=%q", printed, err, buf.String())
	}
}

func TestMaybePrintCLISummary_AndSharedCooldown(t *testing.T) {
	home := t.TempDir()
	t0 := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	var buf bytes.Buffer
	printed, err := MaybePrintCLISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: home,
		Now:     func() time.Time { return t0 },
		Getenv:  mapEnv(map[string]string{"TERM": "xterm-256color"}),
		IsTTY:   boolPtr(true),
	})
	if err != nil || !printed {
		t.Fatalf("CLI notice failed: printed=%t err=%v", printed, err)
	}
	out := buf.String()
	for _, want := range []string{"If macdisk helped, buy a coffee:", URL, "\x1b]8;;", DisableEnv + "=1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("CLI output %q missing %q", out, want)
		}
	}

	// TUI summary in the same HomeDir 1 day later is blocked by shared cooldown.
	buf.Reset()
	printed, err = MaybePrintTUISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: home,
		Now:     func() time.Time { return t0.Add(24 * time.Hour) },
		Getenv:  mapEnv(map[string]string{"TERM": "xterm-256color"}),
		IsTTY:   boolPtr(true),
	})
	if err != nil || printed || buf.Len() != 0 {
		t.Fatalf("TUI notice should share CLI cooldown: printed=%t err=%v out=%q", printed, err, buf.String())
	}

	// TERM=dumb emits plain URL without OSC 8.
	homeDumb := t.TempDir()
	buf.Reset()
	printed, err = MaybePrintCLISummary(&buf, 2*DefaultMinFreedBytes, Options{
		HomeDir: homeDumb,
		Now:     func() time.Time { return t0 },
		Getenv:  mapEnv(map[string]string{"TERM": "dumb"}),
		IsTTY:   boolPtr(true),
	})
	if err != nil || !printed {
		t.Fatalf("TERM=dumb CLI notice failed: printed=%t err=%v", printed, err)
	}
	out = buf.String()
	if !strings.Contains(out, URL) {
		t.Fatalf("TERM=dumb CLI output missing URL: %q", out)
	}
	if strings.Contains(out, "\x1b]8;;") {
		t.Fatalf("TERM=dumb CLI output should not emit OSC 8 sequence: %q", out)
	}
}
