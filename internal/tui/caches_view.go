package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/devtools"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

type cachesModel struct {
	targets       []caches.CacheTarget
	selected      map[string]bool
	childSelected map[string]bool
	cursor        int
	scroll        int
	inspectIdx    int
	childCursor   int
	childScroll   int
	inChildren    bool
	scanning      bool
	loaded        bool
	scanErr       string
}

func newCachesModel() cachesModel {
	return cachesModel{
		selected:      make(map[string]bool),
		childSelected: make(map[string]bool),
		inspectIdx:    -1,
	}
}

func (c *cachesModel) setTargets(targets []caches.CacheTarget, err error) {
	c.scanning = false
	c.loaded = true
	if err != nil {
		c.scanErr = err.Error()
		return
	}
	c.scanErr = ""
	c.targets = targets
	c.selected = make(map[string]bool)
	c.childSelected = make(map[string]bool)
	c.inChildren = false
	c.inspectIdx = -1
	if c.cursor >= len(c.targets) {
		c.cursor = len(c.targets) - 1
	}
	if c.cursor < 0 {
		c.cursor = 0
	}
}

func (c *cachesModel) totalReclaimable() int64 {
	var total int64
	for _, t := range c.targets {
		if t.Exists {
			total += t.SizeBytes
		}
	}
	return total
}

func (c *cachesModel) update(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	if c.inChildren && c.inspectIdx >= 0 && c.inspectIdx < len(c.targets) {
		return c.updateChildren(msg, bodyHeight, app)
	}

	switch msg.String() {
	case "j", "down":
		if c.cursor < len(c.targets)-1 {
			c.cursor++
		}
	case "k", "up":
		if c.cursor > 0 {
			c.cursor--
		}
	case "g":
		c.cursor = 0
		c.scroll = 0
	case "G":
		if len(c.targets) > 0 {
			c.cursor = len(c.targets) - 1
		}
	case " ":
		if c.cursor >= 0 && c.cursor < len(c.targets) {
			t := c.targets[c.cursor]
			if t.Exists && t.SizeBytes > 0 {
				if c.selected[t.ID] {
					delete(c.selected, t.ID)
				} else {
					c.selected[t.ID] = true
				}
			}
		}
	case "S":
		for _, t := range c.targets {
			if t.Exists && t.SizeBytes > 0 && t.Safety == caches.SafetySafe {
				c.selected[t.ID] = true
			}
		}
	case "u":
		c.selected = make(map[string]bool)
	case "enter", "l":
		if c.cursor >= 0 && c.cursor < len(c.targets) {
			t := c.targets[c.cursor]
			if len(t.Children) > 0 {
				c.inChildren = true
				c.inspectIdx = c.cursor
				c.childCursor = 0
				c.childScroll = 0
				c.childSelected = make(map[string]bool)
			}
		}
	case "d":
		targets, hasTrash := c.gatherSelectedTargetItems()
		if len(targets) == 0 {
			return nil
		}
		if hasTrash {
			app.setToast("Trash requires D for permanent delete.", true)
			return nil
		}
		app.openDeleteModal(fsutil.ModeTrash, "caches", "Move Cache Items to Trash", "", targets)
	case "D":
		targets, _ := c.gatherSelectedTargetItems()
		if len(targets) == 0 {
			return nil
		}
		app.openDeleteModal(fsutil.ModePermanent, "caches", "Delete Cache Items Permanently", "Permanent delete removes cache data without using Trash.", targets)
	case "x":
		focus := ""
		if c.cursor >= 0 && c.cursor < len(c.targets) {
			focus = c.targets[c.cursor].ID
		}
		return app.openDevtools(focus)
	case "r":
		return app.withVolumeRefresh(app.startCachesScan())
	}

	detailH := 6
	if bodyHeight < 18 {
		detailH = 4
	}
	listBoxH := maxInt(5, bodyHeight-detailH-3)
	c.clampScroll(maxInt(1, listBoxH-2))
	return nil
}

func (c *cachesModel) updateChildren(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	target := c.targets[c.inspectIdx]
	switch msg.String() {
	case "esc", "h", "left", "backspace":
		c.inChildren = false
		c.inspectIdx = -1
		c.childSelected = make(map[string]bool)
		return nil
	case "j", "down":
		if c.childCursor < len(target.Children)-1 {
			c.childCursor++
		}
	case "k", "up":
		if c.childCursor > 0 {
			c.childCursor--
		}
	case " ":
		if c.childCursor >= 0 && c.childCursor < len(target.Children) {
			ch := target.Children[c.childCursor]
			if c.childSelected[ch.Path] {
				delete(c.childSelected, ch.Path)
			} else {
				c.childSelected[ch.Path] = true
			}
		}
	case "u":
		c.childSelected = make(map[string]bool)
	case "d":
		if target.Strategy == caches.StrategyEmptyTrash {
			app.setToast("Trash requires D for permanent delete.", true)
			return nil
		}
		items := c.gatherSelectedChildren(target)
		if len(items) > 0 {
			app.openDeleteModal(fsutil.ModeTrash, "caches-children", "Move Cache Entries to Trash", "", items)
		}
	case "D":
		items := c.gatherSelectedChildren(target)
		if len(items) > 0 {
			app.openDeleteModal(fsutil.ModePermanent, "caches-children", "Delete Cache Entries Permanently", "Permanent delete removes cache entries without using Trash.", items)
		}
	case "r":
		return app.withVolumeRefresh(app.startCachesScan())
	}

	listRows := maxInt(1, bodyHeight-3)
	if c.childCursor < c.childScroll {
		c.childScroll = c.childCursor
	}
	if c.childCursor >= c.childScroll+listRows {
		c.childScroll = c.childCursor - listRows + 1
	}
	return nil
}

func (c *cachesModel) gatherSelectedTargetItems() ([]DeleteTarget, bool) {
	var chosen []caches.CacheTarget
	for _, t := range c.targets {
		if c.selected[t.ID] && t.Exists && t.SizeBytes > 0 {
			chosen = append(chosen, t)
		}
	}
	if len(chosen) == 0 && c.cursor >= 0 && c.cursor < len(c.targets) {
		t := c.targets[c.cursor]
		if t.Exists && t.SizeBytes > 0 {
			chosen = append(chosen, t)
		}
	}

	var items []DeleteTarget
	hasTrash := false
	for _, t := range chosen {
		if t.Strategy == caches.StrategyEmptyTrash {
			hasTrash = true
		}
		if t.Strategy == caches.StrategyDeletePath {
			items = append(items, DeleteTarget{
				Path:  t.Path,
				Label: t.Name,
				Bytes: t.SizeBytes,
				Meta:  t.ID,
			})
			continue
		}
		for _, ch := range t.Children {
			items = append(items, DeleteTarget{
				Path:  ch.Path,
				Label: ch.Name,
				Bytes: ch.SizeBytes,
				Meta:  t.ID,
			})
		}
	}
	return items, hasTrash
}

func (c *cachesModel) gatherSelectedChildren(target caches.CacheTarget) []DeleteTarget {
	var items []DeleteTarget
	for _, ch := range target.Children {
		if c.childSelected[ch.Path] {
			items = append(items, DeleteTarget{
				Path:  ch.Path,
				Label: ch.Name,
				Bytes: ch.SizeBytes,
				Meta:  target.ID,
			})
		}
	}
	if len(items) == 0 && c.childCursor >= 0 && c.childCursor < len(target.Children) {
		ch := target.Children[c.childCursor]
		items = append(items, DeleteTarget{
			Path:  ch.Path,
			Label: ch.Name,
			Bytes: ch.SizeBytes,
			Meta:  target.ID,
		})
	}
	return items
}

func (c *cachesModel) clampScroll(listRows int) {
	if listRows < 1 {
		listRows = 1
	}
	if c.cursor < c.scroll {
		c.scroll = c.cursor
	}
	if c.cursor >= c.scroll+listRows {
		c.scroll = c.cursor - listRows + 1
	}
	if c.scroll < 0 {
		c.scroll = 0
	}
}

func (c *cachesModel) view(width, height int, spin spinner.Model) string {
	if c.scanning {
		msg := fmt.Sprintf("%s Scanning macOS and developer cache folders...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if c.scanErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Cache scan failed: "+c.scanErr))
	}

	if c.inChildren && c.inspectIdx >= 0 && c.inspectIdx < len(c.targets) {
		return c.viewChildren(width, height)
	}

	var selectedBytes int64
	var selectedCount int
	for _, t := range c.targets {
		if c.selected[t.ID] && t.Exists {
			selectedBytes += t.SizeBytes
			selectedCount++
		}
	}

	topLeft := titleStyle.Render("Mac and Developer Caches")
	topRight := mutedStyle.Render(fmt.Sprintf(
		"Total: %s | Selected: %d (%s)",
		format.FormatBytes(c.totalReclaimable()),
		selectedCount,
		format.FormatBytes(selectedBytes),
	))
	topLine := joinLeftRight(topLeft, topRight, width)

	detailH := 6
	if height < 18 {
		detailH = 4
	}
	listBoxH := height - detailH - 3
	if listBoxH < 5 {
		listBoxH = 5
	}
	c.clampScroll(maxInt(1, listBoxH-2))

	innerW := maxInt(10, width-2)
	nameW := maxInt(12, innerW-32)
	lines := make([]string, 0, listBoxH)
	lastCat := ""
	for i := c.scroll; i < len(c.targets); i++ {
		t := c.targets[i]
		if t.Category != lastCat && len(lines) < listBoxH-1 {
			catLine := ansi.Truncate(titleStyle.Render("  "+t.Category), innerW, "…")
			lines = append(lines, catLine)
			lastCat = t.Category
		}
		if len(lines) >= listBoxH {
			break
		}

		isSel := i == c.cursor
		mark := RenderCheckedMark(c.selected[t.ID], isSel)
		name := padRightWidth(format.TruncateEnd(t.Name, nameW), nameW)
		countText := "    -"
		if t.Exists && t.ItemCount > 0 {
			countText = fmt.Sprintf("%5d", t.ItemCount)
		}

		var row string
		if isSel {
			badge := RenderSafetyBadgeSelected(t.Safety)
			sizeText := "missing"
			if t.Exists {
				sizeText = format.FormatBytes(t.SizeBytes)
			}
			row = mark +
				selectedRowStyle.Render(" ") +
				badge +
				selectedRowStyle.Render(fmt.Sprintf(" %s %s  %10s", name, countText, sizeText))
		} else {
			badge := RenderSafetyBadge(t.Safety)
			sizeText := mutedStyle.Render("missing")
			if t.Exists {
				sizeText = format.FormatBytes(t.SizeBytes)
			}
			row = fmt.Sprintf("%s %s %s %s  %s", mark, badge, name, countText, padLeftWidth(sizeText, 10))
		}
		lines = append(lines, RenderFullWidthRow(innerW, isSel, row))
	}

	listBox := activePanelBorderStyle.Width(innerW).Height(listBoxH).Render(strings.Join(lines, "\n"))

	var detailLines []string
	if c.cursor >= 0 && c.cursor < len(c.targets) {
		t := c.targets[c.cursor]
		detailLines = append(detailLines, ansi.Truncate(titleStyle.Render(t.Name)+"  "+mutedStyle.Render(format.SanitizeDisplay(t.Path)), innerW, "…"))
		detailLines = append(detailLines, format.TruncateEnd(t.Description, innerW))
		if cmds := linkedDevtoolCommands(t.ID); len(cmds) > 0 {
			detailLines = append(detailLines, mutedStyle.Render(format.TruncateEnd("Tool command (press x): "+strings.Join(cmds, ", "), innerW)))
		}
		if len(t.Children) > 0 {
			var topNames []string
			lim := 3
			if len(t.Children) < lim {
				lim = len(t.Children)
			}
			for j := 0; j < lim; j++ {
				topNames = append(topNames, fmt.Sprintf("%s (%s)", format.SanitizeDisplay(t.Children[j].Name), format.FormatBytes(t.Children[j].SizeBytes)))
			}
			detailLines = append(detailLines, mutedStyle.Render(format.TruncateEnd("Top entries (press Enter to inspect): "+strings.Join(topNames, ", "), innerW)))
		}
	}
	maxDetailLines := maxInt(1, detailH-2)
	if len(detailLines) > maxDetailLines {
		detailLines = detailLines[:maxDetailLines]
	}
	detailBox := panelBorderStyle.Width(innerW).Height(maxDetailLines).Render(strings.Join(detailLines, "\n"))

	return topLine + "\n" + listBox + "\n" + detailBox
}

// linkedDevtoolCommands returns the command lines of the dev tool commands linked to a cache target.
func linkedDevtoolCommands(targetID string) []string {
	var out []string
	for _, c := range devtools.DefaultCatalog() {
		for _, id := range c.CacheTargetIDs {
			if id == targetID {
				out = append(out, c.CommandLine())
				break
			}
		}
	}
	return out
}

func (c *cachesModel) viewChildren(width, height int) string {
	target := c.targets[c.inspectIdx]
	top := joinLeftRight(
		titleStyle.Render("Cache Entries: "+target.Name),
		mutedStyle.Render("Esc/h: back | Space: select | d: Trash | D: Permanent"),
		width,
	)

	boxH := height - 3
	if boxH < 4 {
		boxH = 4
	}
	if c.childCursor < c.childScroll {
		c.childScroll = c.childCursor
	}
	if c.childCursor >= c.childScroll+boxH {
		c.childScroll = c.childCursor - boxH + 1
	}

	innerW := maxInt(10, width-2)
	nameW := maxInt(12, innerW-17)
	lines := make([]string, 0, boxH)
	end := c.childScroll + boxH
	if end > len(target.Children) {
		end = len(target.Children)
	}
	for i := c.childScroll; i < end; i++ {
		ch := target.Children[i]
		isSel := i == c.childCursor
		mark := RenderCheckedMark(c.childSelected[ch.Path], isSel)
		kind := "F"
		if ch.IsDir {
			kind = "D"
		}
		namePad := padRightWidth(format.TruncateEnd(ch.Name, nameW), nameW)
		sizeStr := format.FormatBytes(ch.SizeBytes)
		var row string
		if isSel {
			row = mark + selectedRowStyle.Render(fmt.Sprintf(" %s %s %10s", kind, namePad, sizeStr))
		} else {
			row = fmt.Sprintf("%s %s %s %10s", mark, kind, namePad, sizeStr)
		}
		lines = append(lines, RenderFullWidthRow(innerW, isSel, row))
	}
	if len(lines) == 0 {
		lines = append(lines, mutedStyle.Render("No child entries found."))
	}
	return top + "\n" + activePanelBorderStyle.Width(innerW).Height(boxH).Render(strings.Join(lines, "\n"))
}
