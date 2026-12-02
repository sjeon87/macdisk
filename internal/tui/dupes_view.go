package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/dupes"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

var dupesSizeThresholds = []int64{
	1 * 1024 * 1024,
	10 * 1024 * 1024,
	50 * 1024 * 1024,
	100 * 1024 * 1024,
}

type dupesModel struct {
	result      *dupes.Result
	marked      map[string]bool
	groupCursor int
	groupScroll int
	copyCursor  int
	copyScroll  int
	focusCopies bool
	sizeIdx     int
	scanning    bool
	loaded      bool
	scanErr     string
	progress    dupes.Progress
}

func newDupesModel() dupesModel {
	return dupesModel{
		marked:  make(map[string]bool),
		sizeIdx: 0, // 1 MiB
	}
}

func (d *dupesModel) setResult(res *dupes.Result, err error) {
	d.scanning = false
	d.loaded = true
	if err != nil {
		d.scanErr = err.Error()
		return
	}
	d.scanErr = ""
	d.result = res
	d.marked = make(map[string]bool)
	d.groupCursor = 0
	d.groupScroll = 0
	d.copyCursor = 0
	d.copyScroll = 0
	d.focusCopies = false
}

func (d *dupesModel) applyDelete(succeeded []DeleteTarget) {
	if d.result == nil {
		return
	}
	deleted := make(map[string]bool, len(succeeded))
	for _, t := range succeeded {
		deleted[t.Path] = true
		delete(d.marked, t.Path)
	}

	var keptGroups []dupes.Group
	var totalReclaim int64
	for _, g := range d.result.Groups {
		var keptFiles []dupes.FileCopy
		for _, f := range g.Files {
			if !deleted[f.Path] {
				keptFiles = append(keptFiles, f)
			}
		}
		if len(keptFiles) >= 2 {
			g.Files = keptFiles
			g.ReclaimableBytes = g.FileSize * int64(len(keptFiles)-1)
			totalReclaim += g.ReclaimableBytes
			keptGroups = append(keptGroups, g)
		}
	}
	d.result.Groups = keptGroups
	d.result.TotalReclaimable = totalReclaim

	if d.groupCursor >= len(keptGroups) {
		d.groupCursor = len(keptGroups) - 1
	}
	if d.groupCursor < 0 {
		d.groupCursor = 0
	}
	d.copyCursor = 0
	d.copyScroll = 0
}

func (d *dupesModel) currentGroup() *dupes.Group {
	if d.result == nil || d.groupCursor < 0 || d.groupCursor >= len(d.result.Groups) {
		return nil
	}
	return &d.result.Groups[d.groupCursor]
}

func (d *dupesModel) markedTargets() []DeleteTarget {
	if d.result == nil {
		return nil
	}
	var out []DeleteTarget
	for _, g := range d.result.Groups {
		for _, f := range g.Files {
			if d.marked[f.Path] {
				out = append(out, DeleteTarget{
					Path:  f.Path,
					Label: filepath.Base(f.Path),
					Bytes: g.FileSize,
				})
			}
		}
	}
	return out
}

func (d *dupesModel) toggleFocusedCopy(app *Model) {
	grp := d.currentGroup()
	if grp == nil || d.copyCursor < 0 || d.copyCursor >= len(grp.Files) {
		return
	}
	p := grp.Files[d.copyCursor].Path
	if d.marked[p] {
		delete(d.marked, p)
		return
	}
	markedInGroup := 0
	for _, f := range grp.Files {
		if d.marked[f.Path] {
			markedInGroup++
		}
	}
	if markedInGroup+1 >= len(grp.Files) {
		app.setToast("Keep at least one copy in each duplicate group.", true)
		return
	}
	d.marked[p] = true
}

func (d *dupesModel) update(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	switch msg.String() {
	case "up":
		if d.focusCopies {
			if d.copyCursor > 0 {
				d.copyCursor--
			}
		} else {
			if d.groupCursor > 0 {
				d.groupCursor--
				d.copyCursor = 0
				d.copyScroll = 0
			}
		}
	case "down":
		if d.focusCopies {
			if grp := d.currentGroup(); grp != nil && d.copyCursor < len(grp.Files)-1 {
				d.copyCursor++
			}
		} else if d.result != nil {
			if d.groupCursor < len(d.result.Groups)-1 {
				d.groupCursor++
				d.copyCursor = 0
				d.copyScroll = 0
			}
		}
	case "g":
		if d.focusCopies {
			d.copyCursor = 0
			d.copyScroll = 0
		} else {
			d.groupCursor = 0
			d.groupScroll = 0
			d.copyCursor = 0
		}
	case "G":
		if d.focusCopies {
			if grp := d.currentGroup(); grp != nil && len(grp.Files) > 0 {
				d.copyCursor = len(grp.Files) - 1
			}
		} else if d.result != nil && len(d.result.Groups) > 0 {
			d.groupCursor = len(d.result.Groups) - 1
			d.copyCursor = 0
		}
	case "l", "right":
		if d.currentGroup() != nil {
			d.focusCopies = true
		}
	case "h", "left":
		d.focusCopies = false
	case "enter":
		if d.currentGroup() != nil {
			d.focusCopies = !d.focusCopies
		}
	case " ":
		d.toggleFocusedCopy(app)
	case "k":
		if d.result != nil {
			d.marked = dupes.SelectKeepOldest(d.result.Groups)
			app.setToast("Marked all duplicate copies except the oldest file.", false)
		}
	case "K":
		if d.result != nil {
			d.marked = dupes.SelectKeepNewest(d.result.Groups)
			app.setToast("Marked all duplicate copies except the newest file.", false)
		}
	case "u":
		d.marked = make(map[string]bool)
	case "[":
		if d.sizeIdx > 0 {
			d.sizeIdx--
			return app.startDupesScan()
		}
	case "]":
		if d.sizeIdx < len(dupesSizeThresholds)-1 {
			d.sizeIdx++
			return app.startDupesScan()
		}
	case "o":
		if grp := d.currentGroup(); grp != nil && d.copyCursor >= 0 && d.copyCursor < len(grp.Files) {
			return revealInFinderCmd(grp.Files[d.copyCursor].Path)
		}
	case "d":
		targets := d.markedTargets()
		if len(targets) == 0 {
			app.setToast("Mark duplicate copies with Space, k, or K first.", true)
			return nil
		}
		app.openDeleteModal(fsutil.ModeTrash, "dupes", "Move Duplicate Copies to Trash", "", targets)
	case "D":
		targets := d.markedTargets()
		if len(targets) == 0 {
			app.setToast("Mark duplicate copies with Space, k, or K first.", true)
			return nil
		}
		app.openDeleteModal(fsutil.ModePermanent, "dupes", "Delete Duplicate Copies Permanently", "Permanent delete removes duplicate copies without using Trash.", targets)
	case "r":
		return app.withVolumeRefresh(app.startDupesScan())
	}

	groupRows := maxInt(1, bodyHeight-4)
	copyRows := maxInt(1, bodyHeight-5)
	if d.groupCursor < d.groupScroll {
		d.groupScroll = d.groupCursor
	}
	if d.groupCursor >= d.groupScroll+groupRows {
		d.groupScroll = d.groupCursor - groupRows + 1
	}
	if d.copyCursor < d.copyScroll {
		d.copyScroll = d.copyCursor
	}
	if d.copyCursor >= d.copyScroll+copyRows {
		d.copyScroll = d.copyCursor - copyRows + 1
	}
	return nil
}

func (d *dupesModel) view(width, height int, spin spinner.Model) string {
	if d.scanning {
		stageLabel := "1/3 Collect files"
		switch d.progress.Stage {
		case "partial":
			stageLabel = fmt.Sprintf("2/3 Partial Hash (%d/%d)", d.progress.Processed, d.progress.Total)
		case "full":
			stageLabel = fmt.Sprintf("3/3 Full SHA-256 (%d/%d)", d.progress.Processed, d.progress.Total)
		}
		msg := fmt.Sprintf("%s Finding duplicate files...\n\nStage: %s", spin.View(), stageLabel)
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if d.scanErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Duplicate scan failed: "+d.scanErr))
	}

	var markedCount int
	var markedBytes int64
	if d.result != nil {
		for _, g := range d.result.Groups {
			for _, f := range g.Files {
				if d.marked[f.Path] {
					markedCount++
					markedBytes += g.FileSize
				}
			}
		}
	}

	groupCount := 0
	reclaimTotal := int64(0)
	if d.result != nil {
		groupCount = len(d.result.Groups)
		reclaimTotal = d.result.TotalReclaimable
	}

	topLeft := titleStyle.Render("Duplicate Files")
	topRight := mutedStyle.Render(fmt.Sprintf(
		"Min: %s ([/]) | Groups: %d | Reclaimable: %s | Marked: %d (%s)",
		format.FormatBytes(dupesSizeThresholds[d.sizeIdx]),
		groupCount,
		format.FormatBytes(reclaimTotal),
		markedCount,
		format.FormatBytes(markedBytes),
	))
	topLine := joinLeftRight(topLeft, topRight, width)

	boxH := height - 3
	if boxH < 4 {
		boxH = 4
	}

	if d.result == nil || len(d.result.Groups) == 0 {
		msg := mutedStyle.Render("No duplicate files found above the active size threshold.")
		return topLine + "\n" + activePanelBorderStyle.Width(width-2).Height(boxH).Render(msg)
	}

	leftW := width * 42 / 100
	if leftW < 30 {
		leftW = 30
	}
	rightW := width - leftW
	if rightW < 30 {
		rightW = 30
		leftW = width - rightW
	}

	leftContent := d.renderGroupsPane(leftW-2, boxH)
	rightContent := d.renderCopiesPane(rightW-2, boxH)

	leftStyle := activePanelBorderStyle
	rightStyle := panelBorderStyle
	if d.focusCopies {
		leftStyle = panelBorderStyle
		rightStyle = activePanelBorderStyle
	}

	leftBox := leftStyle.Width(leftW - 2).Height(boxH).Render(leftContent)
	rightBox := rightStyle.Width(rightW - 2).Height(boxH).Render(rightContent)
	return topLine + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, leftBox, rightBox)
}

func (d *dupesModel) renderGroupsPane(w, h int) string {
	rows := h - 1
	if rows < 1 {
		rows = 1
	}
	if d.groupCursor < d.groupScroll {
		d.groupScroll = d.groupCursor
	}
	if d.groupCursor >= d.groupScroll+rows {
		d.groupScroll = d.groupCursor - rows + 1
	}

	nameW := maxInt(8, w-16)
	lines := []string{ansi.Truncate(mutedStyle.Render(fmt.Sprintf("%-*s %4s %10s", nameW, "Sample", "Cpy", "Reclaim")), w, "")}

	end := d.groupScroll + rows
	if end > len(d.result.Groups) {
		end = len(d.result.Groups)
	}
	for i := d.groupScroll; i < end; i++ {
		g := d.result.Groups[i]
		sample := filepath.Base(g.Files[0].Path)
		isSel := i == d.groupCursor
		raw := fmt.Sprintf("%s %4d %10s",
			padRightWidth(format.TruncateEnd(sample, nameW), nameW),
			len(g.Files),
			format.FormatBytes(g.ReclaimableBytes),
		)
		if isSel {
			raw = selectedRowStyle.Render(raw)
		}
		lines = append(lines, RenderFullWidthRow(w, isSel, raw))
	}
	return strings.Join(lines, "\n")
}

func (d *dupesModel) renderCopiesPane(w, h int) string {
	grp := d.currentGroup()
	if grp == nil {
		return mutedStyle.Render("Select a group.")
	}

	rows := h - 2
	if rows < 1 {
		rows = 1
	}
	if d.copyCursor < d.copyScroll {
		d.copyScroll = d.copyCursor
	}
	if d.copyCursor >= d.copyScroll+rows {
		d.copyScroll = d.copyCursor - rows + 1
	}

	header := ansi.Truncate(titleStyle.Render(fmt.Sprintf("Size: %s each | SHA-256: %s", format.FormatBytes(grp.FileSize), format.TruncateEnd(grp.Hash, 16))), w, "…")
	colHdr := ansi.Truncate(mutedStyle.Render("    Path & Modified Time"), w, "")
	lines := []string{header, colHdr}

	pathW := maxInt(10, w-15)
	now := time.Now()
	end := d.copyScroll + rows
	if end > len(grp.Files) {
		end = len(grp.Files)
	}
	for i := d.copyScroll; i < end; i++ {
		f := grp.Files[i]
		isActiveSel := i == d.copyCursor && d.focusCopies
		mark := RenderCheckedMark(d.marked[f.Path], isActiveSel)
		tag := "   "
		if i == 0 {
			tag = "old"
		} else if i == len(grp.Files)-1 {
			tag = "new"
		}
		age := format.FormatAge(f.ModTime, now)
		p := padRightWidth(format.TruncateMiddle(f.Path, pathW), pathW)
		var row string
		if isActiveSel {
			row = mark + selectedRowStyle.Render(fmt.Sprintf(" %s %s %6s", p, tag, age))
		} else {
			row = fmt.Sprintf("%s %s %s %6s", mark, p, tag, age)
			if i == d.copyCursor {
				row = normalTextStyle.Render(row)
			}
		}
		lines = append(lines, RenderFullWidthRow(w, isActiveSel, row))
	}
	return strings.Join(lines, "\n")
}
