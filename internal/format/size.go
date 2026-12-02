package format

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/rivo/uniseg"
	"golang.org/x/text/unicode/norm"
)

const (
	kib = int64(1024)
	mib = 1024 * kib
	gib = 1024 * mib
	tib = 1024 * gib

	kb = int64(1000)
	mb = 1000 * kb
	gb = 1000 * mb
	tb = 1000 * gb
)

// FormatBytes formats a byte count with IEC binary units.
func FormatBytes(n int64) string {
	if n < 0 {
		if n == math.MinInt64 {
			return "-" + FormatBytes(math.MaxInt64)
		}
		return "-" + FormatBytes(-n)
	}
	if n < kib {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	val := float64(n) / 1024.0
	idx := 0
	for val >= 1024.0 && idx < len(units)-1 {
		val /= 1024.0
		idx++
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

// ParseSize parses a human-readable size string into bytes.
// Supported units are B, K, KB, KiB, M, MB, MiB, G, GB, GiB, T, TB, and TiB.
func ParseSize(s string) (int64, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, fmt.Errorf("size string is empty")
	}

	cut := 0
	for cut < len(trimmed) {
		ch := trimmed[cut]
		if (ch >= '0' && ch <= '9') || ch == '.' || ch == '+' || ch == '-' {
			cut++
			continue
		}
		break
	}
	if cut == 0 {
		return 0, fmt.Errorf("invalid size %q: missing numeric value", s)
	}

	numStr := strings.TrimSpace(trimmed[:cut])
	unitStr := strings.ToUpper(strings.TrimSpace(trimmed[cut:]))

	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid size %q: bad numeric value", s)
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid size %q: negative value is not allowed", s)
	}

	var mult int64
	switch unitStr {
	case "", "B":
		mult = 1
	case "K", "KIB":
		mult = kib
	case "KB":
		mult = kb
	case "M", "MIB":
		mult = mib
	case "MB":
		mult = mb
	case "G", "GIB":
		mult = gib
	case "GB":
		mult = gb
	case "T", "TIB":
		mult = tib
	case "TB":
		mult = tb
	default:
		return 0, fmt.Errorf("invalid size %q: unknown unit %q", s, trimmed[cut:])
	}

	bytes := val * float64(mult)
	if bytes > float64(math.MaxInt64) {
		return 0, fmt.Errorf("invalid size %q: value overflows int64", s)
	}
	return int64(math.Round(bytes)), nil
}

// ParseAge parses a duration string that uses h, d, w, mo, or y units.
func ParseAge(s string) (time.Duration, error) {
	trimmed := strings.TrimSpace(strings.ToLower(s))
	if trimmed == "" {
		return 0, fmt.Errorf("age string is empty")
	}
	if trimmed == "0" {
		return 0, nil
	}

	type unitDef struct {
		suffix string
		scale  time.Duration
	}
	units := []unitDef{
		{suffix: "mo", scale: 30 * 24 * time.Hour},
		{suffix: "y", scale: 365 * 24 * time.Hour},
		{suffix: "w", scale: 7 * 24 * time.Hour},
		{suffix: "d", scale: 24 * time.Hour},
		{suffix: "h", scale: time.Hour},
		{suffix: "m", scale: time.Minute},
		{suffix: "s", scale: time.Second},
	}

	for _, u := range units {
		if strings.HasSuffix(trimmed, u.suffix) {
			numPart := strings.TrimSpace(strings.TrimSuffix(trimmed, u.suffix))
			val, err := strconv.ParseFloat(numPart, 64)
			if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
				return 0, fmt.Errorf("invalid age %q: bad numeric value", s)
			}
			if val < 0 {
				return 0, fmt.Errorf("invalid age %q: negative value is not allowed", s)
			}
			durFloat := val * float64(u.scale)
			if durFloat > float64(math.MaxInt64) {
				return 0, fmt.Errorf("invalid age %q: duration overflows int64", s)
			}
			return time.Duration(math.Round(durFloat)), nil
		}
	}

	return 0, fmt.Errorf("invalid age %q: use h, d, w, mo, or y suffix", s)
}

// FormatAge returns a compact age label relative to now.
func FormatAge(modTime, now time.Time) string {
	if modTime.IsZero() {
		return "-"
	}
	diff := now.Sub(modTime)
	if diff < 24*time.Hour {
		return "today"
	}
	days := int(diff / (24 * time.Hour))
	if days < 30 {
		return fmt.Sprintf("%dd", days)
	}
	if days < 365 {
		months := days / 30
		if months < 1 {
			months = 1
		}
		return fmt.Sprintf("%dmo", months)
	}
	years := days / 365
	if years < 1 {
		years = 1
	}
	return fmt.Sprintf("%dy", years)
}

// SanitizeDisplay normalizes text to Unicode NFC and replaces control runes with spaces.
func SanitizeDisplay(s string) string {
	nfc := norm.NFC.String(s)
	var b strings.Builder
	b.Grow(len(nfc))
	for _, r := range nfc {
		if r == '\r' || r == '\n' || r == '\t' || unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// DisplayWidth returns the terminal column width of sanitized text.
func DisplayWidth(s string) int {
	return uniseg.StringWidth(SanitizeDisplay(s))
}

// TruncateEnd cuts s from the right so its display width is at most maxWidth.
func TruncateEnd(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	clean := SanitizeDisplay(s)
	if uniseg.StringWidth(clean) <= maxWidth {
		return clean
	}
	const ellipsis = "…"
	ew := uniseg.StringWidth(ellipsis)
	if maxWidth <= ew {
		return takePrefixWidth(ellipsis, maxWidth)
	}
	return takePrefixWidth(clean, maxWidth-ew) + ellipsis
}

// TruncateMiddle cuts the middle of s so its display width is at most maxWidth.
func TruncateMiddle(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	clean := SanitizeDisplay(s)
	if uniseg.StringWidth(clean) <= maxWidth {
		return clean
	}
	const ellipsis = "…"
	ew := uniseg.StringWidth(ellipsis)
	if maxWidth <= ew {
		return takePrefixWidth(ellipsis, maxWidth)
	}

	avail := maxWidth - ew
	leftBudget := avail / 2
	rightBudget := avail - leftBudget
	if leftBudget == 0 && rightBudget > 1 {
		leftBudget = 1
		rightBudget--
	}

	left := takePrefixWidth(clean, leftBudget)
	right := takeSuffixWidth(clean, rightBudget)
	return left + ellipsis + right
}

func takePrefixWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	var b strings.Builder
	w := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		gw := gr.Width()
		if w+gw > maxWidth {
			break
		}
		b.WriteString(gr.Str())
		w += gw
	}
	return b.String()
}

func takeSuffixWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	type graphemeItem struct {
		str   string
		width int
	}
	var clusters []graphemeItem
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		clusters = append(clusters, graphemeItem{str: gr.Str(), width: gr.Width()})
	}

	w := 0
	start := len(clusters)
	for i := len(clusters) - 1; i >= 0; i-- {
		gw := clusters[i].width
		if w+gw > maxWidth {
			break
		}
		w += gw
		start = i
	}
	var b strings.Builder
	for i := start; i < len(clusters); i++ {
		b.WriteString(clusters[i].str)
	}
	return b.String()
}
