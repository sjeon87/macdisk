package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/jeon/macdisk/internal/support"
)

// Tab identifies one of the nine main views in the TUI.
type Tab int

const (
	TabExplorer Tab = iota
	TabCaches
	TabLarge
	TabDupes
	TabApps
	TabAgents
	TabDevTools
	TabProjects
	TabInstallers
)

// tabCount is the number of main views.
const tabCount = TabInstallers + 1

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
	case "agents", "agent", "ai":
		return TabAgents, true
	case "devtools", "dev", "tools", "dev-tools":
		return TabDevTools, true
	case "projects", "project", "purge":
		return TabProjects, true
	case "installers", "installer", "dmg":
		return TabInstallers, true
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
	case TabAgents:
		return "Agents"
	case TabDevTools:
		return "Dev Tools"
	case TabProjects:
		return "Projects"
	case TabInstallers:
		return "Installers"
	default:
		return "Explorer"
	}
}

// ShortString returns the compact label for a Tab. The tab bar uses it in narrow terminals.
func (t Tab) ShortString() string {
	switch t {
	case TabExplorer:
		return "Exp"
	case TabCaches:
		return "Cache"
	case TabLarge:
		return "Large"
	case TabDupes:
		return "Dupes"
	case TabApps:
		return "Apps"
	case TabAgents:
		return "AI"
	case TabDevTools:
		return "Dev"
	case TabProjects:
		return "Proj"
	case TabInstallers:
		return "Inst"
	default:
		return t.String()
	}
}

// RenderHelpOverlay renders the keyboard shortcut modal.
func RenderHelpOverlay(width, height int) string {
	content := strings.Join([]string{
		titleStyle.Render("macdisk Keyboard Shortcuts"),
		"",
		normalTextStyle.Render("Global"),
		"  1..9        Switch tab",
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
		normalTextStyle.Render("Caches & Snapshots"),
		"  v           Switch Caches / APFS Snapshots",
		"  Space / S   Toggle item / select SAFE targets",
		"  Enter / Esc Inspect target children / return",
		"  T           Thin local Time Machine snapshots (Snapshots view)",
		"  d / D / r   Move to Trash / Permanent delete / rescan",
		"  x           Open the tool command for this target in Dev Tools",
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
		normalTextStyle.Render("Agents & Local Models"),
		"  v           Switch AI Agent Sessions / Local AI Models",
		"  Enter / Esc Focus items / return to list",
		"  Space / S   Toggle items / select SAFE items",
		"  t / f / s   Cycle min age / kind filter / sort",
		"  o / d / D   Reveal in Finder / Move to Trash / Permanent delete",
		"  r           Rescan active view",
		"",
		normalTextStyle.Render("Dev Tools"),
		"  Space / u   Toggle command / clear selection",
		"  O / S       Select SAFE optimize commands / all SAFE commands",
		"  f / r       Cycle filter (All, Ready, Optimize, Purge) / refresh",
		"  Enter       Confirm and run selected commands",
		"  Esc         Cancel a running command",
		"",
		normalTextStyle.Render("Projects"),
		"  Space / S   Toggle folder / select SAFE stale folders",
		"  f / t / s   Cycle profile filter / min age / sort",
		"  o / d / D   Reveal in Finder / Move to Trash / Permanent delete",
		"  r           Rescan project directories",
		"",
		normalTextStyle.Render("Installers"),
		"  Space / S   Toggle item / select visible stale installers",
		"  f / t / s   Cycle kind filter / min age / sort",
		"  o / d / D   Reveal in Finder / Move to Trash / Permanent delete",
		"  r           Rescan installer directories",
		"",
		mutedStyle.Render("Support: " + support.URL + " (press b to open)"),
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
