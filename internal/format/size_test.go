package format

import (
	"testing"
	"time"

	"github.com/rivo/uniseg"
	"golang.org/x/text/unicode/norm"
)

func TestFormatBytes(t *testing.T) {
	tests := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{1024 * 1024, "1.0 MiB"},
		{5 * 1024 * 1024 * 1024, "5.0 GiB"},
		{2 * 1024 * 1024 * 1024 * 1024, "2.0 TiB"},
		{-2048, "-2.0 KiB"},
	}

	for _, tc := range tests {
		got := FormatBytes(tc.in)
		if got != tc.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseSize(t *testing.T) {
	tests := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"0", 0, false},
		{"512B", 512, false},
		{"1k", 1024, false},
		{"1kb", 1000, false},
		{"1.5KiB", 1536, false},
		{"10MiB", 10 * 1024 * 1024, false},
		{"2MB", 2_000_000, false},
		{"1.5GiB", 1610612736, false},
		{"2GB", 2_000_000_000, false},
		{"1TiB", 1024 * 1024 * 1024 * 1024, false},
		{"1TB", 1_000_000_000_000, false},
		{"", 0, true},
		{"-5MiB", 0, true},
		{"10XB", 0, true},
		{"abc", 0, true},
	}

	for _, tc := range tests {
		got, err := ParseSize(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseSize(%q) err = %v, wantErr = %v", tc.in, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseSize(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseAge(t *testing.T) {
	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"0", 0, false},
		{"0d", 0, false},
		{"12h", 12 * time.Hour, false},
		{"5d", 5 * 24 * time.Hour, false},
		{"2w", 14 * 24 * time.Hour, false},
		{"3mo", 90 * 24 * time.Hour, false},
		{"1y", 365 * 24 * time.Hour, false},
		{"", 0, true},
		{"-1d", 0, true},
		{"10z", 0, true},
	}

	for _, tc := range tests {
		got, err := ParseAge(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseAge(%q) err = %v, wantErr = %v", tc.in, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseAge(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestFormatAge(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		mod  time.Time
		want string
	}{
		{time.Time{}, "-"},
		{now.Add(-2 * time.Hour), "today"},
		{now.Add(-5 * 24 * time.Hour), "5d"},
		{now.Add(-90 * 24 * time.Hour), "3mo"},
		{now.Add(-730 * 24 * time.Hour), "2y"},
	}

	for _, tc := range tests {
		got := FormatAge(tc.mod, now)
		if got != tc.want {
			t.Errorf("FormatAge(%v) = %q, want %q", tc.mod, got, tc.want)
		}
	}
}

func TestTruncateUnicodeWidth(t *testing.T) {
	korean := "한글테스트파일이름매우긴경로.txt"
	gotEnd := TruncateEnd(korean, 10)
	if w := uniseg.StringWidth(gotEnd); w > 10 {
		t.Errorf("TruncateEnd width = %d > 10 (%q)", w, gotEnd)
	}
	if gotEnd == korean {
		t.Errorf("TruncateEnd did not shorten %q", korean)
	}

	gotMid := TruncateMiddle("/Users/jeon/문서/아주긴폴더이름/결과파일.zip", 16)
	if w := uniseg.StringWidth(gotMid); w > 16 {
		t.Errorf("TruncateMiddle width = %d > 16 (%q)", w, gotMid)
	}

	if got := TruncateEnd("abc", 10); got != "abc" {
		t.Errorf("TruncateEnd short string = %q, want %q", got, "abc")
	}
	if got := TruncateMiddle("abc", 0); got != "" {
		t.Errorf("TruncateMiddle zero width = %q, want empty", got)
	}
}

func TestSanitizeDisplayKoreanNFDAndControl(t *testing.T) {
	nfc := "/Users/jeon/문서/한글파일이름테스트.pdf"
	nfd := norm.NFD.String(nfc)
	if nfd == nfc {
		t.Fatalf("expected NFD string to differ from NFC")
	}

	sanitized := SanitizeDisplay(nfd)
	if sanitized != nfc {
		t.Fatalf("SanitizeDisplay(NFD) = %q, want NFC %q", sanitized, nfc)
	}
	if !norm.NFC.IsNormalString(TruncateEnd(nfd, 16)) {
		t.Fatalf("TruncateEnd did not return NFC string")
	}
	if w := uniseg.StringWidth(TruncateEnd(nfd, 16)); w > 16 {
		t.Fatalf("TruncateEnd(NFD) width = %d > 16", w)
	}
	if !norm.NFC.IsNormalString(TruncateMiddle(nfd, 20)) {
		t.Fatalf("TruncateMiddle did not return NFC string")
	}
	if w := uniseg.StringWidth(TruncateMiddle(nfd, 20)); w > 20 {
		t.Fatalf("TruncateMiddle(NFD) width = %d > 20", w)
	}

	if got := SanitizeDisplay("Icon\r\n\tName\x1b"); got != "Icon   Name " {
		t.Fatalf("SanitizeDisplay control = %q, want %q", got, "Icon   Name ")
	}
}
