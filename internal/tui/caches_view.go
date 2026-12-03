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
	"github.com/jeon/macdisk/internal/snapshots"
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

	showSnapshots bool
	snapResult    *snapshots.ScanResult
	snapScanning  bool
	snapLoaded    bool
	snapErr       string
	snapCursor    int
	snapScroll    int
	thinConfirm   bool
	thinning      bool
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

func (c *cachesModel) overlayActive() bool {
	return c.showSnapshots && (c.thinConfirm || c.thinning)
}

func (c *cachesModel) setSnapshotResult(res *snapshots.ScanResult, err error) {
	c.snapScanning = false
	c.snapLoaded = true
	if err != nil {
		c.snapErr = err.Error()
		return
	}
	c.snapErr = ""
	c.snapResult = res
	if res == nil || c.snapCursor >= len(res.Snapshots) {
		c.snapCursor = 0
	}
	c.snapScroll = 0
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
	if c.showSnapshots {
		return c.updateSnapshots(msg, bodyHeight, app)
	}
	if msg.String() == "v" {
		c.inChildren = false
		c.inspectIdx = -1
		c.showSnapshots = true
		if !c.snapLoaded && !c.snapScanning && !app.cfg.DisableAutoScan {
			return app.startSnapshotsScan()
		}
		return nil
	}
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
		targets, hasTrash, skipped, skipReason := c.gatherSelectedTargetItems(app.cfg.HomeDir, app.cfg.ActiveCheck)
		if len(targets) == 0 {
			if skipped > 0 {
				app.setToast("Skipped active cache items: "+skipReason, true)
			}
			return nil
		}
		if skipped > 0 {
			app.setToast(fmt.Sprintf("Skipped %d active cache item(s): %s", skipped, skipReason), false)
		}
		if hasTrash {
			app.setToast("Trash requires D for permanent delete.", true)
			return nil
		}
		app.openDeleteModal(fsutil.ModeTrash, "caches", "Move Cache Items to Trash", "", targets)
	case "D":
		targets, _, skipped, skipReason := c.gatherSelectedTargetItems(app.cfg.HomeDir, app.cfg.ActiveCheck)
		if len(targets) == 0 {
			if skipped > 0 {
				app.setToast("Skipped active cache items: "+skipReason, true)
			}
			return nil
		}
		if skipped > 0 {
			app.setToast(fmt.Sprintf("Skipped %d active cache item(s): %s", skipped, skipReason), false)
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
		items, skipped, skipReason := c.gatherSelectedChildren(app.cfg.HomeDir, app.cfg.ActiveCheck, target)
		if len(items) == 0 {
			if skipped > 0 {
				app.setToast("Skipped active cache entry: "+skipReason, true)
			}
			return nil
		}
		if skipped > 0 {
			app.setToast(fmt.Sprintf("Skipped %d active cache entry: %s", skipped, skipReason), false)
		}
		app.openDeleteModal(fsutil.ModeTrash, "caches-children", "Move Cache Entries to Trash", "", items)
	case "D":
		items, skipped, skipReason := c.gatherSelectedChildren(app.cfg.HomeDir, app.cfg.ActiveCheck, target)
		if len(items) == 0 {
			if skipped > 0 {
				app.setToast("Skipped active cache entry: "+skipReason, true)
			}
			return nil
		}
		if skipped > 0 {
			app.setToast(fmt.Sprintf("Skipped %d active cache entry: %s", skipped, skipReason), false)
		}
		app.openDeleteModal(fsutil.ModePermanent, "caches-children", "Delete Cache Entries Permanently", "Permanent delete removes cache entries without using Trash.", items)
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

func (c *cachesModel) updateSnapshots(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	key := msg.String()
	if c.thinning {
		return nil
	}
	if c.thinConfirm {
		switch key {
		case "y", "Y", "enter":
			c.thinConfirm = false
			c.thinning = true
			return app.startSnapshotsThin()
		case "n", "N", "esc":
			c.thinConfirm = false
			app.setToast("Snapshot thinning canceled.", false)
		}
		return nil
	}

	var count int
	if c.snapResult != nil {
		count = len(c.snapResult.Snapshots)
	}

	switch key {
	case "v", "esc":
		c.showSnapshots = false
		return nil
	case "j", "down":
		if c.snapCursor < count-1 {
			c.snapCursor++
		}
	case "k", "up":
		if c.snapCursor > 0 {
			c.snapCursor--
		}
	case "g":
		c.snapCursor = 0
		c.snapScroll = 0
	case "G":
		if count > 0 {
			c.snapCursor = count - 1
		}
	case "T":
		c.thinConfirm = true
		return nil
	case "r":
		return app.withVolumeRefresh(app.startSnapshotsScan())
	}

	summaryH := 6
	if bodyHeight < 18 {
		summaryH = 5
	}
	listRows := maxInt(1, bodyHeight-summaryH-4)
	if c.snapCursor < c.snapScroll {
		c.snapScroll = c.snapCursor
	}
	if c.snapCursor >= c.snapScroll+listRows {
		c.snapScroll = c.snapCursor - listRows + 1
	}
	return nil
}

func (c *cachesModel) gatherSelectedTargetItems(homeDir string, checker fsutil.ActiveChecker) ([]DeleteTarget, bool, int, string) {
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
	skipped := 0
	lastReason := ""
	for _, t := range chosen {
		if reason, active := caches.ActiveTargetReason(homeDir, t, checker); active {
			skipped++
			lastReason = reason
			continue
		}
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
			if reason, active := caches.ActiveChildReason(homeDir, t.ID, ch.Name, checker); active {
				skipped++
				lastReason = reason
				continue
			}
			items = append(items, DeleteTarget{
				Path:  ch.Path,
				Label: ch.Name,
				Bytes: ch.SizeBytes,
				Meta:  t.ID,
			})
		}
	}
	return items, hasTrash, skipped, lastReason
}

func (c *cachesModel) gatherSelectedChildren(homeDir string, checker fsutil.ActiveChecker, target caches.CacheTarget) ([]DeleteTarget, int, string) {
	var candidates []caches.CacheChild
	for _, ch := range target.Children {
		if c.childSelected[ch.Path] {
			candidates = append(candidates, ch)
		}
	}
	if len(candidates) == 0 && c.childCursor >= 0 && c.childCursor < len(target.Children) {
		candidates = append(candidates, target.Children[c.childCursor])
	}

	var items []DeleteTarget
	skipped := 0
	lastReason := ""
	for _, ch := range candidates {
		if reason, active := caches.ActiveChildReason(homeDir, target.ID, ch.Name, checker); active {
			skipped++
			lastReason = reason
			continue
		}
		items = append(items, DeleteTarget{
			Path:  ch.Path,
			Label: ch.Name,
			Bytes: ch.SizeBytes,
			Meta:  target.ID,
		})
	}
	return items, skipped, lastReason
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
	if c.showSnapshots {
		return c.viewSnapshots(width, height, spin, fsutil.VolumeStats{})
	}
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
		if t.ActiveWarning != "" {
			detailLines = append(detailLines, badgeCautionStyle.Render(format.TruncateEnd("Active guard: "+t.ActiveWarning, innerW)))
		}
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

func (c *cachesModel) viewWithVolume(width, height int, spin spinner.Model, vol fsutil.VolumeStats) string {
	if c.showSnapshots {
		return c.viewSnapshots(width, height, spin, vol)
	}
	return c.view(width, height, spin)
}

func (c *cachesModel) viewSnapshots(width, height int, spin spinner.Model, vol fsutil.VolumeStats) string {
	if c.thinConfirm {
		return c.renderThinConfirmModal(width, height)
	}
	if c.thinning {
		msg := fmt.Sprintf("%s Thinning local Time Machine snapshots...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if c.snapScanning {
		msg := fmt.Sprintf("%s Scanning APFS purgeable space and local snapshots...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if c.snapErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Snapshot scan failed: "+c.snapErr))
	}

	displayVol := vol
	var tmCount, tpCount int
	var snaps []snapshots.Snapshot
	if c.snapResult != nil {
		if c.snapResult.Volume.TotalBytes > 0 {
			displayVol = c.snapResult.Volume
		}
		tmCount = c.snapResult.TimeMachineCount
		tpCount = c.snapResult.ThirdPartyCount
		snaps = c.snapResult.Snapshots
	}

	topLine := joinLeftRight(
		titleStyle.Render("APFS Snapshots & Purgeable Space"),
		mutedStyle.Render(fmt.Sprintf("TM: %d | 3rd-party: %d | v: Caches | T: Thin", tmCount, tpCount)),
		width,
	)

	summaryH := 5
	if height < 18 {
		summaryH = 4
	}
	maxSummaryLines := maxInt(1, summaryH-2)
	listBoxH := height - summaryH - 3
	if listBoxH < 5 {
		listBoxH = 5
	}
	innerW := maxInt(10, width-2)

	mountLabel := "/"
	if displayVol.MountPath != "" {
		mountLabel = displayVol.MountPath
	}
	summaryLines := []string{
		format.TruncateEnd(fmt.Sprintf("Mount %s: Available %s | Free %s | Purgeable %s",
			format.SanitizeDisplay(mountLabel),
			format.FormatBytes(int64(displayVol.AvailBytes)),
			format.FormatBytes(int64(displayVol.FreeBytes)),
			format.FormatBytes(int64(displayVol.PurgeableBytes)),
		), innerW),
		mutedStyle.Render(format.TruncateEnd("Time Machine snapshots clear when space is needed. Press T to thin 10 GiB.", innerW)),
		mutedStyle.Render(format.TruncateEnd("Third-party snapshots pin deleted blocks until their owning app removes them.", innerW)),
	}
	if len(summaryLines) > maxSummaryLines {
		summaryLines = summaryLines[:maxSummaryLines]
	}
	summaryBox := panelBorderStyle.Width(innerW).Height(maxSummaryLines).Render(strings.Join(summaryLines, "\n"))

	listRows := maxInt(1, listBoxH-1)
	if c.snapCursor >= len(snaps) {
		c.snapCursor = len(snaps) - 1
	}
	if c.snapCursor < 0 {
		c.snapCursor = 0
	}
	if c.snapCursor < c.snapScroll {
		c.snapScroll = c.snapCursor
	}
	if c.snapCursor >= c.snapScroll+listRows {
		c.snapScroll = c.snapCursor - listRows + 1
	}

	var lines []string
	if len(snaps) == 0 {
		msg := "No local Time Machine or third-party APFS snapshots found."
		if !c.snapLoaded {
			msg = "Press r to scan APFS purgeable space and local snapshots."
		}
		lines = append(lines, mutedStyle.Render(format.TruncateEnd(msg, innerW)))
	} else {
		lines = append(lines, ansi.Truncate(mutedStyle.Render("  Kind         Owner                      Snapshot"), innerW, ""))
		kindW := 11
		ownerW := 24
		dateW := 16
		nameW := maxInt(10, innerW-kindW-ownerW-dateW-6)
		end := c.snapScroll + listRows
		if end > len(snaps) {
			end = len(snaps)
		}
		for i := c.snapScroll; i < end; i++ {
			s := snaps[i]
			isSel := i == c.snapCursor
			kindStr := "3rd-Party"
			if s.Kind == snapshots.KindTimeMachine {
				kindStr = "TimeMachine"
			}
			dateStr := "-"
			if !s.CreatedAt.IsZero() {
				dateStr = s.CreatedAt.Format("2006-01-02 15:04")
			}
			rowText := fmt.Sprintf("  %s %s %s %s",
				padRightWidth(kindStr, kindW),
				padRightWidth(format.TruncateEnd(s.Owner, ownerW), ownerW),
				padRightWidth(dateStr, dateW),
				format.TruncateMiddle(s.Name, nameW),
			)
			if isSel {
				rowText = selectedRowStyle.Render(rowText)
			}
			lines = append(lines, RenderFullWidthRow(innerW, isSel, rowText))
		}
	}

	listBox := activePanelBorderStyle.Width(innerW).Height(listBoxH).Render(strings.Join(lines, "\n"))
	return topLine + "\n" + summaryBox + "\n" + listBox
}

func (c *cachesModel) renderThinConfirmModal(width, height int) string {
	lines := []string{
		badgeCautionStyle.Render("Thin Local Time Machine Snapshots"),
		"",
		"Runs: tmutil thinlocalsnapshots / 10737418240 4",
		"Requests macOS to reclaim up to 10 GiB from local Time Machine snapshots.",
		"",
		normalTextStyle.Render("Press y or Enter to run. Press n or Esc to cancel."),
	}
	boxW := 70
	if width > 0 && width-6 < boxW {
		boxW = width - 6
	}
	if boxW < 34 {
		boxW = 34
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorCaution).
		Padding(1, 2).
		Width(boxW).
		Render(strings.Join(lines, "\n"))
	if width <= 0 || height <= 0 {
		return box
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}
