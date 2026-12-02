package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Tab identifies one of the five main views in the TUI.
type Tab int

const (
	TabExplorer Tab = iota
	TabCaches
	TabLarge
	TabDupes
	TabApps
)

// ParseTab parses a tab name string into a Tab value.
func ParseTab(name string) (Tab, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "explorer":
		return TabExplorer, true
	case "caches", "cache":
		return TabCaches, true
	case "large", "old":
		return TabLarge, true
	case "dupes", "duplicates", "dupe":
		return TabDupes, true
	case "apps", "app":
		return TabApps, true
	default:
		return TabExplorer, false
	}
}

// String returns the display label for a Tab.
func (t Tab) String() string {
	switch t {
	case TabExplorer:
		return "Explorer"
	case TabCaches:
		return "Caches"
	case TabLarge:
		return "Large & Old"
	case TabDupes:
		return "Duplicates"
	case TabApps:
		return "Apps"
	default:
		return "Explorer"
	}
}

// RenderHelpOverlay renders the keyboard shortcut modal.
func RenderHelpOverlay(width, height int) string {
	content := strings.Join([]string{
		titleStyle.Render("macdisk Keyboard Shortcuts"),
		"",
		normalTextStyle.Render("Global"),
		"  1..5        Switch tab",
		"  Tab/S-Tab   Cycle tabs",
		"  ?           Toggle help",
		"  q / Ctrl+C  Quit",
		"",
		normalTextStyle.Render("Explorer"),
		"  j/k, ↑/↓    Move cursor",
		"  Enter / l   Open directory",
		"  Backspace/h Open parent directory",
		"  Space / u   Select item / clear selection",
		"  /           Filter items",
		"  s / a / m   Cycle sort / toggle size mode / toggle treemap",
		"  o / d / D   Reveal in Finder / Move to Trash / Permanent delete",
		"  r           Rescan directory",
		"",
		normalTextStyle.Render("Caches"),
		"  Space / S   Toggle item / select SAFE targets",
		"  Enter / Esc Inspect target children / return",
		"  d / D / r   Move to Trash / Permanent delete / rescan",
		"",
		normalTextStyle.Render("Large & Old"),
		"  [ / ] / t   Change min size / cycle min age",
		"  s / a       Cycle sort / toggle allocated or apparent size",
		"  Space / o   Toggle item / reveal in Finder",
		"  d / D / r   Move to Trash / Permanent delete / rescan",
		"",
		normalTextStyle.Render("Duplicates"),
		"  ↑/↓         Move cursor",
		"  h/l / Enter Switch between groups and copies",
		"  Space       Toggle copy mark (keeps at least one copy)",
		"  k / K / u   Mark except oldest / except newest / clear",
		"  [ / ]       Change min size",
		"  d / D / r   Move to Trash / Permanent delete / rescan",
		"",
		normalTextStyle.Render("Apps"),
		"  v           Switch Installed Apps / Orphaned Leftovers",
		"  Enter / Esc Focus artifacts / return to list",
		"  Space / c   Toggle items / select Library data only",
		"  d / D / r   Move to Trash / Permanent delete / rescan",
		"",
		mutedStyle.Render("Press ? or Esc to close help."),
	}, "\n")

	boxWidth := 74
	if width > 0 && width-6 < boxWidth {
		boxWidth = width - 6
	}
	if boxWidth < 32 {
		boxWidth = 32
	}

	box := activePanelBorderStyle.Width(boxWidth).Padding(1, 2).Render(content)
	if width <= 0 || height <= 0 {
		return box
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}
