package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/large"
	"github.com/jeon/macdisk/internal/scanner"
)

var largeSizeThresholds = []int64{
	10 * 1024 * 1024,
	50 * 1024 * 1024,
	100 * 1024 * 1024,
	500 * 1024 * 1024,
	1024 * 1024 * 1024,
}

type agePreset struct {
	Label string
	Dur   time.Duration
}

var largeAgePresets = []agePreset{
	{Label: "Any", Dur: 0},
	{Label: "30d", Dur: 30 * 24 * time.Hour},
	{Label: "90d", Dur: 90 * 24 * time.Hour},
	{Label: "180d", Dur: 180 * 24 * time.Hour},
	{Label: "1y", Dur: 365 * 24 * time.Hour},
	{Label: "2y", Dur: 730 * 24 * time.Hour},
}

type largeModel struct {
	entries     []large.FileEntry
	selected    map[string]bool
	cursor      int
	scroll      int
	sizeIdx     int
	ageIdx      int
	sortBy      large.SortBy
	useApparent bool
	scanning    bool
	loaded      bool
	scanErr     string
}

func newLargeModel(useApparent bool) largeModel {
	return largeModel{
		selected:    make(map[string]bool),
		sizeIdx:     1, // 50 MiB default
		ageIdx:      0, // Any
		sortBy:      large.SortSize,
		useApparent: useApparent,
	}
}

func (l *largeModel) rebuildFromTree(tree *scanner.Node) {
	l.scanning = false
	l.loaded = true
	l.scanErr = ""
	if tree == nil {
		l.entries = nil
		return
	}
	l.entries = large.FindFromTree(tree, large.Options{
		MinSize:     largeSizeThresholds[l.sizeIdx],
		MinAge:      largeAgePresets[l.ageIdx].Dur,
		UseApparent: l.useApparent,
		SortBy:      l.sortBy,
		Limit:       250,
		Now:         time.Now(),
	})
	if l.cursor >= len(l.entries) {
		l.cursor = len(l.entries) - 1
	}
	if l.cursor < 0 {
		l.cursor = 0
	}
}

func (l *largeModel) applyDelete(succeeded []DeleteTarget) {
	deleted := make(map[string]bool, len(succeeded))
	for _, s := range succeeded {
		deleted[s.Path] = true
		delete(l.selected, s.Path)
	}
	kept := make([]large.FileEntry, 0, len(l.entries))
	for _, e := range l.entries {
		if !deleted[e.Path] {
			kept = append(kept, e)
		}
	}
	l.entries = kept
	if l.cursor >= len(l.entries) {
		l.cursor = len(l.entries) - 1
	}
	if l.cursor < 0 {
		l.cursor = 0
	}
}

func (l *largeModel) selectedTargets() []DeleteTarget {
	if len(l.selected) > 0 {
		var out []DeleteTarget
		for _, e := range l.entries {
			if l.selected[e.Path] {
				out = append(out, DeleteTarget{
					Path:  e.Path,
					Label: e.Name,
					Bytes: e.Size(l.useApparent),
				})
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if l.cursor >= 0 && l.cursor < len(l.entries) {
		e := l.entries[l.cursor]
		return []DeleteTarget{{
			Path:  e.Path,
			Label: e.Name,
			Bytes: e.Size(l.useApparent),
		}}
	}
	return nil
}

func (l *largeModel) update(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	switch msg.String() {
	case "j", "down":
		if l.cursor < len(l.entries)-1 {
			l.cursor++
		}
	case "k", "up":
		if l.cursor > 0 {
			l.cursor--
		}
	case "g":
		l.cursor = 0
		l.scroll = 0
	case "G":
		if len(l.entries) > 0 {
			l.cursor = len(l.entries) - 1
		}
	case "[":
		if l.sizeIdx > 0 {
			l.sizeIdx--
			l.rebuildFromTree(app.sharedTree)
		}
	case "]":
		if l.sizeIdx < len(largeSizeThresholds)-1 {
			l.sizeIdx++
			l.rebuildFromTree(app.sharedTree)
		}
	case "t":
		l.ageIdx = (l.ageIdx + 1) % len(largeAgePresets)
		l.rebuildFromTree(app.sharedTree)
	case "s":
		switch l.sortBy {
		case large.SortSize:
			l.sortBy = large.SortAge
		case large.SortAge:
			l.sortBy = large.SortScore
		default:
			l.sortBy = large.SortSize
		}
		l.rebuildFromTree(app.sharedTree)
	case "a":
		l.useApparent = !l.useApparent
		l.rebuildFromTree(app.sharedTree)
	case " ":
		if l.cursor >= 0 && l.cursor < len(l.entries) {
			p := l.entries[l.cursor].Path
			if l.selected[p] {
				delete(l.selected, p)
			} else {
				l.selected[p] = true
			}
		}
	case "u":
		l.selected = make(map[string]bool)
	case "o":
		if l.cursor >= 0 && l.cursor < len(l.entries) {
			return revealInFinderCmd(l.entries[l.cursor].Path)
		}
	case "d":
		targets := l.selectedTargets()
		if len(targets) > 0 {
			app.openDeleteModal(fsutil.ModeTrash, "large", "Move Large Files to Trash", "", targets)
		}
	case "D":
		targets := l.selectedTargets()
		if len(targets) > 0 {
			app.openDeleteModal(fsutil.ModePermanent, "large", "Delete Large Files Permanently", "Permanent delete removes files without using Trash.", targets)
		}
	case "r":
		return app.withVolumeRefresh(app.startLargeScan())
	}

	l.clampScroll(maxInt(1, bodyHeight-4))
	return nil
}

func (l *largeModel) clampScroll(listRows int) {
	if listRows < 1 {
		listRows = 1
	}
	if l.cursor < l.scroll {
		l.scroll = l.cursor
	}
	if l.cursor >= l.scroll+listRows {
		l.scroll = l.cursor - listRows + 1
	}
	if l.scroll < 0 {
		l.scroll = 0
	}
}

func (l *largeModel) view(width, height int, spin spinner.Model) string {
	if l.scanning {
		msg := fmt.Sprintf("%s Scanning files...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if l.scanErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Scan failed: "+l.scanErr))
	}

	sizeMode := "Allocated"
	if l.useApparent {
		sizeMode = "Apparent"
	}

	topLeft := titleStyle.Render("Large & Old Files")
	topRight := mutedStyle.Render(fmt.Sprintf(
		"Min Size: %s ([/]) | Min Age: %s (t) | Sort: %s (s) | Size: %s (a) | Matches: %d",
		format.FormatBytes(largeSizeThresholds[l.sizeIdx]),
		largeAgePresets[l.ageIdx].Label,
		string(l.sortBy),
		sizeMode,
		len(l.entries),
	))
	topLine := joinLeftRight(topLeft, topRight, width)

	boxH := height - 3
	if boxH < 4 {
		boxH = 4
	}
	listRows := boxH - 1
	if listRows < 1 {
		listRows = 1
	}
	l.clampScroll(listRows)

	if len(l.entries) == 0 {
		msg := mutedStyle.Render("No files match the active size and age filters.")
		box := activePanelBorderStyle.Width(width - 2).Height(boxH).Render(msg)
		return topLine + "\n" + box
	}

	innerW := maxInt(10, width-2)
	sizeW := 10
	ageW := 7
	pathW := maxInt(8, innerW-sizeW-ageW-6)

	hdr := ansi.Truncate(mutedStyle.Render(fmt.Sprintf("    %-*s %*s %*s", pathW, "Path", ageW, "Age", sizeW, "Size")), innerW, "")
	lines := []string{hdr}

	now := time.Now()
	end := l.scroll + listRows
	if end > len(l.entries) {
		end = len(l.entries)
	}
	for i := l.scroll; i < end; i++ {
		e := l.entries[i]
		isSel := i == l.cursor
		mark := RenderCheckedMark(l.selected[e.Path], isSel)
		p := padRightWidth(format.TruncateMiddle(e.Path, pathW), pathW)
		ageStr := format.FormatAge(e.ModTime, now)
		szStr := format.FormatBytes(e.Size(l.useApparent))

		var row string
		if isSel {
			row = mark + selectedRowStyle.Render(fmt.Sprintf(" %s %*s %*s", p, ageW, ageStr, sizeW, szStr))
		} else {
			row = fmt.Sprintf("%s %s %*s %*s", mark, p, ageW, ageStr, sizeW, szStr)
		}
		lines = append(lines, RenderFullWidthRow(innerW, isSel, row))
	}

	box := activePanelBorderStyle.Width(innerW).Height(boxH).Render(strings.Join(lines, "\n"))
	return topLine + "\n" + box
}
