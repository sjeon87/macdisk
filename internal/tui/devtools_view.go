package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/devtools"
	"github.com/jeon/macdisk/internal/format"
)

type devtoolsPhase int

const (
	devPhaseList devtoolsPhase = iota
	devPhaseConfirm
	devPhaseRunning
	devPhaseResults
)

type devtoolsDoneMsg struct {
	Report devtools.Report
	Err    error
}

// devFilter limits the rows of the Dev Tools tab.
type devFilter int

const (
	devFilterAll devFilter = iota
	devFilterReady
	devFilterOptimize
	devFilterPurge
	devFilterCount
)

func (f devFilter) String() string {
	switch f {
	case devFilterReady:
		return "Ready"
	case devFilterOptimize:
		return "Optimize"
	case devFilterPurge:
		return "Purge"
	default:
		return "All"
	}
}

func (f devFilter) match(st devtools.Status) bool {
	switch f {
	case devFilterReady:
		return st.Installed
	case devFilterOptimize:
		return st.Kind == devtools.KindOptimize
	case devFilterPurge:
		return st.Kind == devtools.KindPurge
	default:
		return true
	}
}

// devtoolsModel is the Dev Tools tab. It runs the built-in cleanup commands of developer tools.
// The list is the tab body. The confirm, running, and results steps show as overlays.
type devtoolsModel struct {
	loaded      bool
	phase       devtoolsPhase
	statuses    []devtools.Status
	linkedBytes map[string]int64
	linkedNames map[string]string
	selected    map[string]bool
	filter      devFilter
	cursor      int // index into visible()
	scroll      int // first list line on screen
	queue       []devtools.Status
	progress    devtools.Progress
	report      devtools.Report
	runErr      string
}

func newDevtoolsModel() devtoolsModel {
	return devtoolsModel{
		selected:    make(map[string]bool),
		linkedBytes: make(map[string]int64),
		linkedNames: make(map[string]string),
	}
}

// setStatuses replaces the resolved commands. It keeps the selection of commands that are still installed.
func (d *devtoolsModel) setStatuses(statuses []devtools.Status) {
	d.loaded = true
	d.statuses = statuses
	kept := make(map[string]bool)
	for _, st := range statuses {
		if st.Installed && d.selected[st.ID] {
			kept[st.ID] = true
		}
	}
	d.selected = kept
	d.clampCursor()
}

func (d *devtoolsModel) setCacheSizes(targets []caches.CacheTarget) {
	d.linkedBytes = make(map[string]int64, len(targets))
	d.linkedNames = make(map[string]string, len(targets))
	for _, t := range targets {
		d.linkedNames[t.ID] = t.Name
		if t.Exists {
			d.linkedBytes[t.ID] = t.SizeBytes
		}
	}
}

// linkedSize returns the scanned size of the cache targets linked to st.
func (d *devtoolsModel) linkedSize(st devtools.Status) (int64, bool) {
	var total int64
	found := false
	for _, id := range st.CacheTargetIDs {
		if b, ok := d.linkedBytes[id]; ok {
			total += b
			found = true
		}
	}
	return total, found
}

func (d *devtoolsModel) visible() []int {
	idx := make([]int, 0, len(d.statuses))
	for i, st := range d.statuses {
		if d.filter.match(st) {
			idx = append(idx, i)
		}
	}
	return idx
}

func (d *devtoolsModel) clampCursor() {
	n := len(d.visible())
	if d.cursor >= n {
		d.cursor = n - 1
	}
	if d.cursor < 0 {
		d.cursor = 0
	}
}

func (d *devtoolsModel) current() (devtools.Status, bool) {
	vis := d.visible()
	if d.cursor < 0 || d.cursor >= len(vis) {
		return devtools.Status{}, false
	}
	return d.statuses[vis[d.cursor]], true
}

// focusTarget shows all rows and moves the cursor to the first installed command linked to targetID.
func (d *devtoolsModel) focusTarget(targetID string) bool {
	idx := devtools.ForCacheTarget(d.statuses, targetID)
	if len(idx) == 0 {
		return false
	}
	d.filter = devFilterAll
	pick := idx[0]
	for _, i := range idx {
		if d.statuses[i].Installed {
			pick = i
			break
		}
	}
	d.cursor = pick
	return true
}

func (d *devtoolsModel) installedCount() int {
	n := 0
	for _, st := range d.statuses {
		if st.Installed {
			n++
		}
	}
	return n
}

// chosen returns the selected commands, or the command at the cursor when nothing is selected.
func (d *devtoolsModel) chosen() []devtools.Status {
	var out []devtools.Status
	for _, st := range d.statuses {
		if d.selected[st.ID] && st.Installed {
			out = append(out, st)
		}
	}
	if len(out) == 0 {
		if st, ok := d.current(); ok && st.Installed {
			out = append(out, st)
		}
	}
	return out
}

// overlayActive reports whether the confirm, running, or results step owns the screen and the keys.
func (d *devtoolsModel) overlayActive() bool {
	return d.phase != devPhaseList
}

func (d *devtoolsModel) update(msg tea.KeyMsg, app *Model) tea.Cmd {
	key := msg.String()
	switch d.phase {
	case devPhaseRunning:
		if key == "esc" {
			if cancel, ok := app.cancels["devtools"]; ok {
				cancel()
			}
			app.setToast("Canceling dev tool commands...", true)
		}
		return nil
	case devPhaseConfirm:
		switch key {
		case "y", "Y", "enter":
			return app.startDevtoolsRun(d.queue)
		case "n", "N", "esc":
			d.phase = devPhaseList
			d.queue = nil
		}
		return nil
	case devPhaseResults:
		switch key {
		case "esc", "enter", "q", "backspace":
			d.phase = devPhaseList
		}
		return nil
	}

	vis := d.visible()
	switch key {
	case "j", "down":
		if d.cursor < len(vis)-1 {
			d.cursor++
		}
	case "k", "up":
		if d.cursor > 0 {
			d.cursor--
		}
	case "g", "home":
		d.cursor = 0
	case "G", "end":
		d.cursor = len(vis) - 1
	case "pgdown":
		d.cursor += 10
	case "pgup":
		d.cursor -= 10
	case " ":
		if st, ok := d.current(); ok {
			if !st.Installed {
				app.setToast(fmt.Sprintf("%s is not installed.", st.Missing), true)
				return nil
			}
			if d.selected[st.ID] {
				delete(d.selected, st.ID)
			} else {
				d.selected[st.ID] = true
			}
		}
	case "S":
		for _, st := range d.statuses {
			if st.Installed && st.Safety == caches.SafetySafe {
				d.selected[st.ID] = true
			}
		}
	case "O":
		for _, st := range d.statuses {
			if st.Installed && st.Safety == caches.SafetySafe && st.Kind == devtools.KindOptimize {
				d.selected[st.ID] = true
			}
		}
	case "u", "esc":
		d.selected = make(map[string]bool)
	case "f":
		cur, ok := d.current()
		d.filter = (d.filter + 1) % devFilterCount
		d.cursor = 0
		if ok {
			for vi, i := range d.visible() {
				if d.statuses[i].ID == cur.ID {
					d.cursor = vi
					break
				}
			}
		}
	case "enter":
		q := d.chosen()
		if len(q) == 0 {
			app.setToast("Select an installed command first.", true)
			return nil
		}
		d.queue = q
		d.phase = devPhaseConfirm
	case "r":
		return app.withVolumeRefresh(app.refreshDevtools())
	}
	d.clampCursor()
	return nil
}

func kindLabel(k devtools.Kind) string {
	if k == devtools.KindOptimize {
		return "OPT  "
	}
	return "PURGE"
}

func kindTag(k devtools.Kind, selected bool) string {
	st := badgeCautionStyle
	if k == devtools.KindOptimize {
		st = badgeSafeStyle
	}
	if selected {
		st = st.Background(colorSelectedBg)
	}
	return st.Render(kindLabel(k))
}

// devListLine is one line of the list box: a category header or a command row.
type devListLine struct {
	header string
	vis    int // index into visible(), or -1 for a header
}

func (d *devtoolsModel) listLines() ([]devListLine, int) {
	vis := d.visible()
	lines := make([]devListLine, 0, len(vis)+4)
	cursorLine := 0
	lastCat := ""
	for vi, i := range vis {
		st := d.statuses[i]
		if st.Category != lastCat {
			lines = append(lines, devListLine{header: st.Category, vis: -1})
			lastCat = st.Category
		}
		if vi == d.cursor {
			cursorLine = len(lines)
		}
		lines = append(lines, devListLine{vis: vi})
	}
	return lines, cursorLine
}

func (d *devtoolsModel) view(width, height int, spin spinner.Model) string {
	if !d.loaded {
		msg := fmt.Sprintf("%s Looking for developer tools...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}

	selCount := 0
	for _, st := range d.statuses {
		if d.selected[st.ID] {
			selCount++
		}
	}
	topLine := joinLeftRight(
		titleStyle.Render("Developer Tool Commands"),
		mutedStyle.Render(fmt.Sprintf("Filter: %s | Ready: %d/%d | Selected: %d",
			d.filter, d.installedCount(), len(d.statuses), selCount)),
		width,
	)

	detailH := 5
	if height < 18 {
		detailH = 4
	}
	listBoxH := height - detailH - 3
	if listBoxH < 3 {
		listBoxH = 3
	}
	innerW := maxInt(10, width-2)

	lines, cursorLine := d.listLines()
	if cursorLine < d.scroll {
		d.scroll = cursorLine
		// Show the category header above the first row on screen.
		if d.scroll > 0 && lines[d.scroll-1].vis < 0 {
			d.scroll--
		}
	}
	if cursorLine >= d.scroll+listBoxH {
		d.scroll = cursorLine - listBoxH + 1
	}
	if d.scroll > len(lines)-listBoxH {
		d.scroll = maxInt(0, len(lines)-listBoxH)
	}
	if d.scroll < 0 {
		d.scroll = 0
	}

	vis := d.visible()
	toolW := 11
	sizeW := 10
	// mark(3) badge(9) kind(5) tool size and five spaces.
	nameW := maxInt(10, innerW-3-9-5-toolW-sizeW-5)
	rendered := make([]string, 0, listBoxH)
	for li := d.scroll; li < len(lines) && len(rendered) < listBoxH; li++ {
		ln := lines[li]
		if ln.vis < 0 {
			rendered = append(rendered, ansi.Truncate(titleStyle.Render("  "+ln.header), innerW, "…"))
			continue
		}
		st := d.statuses[vis[ln.vis]]
		isSel := ln.vis == d.cursor
		mark := RenderCheckedMark(d.selected[st.ID], isSel)
		tool := padRightWidth(format.TruncateEnd(st.Tool, toolW), toolW)
		name := padRightWidth(format.TruncateEnd(st.Name, nameW), nameW)
		sizeText := ""
		if b, ok := d.linkedSize(st); ok {
			sizeText = format.FormatBytes(b)
		}
		if !st.Installed {
			sizeText = "missing"
		}
		var row string
		switch {
		case isSel:
			row = mark + selectedRowStyle.Render(" ") + RenderSafetyBadgeSelected(st.Safety) +
				selectedRowStyle.Render(" ") + kindTag(st.Kind, true) +
				selectedRowStyle.Render(fmt.Sprintf(" %s %s %s", tool, name, padLeftWidth(sizeText, sizeW)))
		case !st.Installed:
			row = mark + " " + mutedStyle.Render(fmt.Sprintf("%-9s %s %s %s %s",
				"["+strings.ToUpper(string(st.Safety))+"]", kindLabel(st.Kind), tool, name, padLeftWidth(sizeText, sizeW)))
		default:
			row = fmt.Sprintf("%s %s %s %s %s %s", mark, RenderSafetyBadge(st.Safety), kindTag(st.Kind, false), tool, name, padLeftWidth(sizeText, sizeW))
		}
		rendered = append(rendered, RenderFullWidthRow(innerW, isSel, row))
	}
	if len(vis) == 0 {
		rendered = append(rendered, mutedStyle.Render("No commands match the filter. Press f to change the filter."))
	}
	listBox := activePanelBorderStyle.Width(innerW).Height(listBoxH).Render(strings.Join(rendered, "\n"))

	var detail []string
	if st, ok := d.current(); ok {
		cmdLine := normalTextStyle.Render("$ " + st.ResolvedCommandLine())
		where := mutedStyle.Render("  " + format.SanitizeDisplay(st.Path))
		if !st.Installed {
			where = toastErrorStyle.Render("  not available: " + st.Missing + " not found")
		}
		detail = append(detail, ansi.Truncate(cmdLine+where, innerW, "…"))
		detail = append(detail, format.TruncateEnd(st.Description, innerW))
		detail = append(detail, mutedStyle.Render(format.TruncateEnd(d.linkedText(st), innerW)))
	}
	maxDetail := maxInt(1, detailH-2)
	if len(detail) > maxDetail {
		detail = detail[:maxDetail]
	}
	detailBox := panelBorderStyle.Width(innerW).Height(maxDetail).Render(strings.Join(detail, "\n"))

	return topLine + "\n" + listBox + "\n" + detailBox
}

func (d *devtoolsModel) linkedText(st devtools.Status) string {
	if len(st.CacheTargetIDs) == 0 {
		return "No linked cache folder. macdisk does not measure the freed space."
	}
	var parts []string
	for _, id := range st.CacheTargetIDs {
		name := d.linkedNames[id]
		if name == "" {
			name = id
		}
		if b, ok := d.linkedBytes[id]; ok {
			parts = append(parts, fmt.Sprintf("%s (%s)", name, format.FormatBytes(b)))
		} else {
			parts = append(parts, name)
		}
	}
	return "Linked cache: " + strings.Join(parts, ", ")
}

func (d *devtoolsModel) boxWidth(width int) int {
	w := 104
	if width > 0 && width-4 < w {
		w = width - 4
	}
	if w < 40 {
		w = 40
	}
	return w
}

// overlayView renders the confirm, running, or results step centered in width by height.
func (d *devtoolsModel) overlayView(width, height int, spin spinner.Model) string {
	innerW := d.boxWidth(width) - 4
	var content string
	borderColor := colorPrimary
	switch d.phase {
	case devPhaseConfirm:
		content = d.viewConfirm(innerW, height-2)
		borderColor = colorCaution
	case devPhaseRunning:
		content = d.viewRunning(innerW, spin)
	case devPhaseResults:
		content = d.viewResults(innerW, height-2)
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1).
		Width(d.boxWidth(width)).
		Render(content)
	if width <= 0 || height <= 0 {
		return box
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

// clipLines keeps at most max lines. When it drops lines, the last kept line tells how many it dropped.
func clipLines(lines []string, max int) []string {
	if max < 1 {
		max = 1
	}
	if len(lines) <= max {
		return lines
	}
	kept := append([]string(nil), lines[:max-1]...)
	return append(kept, mutedStyle.Render(fmt.Sprintf("  ... and %d more lines", len(lines)-(max-1))))
}

func (d *devtoolsModel) viewConfirm(innerW, maxH int) string {
	lines := []string{
		badgeCautionStyle.Render("Run Dev Tool Commands"),
		"",
		format.TruncateEnd(fmt.Sprintf("Commands: %d. They run in order. A failure does not stop the rest.", len(d.queue)), innerW),
		"",
	}
	hasCaution := false
	var body []string
	for _, st := range d.queue {
		body = append(body, ansi.Truncate("  $ "+st.ResolvedCommandLine(), innerW, "…"))
		if st.Safety == caches.SafetyCaution {
			hasCaution = true
			body = append(body, badgeCautionStyle.Render(format.TruncateEnd("    CAUTION: "+st.Description, innerW)))
		}
	}
	footer := []string{""}
	if hasCaution {
		footer = append(footer, toastErrorStyle.Render(format.TruncateEnd("CAUTION commands can remove data that you cannot get back.", innerW)))
	}
	footer = append(footer, normalTextStyle.Render(format.TruncateEnd("Press y or Enter to run. Press n or Esc to go back.", innerW)))
	lines = append(lines, clipLines(body, maxH-2-len(lines)-len(footer))...)
	lines = append(lines, footer...)
	return strings.Join(lines, "\n")
}

func (d *devtoolsModel) viewRunning(innerW int, spin spinner.Model) string {
	total := d.progress.Total
	if total < 1 {
		total = len(d.queue)
	}
	ratio := 0.0
	if total > 0 {
		ratio = float64(d.progress.Index) / float64(total)
	}
	barW := maxInt(10, innerW-20)
	lines := []string{
		titleStyle.Render(spin.View() + " Running dev tool commands..."),
		"",
		fmt.Sprintf("%s  %d / %d", RenderBar(ratio, barW), d.progress.Index+1, total),
	}
	if cur := d.progress.Command; cur.ID != "" {
		lines = append(lines, ansi.Truncate(mutedStyle.Render("Now: ")+"$ "+cur.ResolvedCommandLine(), innerW, "…"))
	}
	lines = append(lines, "", mutedStyle.Render(format.TruncateEnd("Press Esc to cancel the run. Press Ctrl+C to cancel and quit.", innerW)))
	return strings.Join(lines, "\n")
}

func (d *devtoolsModel) viewResults(innerW, maxH int) string {
	title := toastSuccessStyle.Render("Dev Tool Commands Finished")
	if d.report.Failed > 0 || d.runErr != "" {
		title = toastErrorStyle.Render("Dev Tool Commands Finished with Errors")
	}
	lines := []string{
		title,
		"",
		format.TruncateEnd(fmt.Sprintf("Commands: %d   Skipped: %d   Failed: %d   Freed in linked cache folders: %s",
			len(d.report.Results), d.report.Skipped, d.report.Failed, format.FormatBytes(d.report.FreedBytes)), innerW),
		"",
	}
	var body []string
	for _, r := range d.report.Results {
		state := toastSuccessStyle.Render("OK  ")
		if r.Skipped {
			state = badgeCautionStyle.Render("SKIP")
		} else if r.Error != "" {
			state = toastErrorStyle.Render("FAIL")
		}
		freed := "-"
		if r.Measured {
			freed = format.FormatBytes(r.FreedBytes)
		}
		head := fmt.Sprintf("%s %-26s %10s  %s", state, r.ID, freed, r.Duration.Round(100*time.Millisecond))
		body = append(body, ansi.Truncate(head, innerW, "…"))
		detail := r.Error
		if r.Skipped && r.SkipReason != "" {
			detail = r.SkipReason
		} else if detail == "" {
			detail = devtools.LastLine(r.Output)
		}
		if detail != "" {
			body = append(body, mutedStyle.Render(format.TruncateEnd("     "+format.SanitizeDisplay(detail), innerW)))
		}
	}
	var footer []string
	if d.runErr != "" {
		footer = append(footer, toastErrorStyle.Render(format.TruncateEnd("Run stopped: "+d.runErr, innerW)))
	}
	footer = append(footer, "", mutedStyle.Render("Press Enter or Esc to return to the list."))
	lines = append(lines, clipLines(body, maxH-2-len(lines)-len(footer))...)
	lines = append(lines, footer...)
	return strings.Join(lines, "\n")
}
