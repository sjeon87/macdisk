package support

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muesli/termenv"

	"github.com/jeon/macdisk/internal/format"
)

const (
	// URL points to the Buy Me a Coffee page for the project.
	URL = "https://www.buymeacoffee.com/lungo"
	// DisableEnv disables support notices when set to a true value.
	DisableEnv = "MACDISK_NO_SUPPORT"
	// DefaultMinFreedBytes sets the 1 GiB session threshold for exit notices.
	DefaultMinFreedBytes int64 = 1 << 30
	// DefaultCooldown sets the 30-day minimum interval between notices.
	DefaultCooldown = 30 * 24 * time.Hour
)

// State stores when macdisk last showed or opened the support link.
type State struct {
	LastShownAt time.Time `json:"last_shown_at,omitempty"`
	ShownCount  int       `json:"shown_count,omitempty"`
}

// Options configures eligibility, paths, and test hooks for support notices.
type Options struct {
	HomeDir       string
	StatePath     string
	MinFreedBytes int64
	Cooldown      time.Duration
	Now           func() time.Time
	Getenv        func(string) string
	IsTTY         *bool
}

// DefaultStatePath returns the JSON state path under homeDir.
func DefaultStatePath(homeDir string) string {
	if homeDir == "" {
		return ""
	}
	return filepath.Join(homeDir, ".local", "state", "macdisk", "support.json")
}

// FormatLink returns an OSC 8 hyperlink when useOSC8 is true, or rawURL otherwise.
func FormatLink(rawURL string, useOSC8 bool) string {
	if useOSC8 {
		return termenv.Hyperlink(rawURL, rawURL)
	}
	return rawURL
}

// RecordShown writes the current support timestamp and increments the count.
func RecordShown(statePath string, now time.Time) error {
	if statePath == "" {
		return nil
	}
	st, err := loadState(statePath)
	if err != nil {
		st = State{}
	}
	st.LastShownAt = now.UTC()
	st.ShownCount++
	return saveState(statePath, st)
}

// MaybePrintTUISummary prints a one-line post-exit support notice when eligible.
func MaybePrintTUISummary(w io.Writer, freedBytes int64, opts Options) (bool, error) {
	return maybePrint(w, freedBytes, opts, func(sizeText, link string) string {
		return fmt.Sprintf("macdisk freed %s this session. Buy a coffee: %s (hide: %s=1)\n", sizeText, link, DisableEnv)
	})
}

// MaybePrintCLISummary prints a one-line post-cleanup support notice when eligible.
func MaybePrintCLISummary(w io.Writer, freedBytes int64, opts Options) (bool, error) {
	return maybePrint(w, freedBytes, opts, func(_, link string) string {
		return fmt.Sprintf("If macdisk helped, buy a coffee: %s (hide: %s=1)\n", link, DisableEnv)
	})
}

func maybePrint(w io.Writer, freedBytes int64, opts Options, formatLine func(sizeText, link string) string) (bool, error) {
	if w == nil {
		return false, nil
	}

	minFreed := opts.MinFreedBytes
	if minFreed <= 0 {
		minFreed = DefaultMinFreedBytes
	}
	cooldown := opts.Cooldown
	if cooldown <= 0 {
		cooldown = DefaultCooldown
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	statePath := opts.StatePath
	if statePath == "" {
		statePath = DefaultStatePath(opts.HomeDir)
	}

	if freedBytes < minFreed {
		return false, nil
	}
	if envEnabled(getenv(DisableEnv)) || envEnabled(getenv("CI")) {
		return false, nil
	}

	isTTY := IsTerminal(w)
	if opts.IsTTY != nil {
		isTTY = *opts.IsTTY
	}
	if !isTTY || statePath == "" {
		return false, nil
	}

	st, err := loadState(statePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	now := nowFn().UTC()
	if !st.LastShownAt.IsZero() && now.Sub(st.LastShownAt) < cooldown {
		return false, nil
	}

	// Save state before printing so a read-only home folder does not cause repeated notices.
	st.LastShownAt = now
	st.ShownCount++
	if err := saveState(statePath, st); err != nil {
		return false, err
	}

	useOSC8 := !strings.EqualFold(strings.TrimSpace(getenv("TERM")), "dumb")
	link := FormatLink(URL, useOSC8)
	_, err = fmt.Fprint(w, formatLine(format.FormatBytes(freedBytes), link))
	return err == nil, err
}

func envEnabled(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false", "no":
		return false
	default:
		return true
	}
}

func loadState(statePath string) (State, error) {
	data, err := os.ReadFile(statePath)
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

func saveState(statePath string, st State) error {
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(statePath, data, 0o600)
}
