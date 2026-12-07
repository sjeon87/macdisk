package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/apps"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

type appsSubMode int

const (
	modeInstalledApps appsSubMode = iota
	modeOrphanLeftovers
)

type appChecklistItem struct {
	Path      string
	Kind      string
	SizeBytes int64
	IsBundle  bool
	ReadOnly  bool
	Badge     string
	Note      string
}

type appsModel struct {
	result         *apps.ScanResult
	subMode        appsSubMode
	listCursor     int
	listScroll     int
	artifactCursor int
	artifactScroll int
	focusArtifacts bool
	checked        map[string]bool
	scanning       bool
	loaded         bool
	scanErr        string
}

func newAppsModel() appsModel {
	return appsModel{
		checked: make(map[string]bool),
	}
}

func (a *appsModel) setResult(res *apps.ScanResult, err error) {
	a.scanning = false
	a.loaded = true
	if err != nil {
		a.scanErr = err.Error()
		return
	}
	a.scanErr = ""
	a.result = res
	a.checked = make(map[string]bool)
	a.listCursor = 0
	a.listScroll = 0
	a.artifactCursor = 0
	a.artifactScroll = 0
	a.focusArtifacts = false
}

func (a *appsModel) listLen() int {
	if a.result == nil {
		return 0
	}
	if a.subMode == modeOrphanLeftovers {
		return len(a.result.Orphans)
	}
	return len(a.result.Apps)
}

func (a *appsModel) currentChecklist() []appChecklistItem {
	if a.result == nil {
		return nil
	}
	if a.subMode == modeOrphanLeftovers {
		if a.listCursor < 0 || a.listCursor >= len(a.result.Orphans) {
			return nil
		}
		orp := a.result.Orphans[a.listCursor]
		items := make([]appChecklistItem, len(orp.Artifacts))
		for i, art := range orp.Artifacts {
			items[i] = appChecklistItem{
				Path:      art.Path,
				Kind:      art.Kind,
				SizeBytes: art.SizeBytes,
			}
		}
		return items
	}

	if a.listCursor < 0 || a.listCursor >= len(a.result.Apps) {
		return nil
	}
	appInfo := a.result.Apps[a.listCursor]
	items := make([]appChecklistItem, 0, 1+len(appInfo.Artifacts)+len(appInfo.SharedArtifacts)+len(appInfo.SystemArtifacts))
	items = append(items, appChecklistItem{
		Path:      appInfo.BundlePath,
		Kind:      "App Bundle",
		SizeBytes: appInfo.BundleSize,
		IsBundle:  true,
	})
	for _, art := range appInfo.Artifacts {
		items = append(items, appChecklistItem{
			Path:      art.Path,
			Kind:      art.Kind,
			SizeBytes: art.SizeBytes,
		})
	}
	for _, art := range appInfo.SharedArtifacts {
		note := "shared data"
		if len(art.SharedWith) > 0 {
			note = "shared with " + strings.Join(art.SharedWith, ", ")
		}
		items = append(items, appChecklistItem{
			Path:      art.Path,
			Kind:      art.Kind,
			SizeBytes: art.SizeBytes,
			ReadOnly:  true,
			Badge:     "[SHARED]",
			Note:      note,
		})
	}
	for _, art := range appInfo.SystemArtifacts {
		note := "admin review only"
		if len(art.SharedWith) > 0 {
			note = "admin review, shared with " + strings.Join(art.SharedWith, ", ")
		}
		items = append(items, appChecklistItem{
			Path:      art.Path,
			Kind:      art.Kind,
			SizeBytes: art.SizeBytes,
			ReadOnly:  true,
			Badge:     "[SYSTEM]",
			Note:      note,
		})
	}
	return items
}

func (a *appsModel) checklistForIndex(idx int) []appChecklistItem {
	prev := a.listCursor
	a.listCursor = idx
	items := a.currentChecklist()
	a.listCursor = prev
	return items
}

func (a *appsModel) allCheckedTargets() []DeleteTarget {
	if a.result == nil {
		return nil
	}
	var out []DeleteTarget
	seen := make(map[string]bool)

	collect := func(items []appChecklistItem) {
		for _, it := range items {
			if it.ReadOnly {
				continue
			}
			if a.checked[it.Path] && !seen[it.Path] {
				seen[it.Path] = true
				out = append(out, DeleteTarget{
					Path:  it.Path,
					Label: it.Kind,
					Bytes: it.SizeBytes,
				})
			}
		}
	}

	for i := range a.result.Apps {
		prevMode := a.subMode
		a.subMode = modeInstalledApps
		collect(a.checklistForIndex(i))
		a.subMode = prevMode
	}
	for i := range a.result.Orphans {
		prevMode := a.subMode
		a.subMode = modeOrphanLeftovers
		collect(a.checklistForIndex(i))
		a.subMode = prevMode
	}

	if len(out) > 0 {
		return out
	}
	for _, it := range a.currentChecklist() {
		if it.ReadOnly {
			continue
		}
		out = append(out, DeleteTarget{
			Path:  it.Path,
			Label: it.Kind,
			Bytes: it.SizeBytes,
		})
	}
	return out
}

func (a *appsModel) activeWarningForTargets(targets []DeleteTarget, checker fsutil.ActiveChecker) string {
	if a.result == nil || len(targets) == 0 {
		return ""
	}
	targetSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		targetSet[t.Path] = true
	}

	var activeApps []string
	for _, ap := range a.result.Apps {
		matched := targetSet[ap.BundlePath]
		if !matched {
			for _, art := range ap.Artifacts {
				if targetSet[art.Path] {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}

		var active bool
		var reason string
		if checker != nil {
			reason, active = apps.ActiveAppReason(ap, checker)
		} else if ap.Active {
			active = true
			reason = ap.ActiveReason
		}
		if !active {
			continue
		}

		label := format.SanitizeDisplay(ap.Name)
		if reason != "" {
			label = fmt.Sprintf("%s (%s)", label, format.SanitizeDisplay(reason))
		}
		activeApps = append(activeApps, label)
	}
	if len(activeApps) == 0 {
		return ""
	}
	return fmt.Sprintf("Active app running: %s. Quit it before removal.", strings.Join(activeApps, ", "))
}

func (a *appsModel) applyDelete(succeeded []DeleteTarget) {
	if a.result == nil {
		return
	}
	deleted := make(map[string]bool, len(succeeded))
	for _, s := range succeeded {
		deleted[s.Path] = true
		delete(a.checked, s.Path)
	}

	keptApps := make([]apps.AppInfo, 0, len(a.result.Apps))
	for _, appInfo := range a.result.Apps {
		bundleRemoved := deleted[appInfo.BundlePath]
		var keptArts []apps.Artifact
		var artSum int64
		for _, art := range appInfo.Artifacts {
			if !deleted[art.Path] {
				keptArts = append(keptArts, art)
				artSum += art.SizeBytes
			}
		}
		if bundleRemoved {
			continue
		}
		appInfo.Artifacts = keptArts
		appInfo.TotalSize = appInfo.BundleSize + artSum
		keptApps = append(keptApps, appInfo)
	}
	a.result.Apps = keptApps

	keptOrphans := make([]apps.OrphanGroup, 0, len(a.result.Orphans))
	for _, orp := range a.result.Orphans {
		var keptArts []apps.Artifact
		var sum int64
		for _, art := range orp.Artifacts {
			if !deleted[art.Path] {
				keptArts = append(keptArts, art)
				sum += art.SizeBytes
			}
		}
		if len(keptArts) > 0 {
			orp.Artifacts = keptArts
			orp.TotalSize = sum
			keptOrphans = append(keptOrphans, orp)
		}
	}
	a.result.Orphans = keptOrphans

	if a.listCursor >= a.listLen() {
		a.listCursor = a.listLen() - 1
	}
	if a.listCursor < 0 {
		a.listCursor = 0
	}
	a.artifactCursor = 0
	a.artifactScroll = 0
}

func (a *appsModel) update(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	switch msg.String() {
	case "j", "down":
		if a.focusArtifacts {
			if a.artifactCursor < len(a.currentChecklist())-1 {
				a.artifactCursor++
			}
		} else if a.listCursor < a.listLen()-1 {
			a.listCursor++
			a.artifactCursor = 0
			a.artifactScroll = 0
		}
	case "k", "up":
		if a.focusArtifacts {
			if a.artifactCursor > 0 {
				a.artifactCursor--
			}
		} else if a.listCursor > 0 {
			a.listCursor--
			a.artifactCursor = 0
			a.artifactScroll = 0
		}
	case "v":
		if a.subMode == modeInstalledApps {
			a.subMode = modeOrphanLeftovers
		} else {
			a.subMode = modeInstalledApps
		}
		a.listCursor = 0
		a.listScroll = 0
		a.artifactCursor = 0
		a.artifactScroll = 0
		a.focusArtifacts = false
	case "enter", "l", "right":
		if len(a.currentChecklist()) > 0 {
			a.focusArtifacts = true
		}
	case "h", "left", "esc":
		a.focusArtifacts = false
	case " ":
		items := a.currentChecklist()
		if len(items) == 0 {
			return nil
		}
		if a.focusArtifacts {
			if a.artifactCursor >= 0 && a.artifactCursor < len(items) {
				it := items[a.artifactCursor]
				if it.ReadOnly {
					if it.Badge == "[SYSTEM]" {
						app.setToast("System artifacts require manual admin removal.", false)
					} else {
						app.setToast("Shared data is protected and cannot be selected.", false)
					}
					return nil
				}
				p := it.Path
				if a.checked[p] {
					delete(a.checked, p)
				} else {
					a.checked[p] = true
				}
			}
		} else {
			allChecked := true
			hasSelectable := false
			for _, it := range items {
				if it.ReadOnly {
					continue
				}
				hasSelectable = true
				if !a.checked[it.Path] {
					allChecked = false
					break
				}
			}
			if !hasSelectable {
				return nil
			}
			for _, it := range items {
				if it.ReadOnly {
					continue
				}
				if allChecked {
					delete(a.checked, it.Path)
				} else {
					a.checked[it.Path] = true
				}
			}
		}
	case "c":
		items := a.currentChecklist()
		selectedCount := 0
		for _, it := range items {
			if it.IsBundle || it.ReadOnly {
				delete(a.checked, it.Path)
			} else {
				a.checked[it.Path] = true
				selectedCount++
			}
		}
		if selectedCount == 0 {
			app.setToast("No removable Library data for this app.", false)
		} else {
			app.setToast("Selected Library data only for this app.", false)
		}
	case "u":
		a.checked = make(map[string]bool)
	case "d":
		targets := a.allCheckedTargets()
		if len(targets) > 0 {
			warn := a.activeWarningForTargets(targets, app.cfg.ActiveCheck)
			app.openDeleteModal(fsutil.ModeTrash, "apps", "Move App Items to Trash", warn, targets)
		}
	case "D":
		targets := a.allCheckedTargets()
		if len(targets) > 0 {
			warn := "Permanent delete removes app files without using Trash."
			if activeWarn := a.activeWarningForTargets(targets, app.cfg.ActiveCheck); activeWarn != "" {
				warn = activeWarn + " " + warn
			}
			app.openDeleteModal(fsutil.ModePermanent, "apps", "Delete App Items Permanently", warn, targets)
		}
	case "r":
		return app.withVolumeRefresh(app.startAppsScan())
	}

	listRows := maxInt(1, bodyHeight-4)
	artRows := maxInt(1, bodyHeight-5)
	if a.listCursor < a.listScroll {
		a.listScroll = a.listCursor
	}
	if a.listCursor >= a.listScroll+listRows {
		a.listScroll = a.listCursor - listRows + 1
	}
	if a.artifactCursor < a.artifactScroll {
		a.artifactScroll = a.artifactCursor
	}
	if a.artifactCursor >= a.artifactScroll+artRows {
		a.artifactScroll = a.artifactCursor - artRows + 1
	}
	return nil
}

func (a *appsModel) view(width, height int, spin spinner.Model) string {
	if a.scanning {
		msg := fmt.Sprintf("%s Scanning installed apps and ~/Library folders...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if a.scanErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("App scan failed: "+a.scanErr))
	}

	modeName := "Installed Apps"
	if a.subMode == modeOrphanLeftovers {
		modeName = "Orphaned Leftovers"
	}

	appCount := 0
	orphanCount := 0
	if a.result != nil {
		appCount = len(a.result.Apps)
		orphanCount = len(a.result.Orphans)
	}

	var checkedCount int
	var checkedBytes int64
	for _, it := range a.allCheckedTargetsIfExplicit() {
		checkedCount++
		checkedBytes += it.Bytes
	}

	permText := ""
	if a.result != nil && a.result.PermissionErrors > 0 {
		permText = fmt.Sprintf(" | PermErr: %d", a.result.PermissionErrors)
	}

	topLeft := titleStyle.Render("Apps & Leftovers: " + modeName)
	topRight := mutedStyle.Render(fmt.Sprintf(
		"Apps: %d | Orphans: %d (v: switch) | Checked: %d (%s)%s",
		appCount,
		orphanCount,
		checkedCount,
		format.FormatBytes(checkedBytes),
		permText,
	))
	topLine := joinLeftRight(topLeft, topRight, width)

	boxH := height - 3
	if boxH < 4 {
		boxH = 4
	}

	if a.listLen() == 0 {
		msg := mutedStyle.Render("No items found in this view.")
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

	leftContent := a.renderListPane(leftW-2, boxH)
	rightContent := a.renderArtifactsPane(rightW-2, boxH)

	leftStyle := activePanelBorderStyle
	rightStyle := panelBorderStyle
	if a.focusArtifacts {
		leftStyle = panelBorderStyle
		rightStyle = activePanelBorderStyle
	}

	leftBox := leftStyle.Width(leftW - 2).Height(boxH).Render(leftContent)
	rightBox := rightStyle.Width(rightW - 2).Height(boxH).Render(rightContent)
	return topLine + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, leftBox, rightBox)
}

func (a *appsModel) allCheckedTargetsIfExplicit() []DeleteTarget {
	if a.result == nil || len(a.checked) == 0 {
		return nil
	}
	return a.allCheckedTargets()
}

func (a *appsModel) renderListPane(w, h int) string {
	rows := h - 1
	if rows < 1 {
		rows = 1
	}
	if a.listCursor < a.listScroll {
		a.listScroll = a.listCursor
	}
	if a.listCursor >= a.listScroll+rows {
		a.listScroll = a.listCursor - rows + 1
	}

	nameW := maxInt(8, w-20)
	lines := []string{ansi.Truncate(mutedStyle.Render(fmt.Sprintf("    %-*s %4s %10s", nameW, "Name", "Arts", "Total")), w, "")}

	end := a.listScroll + rows
	if end > a.listLen() {
		end = a.listLen()
	}
	for i := a.listScroll; i < end; i++ {
		items := a.checklistForIndex(i)
		checkedAny := false
		for _, it := range items {
			if !it.ReadOnly && a.checked[it.Path] {
				checkedAny = true
				break
			}
		}

		isSel := i == a.listCursor
		mark := RenderCheckedMark(checkedAny, isSel)

		var name string
		var count int
		var total int64
		var isActiveApp bool
		if a.subMode == modeOrphanLeftovers {
			o := a.result.Orphans[i]
			name = o.Identifier
			count = len(o.Artifacts)
			total = o.TotalSize
		} else {
			ap := a.result.Apps[i]
			name = ap.Name
			count = len(ap.Artifacts)
			total = ap.TotalSize
			isActiveApp = ap.Active
		}

		var namePad string
		if isActiveApp {
			if nameW >= 10 {
				tagged := format.TruncateEnd(name, nameW-6) + " [RUN]"
				namePad = padRightWidth(format.TruncateEnd(tagged, nameW), nameW)
			} else {
				namePad = padRightWidth(format.TruncateEnd(name+" [RUN]", nameW), nameW)
			}
		} else {
			namePad = padRightWidth(format.TruncateEnd(name, nameW), nameW)
		}
		totalStr := format.FormatBytes(total)
		var row string
		if isSel {
			row = mark + selectedRowStyle.Render(fmt.Sprintf(" %s %4d %10s", namePad, count, totalStr))
		} else {
			row = fmt.Sprintf("%s %s %4d %10s", mark, namePad, count, totalStr)
		}
		lines = append(lines, RenderFullWidthRow(w, isSel, row))
	}
	return strings.Join(lines, "\n")
}

func (a *appsModel) renderArtifactsPane(w, h int) string {
	items := a.currentChecklist()
	if len(items) == 0 {
		return mutedStyle.Render("No artifacts for this selection.")
	}

	rows := h - 2
	if rows < 1 {
		rows = 1
	}
	if a.artifactCursor < a.artifactScroll {
		a.artifactScroll = a.artifactCursor
	}
	if a.artifactCursor >= a.artifactScroll+rows {
		a.artifactScroll = a.artifactCursor - rows + 1
	}

	var heading string
	if a.subMode == modeOrphanLeftovers {
		o := a.result.Orphans[a.listCursor]
		heading = titleStyle.Render(format.SanitizeDisplay(o.Identifier))
	} else {
		ap := a.result.Apps[a.listCursor]
		heading = titleStyle.Render(format.SanitizeDisplay(ap.Name)) + " " + mutedStyle.Render(format.SanitizeDisplay(ap.BundleID))
		if ap.Active {
			heading += " " + badgeTrashStyle.Render("[ACTIVE]")
		}
	}
	heading = ansi.Truncate(heading, w, "…")

	lines := []string{
		heading,
		ansi.Truncate(mutedStyle.Render("    Kind & Path"), w, ""),
	}

	kindW := 18
	if w < 46 {
		kindW = 14
	}
	pathW := maxInt(8, w-kindW-16)
	end := a.artifactScroll + rows
	if end > len(items) {
		end = len(items)
	}
	for i := a.artifactScroll; i < end; i++ {
		it := items[i]
		isActiveSel := i == a.artifactCursor && a.focusArtifacts
		var mark string
		if it.ReadOnly {
			if isActiveSel {
				mark = selectedRowStyle.Render("[-]")
			} else {
				mark = mutedStyle.Render("[-]")
			}
		} else {
			mark = RenderCheckedMark(a.checked[it.Path], isActiveSel)
		}

		kindCell := renderArtifactKindCell(it, kindW, isActiveSel)
		pathPad := padRightWidth(formatArtifactPathDisplay(it, pathW), pathW)
		sizeStr := format.FormatBytes(it.SizeBytes)

		var row string
		if isActiveSel {
			row = mark + selectedRowStyle.Render(" ") + kindCell + selectedRowStyle.Render(fmt.Sprintf(" %s %10s", pathPad, sizeStr))
		} else {
			tail := fmt.Sprintf(" %s %10s", pathPad, sizeStr)
			if it.ReadOnly {
				tail = mutedStyle.Render(tail)
			} else if i == a.artifactCursor {
				tail = normalTextStyle.Render(tail)
			}
			row = mark + " " + kindCell + tail
		}
		lines = append(lines, RenderFullWidthRow(w, isActiveSel, row))
	}
	return strings.Join(lines, "\n")
}

func renderArtifactKindCell(it appChecklistItem, kindW int, selected bool) string {
	if it.Badge == "" {
		kindPad := padRightWidth(format.TruncateEnd(it.Kind, kindW), kindW)
		if selected {
			return selectedRowStyle.Render(kindPad)
		}
		return kindPad
	}

	badgeSt := badgeCautionStyle
	if it.Badge == "[SYSTEM]" {
		badgeSt = mutedStyle
	}
	if selected {
		badgeSt = badgeSt.Background(colorSelectedBg)
	}

	badgeW := format.DisplayWidth(it.Badge)
	remW := maxInt(0, kindW-badgeW-1)
	rest := padRightWidth(format.TruncateEnd(it.Kind, remW), remW)
	restSt := mutedStyle
	if selected {
		restSt = selectedRowStyle
	}
	return badgeSt.Render(it.Badge) + restSt.Render(" "+rest)
}

func formatArtifactPathDisplay(it appChecklistItem, pathW int) string {
	if !it.ReadOnly || it.Note == "" || pathW < 28 {
		return format.TruncateMiddle(it.Path, pathW)
	}
	maxNote := pathW / 3
	if maxNote < 12 {
		maxNote = 12
	}
	noteText := format.TruncateEnd(it.Note, maxNote-3)
	noteSuffix := " (" + noteText + ")"
	pathBudget := maxInt(8, pathW-format.DisplayWidth(noteSuffix))
	combined := format.TruncateMiddle(it.Path, pathBudget) + noteSuffix
	return format.TruncateEnd(combined, pathW)
}
