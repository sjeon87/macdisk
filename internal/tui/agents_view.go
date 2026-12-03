package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/agents"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/models"
)

var agentAgePresets = []agePreset{
	{Label: "Any", Dur: 0},
	{Label: "7d", Dur: 7 * 24 * time.Hour},
	{Label: "14d", Dur: 14 * 24 * time.Hour},
	{Label: "30d", Dur: 30 * 24 * time.Hour},
	{Label: "90d", Dur: 90 * 24 * time.Hour},
}

type agentKindFilter int

const (
	agentFilterAll agentKindFilter = iota
	agentFilterSessions
	agentFilterCachesLogs
	agentFilterSnapshots
)

func (k agentKindFilter) String() string {
	switch k {
	case agentFilterSessions:
		return "Sessions"
	case agentFilterCachesLogs:
		return "Caches & Logs"
	case agentFilterSnapshots:
		return "Snapshots"
	default:
		return "All"
	}
}

type agentsModel struct {
	result      *agents.ScanResult
	agentCursor int
	agentScroll int
	itemCursor  int
	itemScroll  int
	focusItems  bool
	selected    map[string]bool
	ageIdx      int
	kindFilter  agentKindFilter
	sortBy      string
	scanning    bool
	loaded      bool
	scanErr     string

	showModels     bool
	modelResult    *models.ScanResult
	modelScanning  bool
	modelLoaded    bool
	modelErr       string
	providerCursor int
	providerScroll int
	modelCursor    int
	modelScroll    int
	focusModels    bool
	modelSelected  map[string]bool
}

func newAgentsModel() agentsModel {
	return agentsModel{
		selected:      make(map[string]bool),
		modelSelected: make(map[string]bool),
		sortBy:        "size",
	}
}

func agentItemKey(it agents.SessionItem) string {
	return it.AgentID + "::" + it.ID
}

func (a *agentsModel) setResult(res *agents.ScanResult, err error) {
	a.scanning = false
	a.loaded = true
	if err != nil {
		a.scanErr = err.Error()
		return
	}
	a.scanErr = ""
	a.result = res
	a.selected = make(map[string]bool)
	if res == nil || a.agentCursor >= len(res.Agents) {
		a.agentCursor = 0
	}
	a.agentScroll = 0
	a.itemCursor = 0
	a.itemScroll = 0
	a.focusItems = false
}

func (a *agentsModel) currentAgent() *agents.AgentSummary {
	if a.result == nil || a.agentCursor < 0 || a.agentCursor >= len(a.result.Agents) {
		return nil
	}
	return &a.result.Agents[a.agentCursor]
}

func (a *agentsModel) visibleItemsFor(ag *agents.AgentSummary) []agents.SessionItem {
	if ag == nil {
		return nil
	}
	minAge := agentAgePresets[a.ageIdx].Dur
	out := make([]agents.SessionItem, 0, len(ag.Items))
	for _, it := range ag.Items {
		if minAge > 0 && it.Age < minAge {
			continue
		}
		switch a.kindFilter {
		case agentFilterSessions:
			if it.Kind != agents.KindSession && it.Kind != agents.KindArchive {
				continue
			}
		case agentFilterCachesLogs:
			if it.Kind != agents.KindCache && it.Kind != agents.KindLog {
				continue
			}
		case agentFilterSnapshots:
			if it.Kind != agents.KindSnapshot {
				continue
			}
		}
		out = append(out, it)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if a.sortBy == "age" {
			if out[i].Age != out[j].Age {
				return out[i].Age > out[j].Age
			}
		}
		if out[i].SizeBytes != out[j].SizeBytes {
			return out[i].SizeBytes > out[j].SizeBytes
		}
		return out[i].Title < out[j].Title
	})
	return out
}

func (a *agentsModel) applyDelete(succeeded []DeleteTarget) {
	if a.result == nil {
		return
	}
	deleted := make(map[string]bool, len(succeeded))
	for _, s := range succeeded {
		deleted[s.Path] = true
	}

	var totalCleanable, totalProtected int64
	var totalSessions int
	keptAgents := make([]agents.AgentSummary, 0, len(a.result.Agents))

	for _, ag := range a.result.Agents {
		keptItems := make([]agents.SessionItem, 0, len(ag.Items))
		ag.TotalBytes = 0
		ag.SessionBytes = 0
		ag.CacheLogBytes = 0
		ag.SnapshotBytes = 0
		ag.SessionCount = 0
		ag.ActiveCount = 0

		for _, it := range ag.Items {
			if it.DeleteChildren {
				// Re-check remaining children on disk when DeleteChildren kept parent folder.
				var remBytes int64
				var remCount int64
				if entries, err := os.ReadDir(it.PrimaryPath); err == nil {
					for _, e := range entries {
						if e.Name() == ".DS_Store" {
							continue
						}
						cp := filepath.Join(it.PrimaryPath, e.Name())
						if !deleted[cp] {
							if sz, serr := fsutil.MeasurePathSize(cp); serr == nil {
								remBytes += sz
								remCount++
							}
						}
					}
				}
				if remBytes == 0 {
					delete(a.selected, agentItemKey(it))
					continue
				}
				it.SizeBytes = remBytes
				it.ItemCount = remCount
			} else {
				var remPaths []string
				for _, p := range it.Paths {
					if !deleted[p] {
						remPaths = append(remPaths, p)
					}
				}
				if len(remPaths) == 0 {
					delete(a.selected, agentItemKey(it))
					continue
				}
				it.Paths = remPaths
			}

			keptItems = append(keptItems, it)
			ag.TotalBytes += it.SizeBytes
			switch it.Kind {
			case agents.KindSession, agents.KindArchive:
				ag.SessionBytes += it.SizeBytes
				ag.SessionCount++
			case agents.KindCache, agents.KindLog:
				ag.CacheLogBytes += it.SizeBytes
			case agents.KindSnapshot:
				ag.SnapshotBytes += it.SizeBytes
			}
			if it.Active {
				ag.ActiveCount++
			}
		}

		ag.Items = keptItems
		if ag.TotalBytes > 0 || ag.ProtectedBytes > 0 {
			keptAgents = append(keptAgents, ag)
			totalCleanable += ag.TotalBytes
			totalSessions += ag.SessionCount
			totalProtected += ag.ProtectedBytes
		}
	}

	a.result.Agents = keptAgents
	a.result.TotalCleanable = totalCleanable
	a.result.TotalSessions = totalSessions
	a.result.TotalProtected = totalProtected

	if a.agentCursor >= len(keptAgents) {
		a.agentCursor = len(keptAgents) - 1
	}
	if a.agentCursor < 0 {
		a.agentCursor = 0
	}
	a.itemCursor = 0
	a.itemScroll = 0
}

func (a *agentsModel) selectedItems() []agents.SessionItem {
	if a.result == nil {
		return nil
	}
	var out []agents.SessionItem
	for _, ag := range a.result.Agents {
		for _, it := range ag.Items {
			if a.selected[agentItemKey(it)] {
				out = append(out, it)
			}
		}
	}
	return out
}

func (a *agentsModel) gatherDeleteTargets(app *Model) ([]DeleteTarget, bool) {
	items := a.selectedItems()
	if len(items) == 0 {
		ag := a.currentAgent()
		vis := a.visibleItemsFor(ag)
		if a.focusItems && a.itemCursor >= 0 && a.itemCursor < len(vis) {
			items = []agents.SessionItem{vis[a.itemCursor]}
		} else {
			for _, it := range vis {
				if !it.Active {
					items = append(items, it)
				}
			}
			if len(items) == 0 && len(vis) > 0 && vis[0].Active {
				app.setToast("Active session (<1h old) is protected.", true)
				return nil, true
			}
		}
	}

	var targets []DeleteTarget
	for _, it := range items {
		if it.Active {
			app.setToast("Active session (<1h old) is protected.", true)
			return nil, true
		}
		if it.DeleteChildren {
			entries, err := os.ReadDir(it.PrimaryPath)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if entry.Name() == ".DS_Store" {
					continue
				}
				cp := filepath.Join(it.PrimaryPath, entry.Name())
				sz, _ := fsutil.MeasurePathSize(cp)
				targets = append(targets, DeleteTarget{
					Path:  cp,
					Label: entry.Name(),
					Bytes: sz,
					Meta:  it.ID,
				})
			}
			continue
		}
		for _, p := range it.Paths {
			sz, _ := fsutil.MeasurePathSize(p)
			if sz == 0 && len(it.Paths) == 1 {
				sz = it.SizeBytes
			}
			targets = append(targets, DeleteTarget{
				Path:  p,
				Label: it.Title,
				Bytes: sz,
				Meta:  it.ID,
			})
		}
	}
	return targets, false
}

func (a *agentsModel) update(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	if msg.String() == "v" {
		a.showModels = !a.showModels
		if a.showModels && !a.modelLoaded && !a.modelScanning && !app.cfg.DisableAutoScan {
			return app.startModelsScan()
		}
		return nil
	}
	if a.showModels {
		return a.updateModels(msg, bodyHeight, app)
	}

	ag := a.currentAgent()
	vis := a.visibleItemsFor(ag)

	switch msg.String() {
	case "j", "down":
		if a.focusItems {
			if a.itemCursor < len(vis)-1 {
				a.itemCursor++
			}
		} else if a.result != nil && a.agentCursor < len(a.result.Agents)-1 {
			a.agentCursor++
			a.itemCursor = 0
			a.itemScroll = 0
		}
	case "k", "up":
		if a.focusItems {
			if a.itemCursor > 0 {
				a.itemCursor--
			}
		} else if a.agentCursor > 0 {
			a.agentCursor--
			a.itemCursor = 0
			a.itemScroll = 0
		}
	case "g":
		if a.focusItems {
			a.itemCursor = 0
			a.itemScroll = 0
		} else {
			a.agentCursor = 0
			a.agentScroll = 0
			a.itemCursor = 0
		}
	case "G":
		if a.focusItems {
			if len(vis) > 0 {
				a.itemCursor = len(vis) - 1
			}
		} else if a.result != nil && len(a.result.Agents) > 0 {
			a.agentCursor = len(a.result.Agents) - 1
			a.itemCursor = 0
		}
	case "enter", "l", "right":
		if len(vis) > 0 {
			a.focusItems = true
		}
	case "h", "left", "esc":
		a.focusItems = false
	case " ":
		if a.focusItems {
			if a.itemCursor >= 0 && a.itemCursor < len(vis) {
				it := vis[a.itemCursor]
				if it.Active {
					app.setToast("Active session (<1h old) is protected.", true)
					return nil
				}
				key := agentItemKey(it)
				if a.selected[key] {
					delete(a.selected, key)
				} else {
					a.selected[key] = true
				}
			}
		} else if len(vis) > 0 {
			allChecked := true
			hasSelectable := false
			for _, it := range vis {
				if it.Active {
					continue
				}
				hasSelectable = true
				if !a.selected[agentItemKey(it)] {
					allChecked = false
					break
				}
			}
			if !hasSelectable {
				app.setToast("Active session (<1h old) is protected.", true)
				return nil
			}
			for _, it := range vis {
				if it.Active {
					continue
				}
				key := agentItemKey(it)
				if allChecked {
					delete(a.selected, key)
				} else {
					a.selected[key] = true
				}
			}
		}
	case "S":
		if a.result != nil {
			count := 0
			for _, agItem := range a.result.Agents {
				for _, it := range agItem.Items {
					if !it.Active && it.Safety == agents.SafetySafe {
						a.selected[agentItemKey(it)] = true
						count++
					}
				}
			}
			app.setToast(fmt.Sprintf("Selected %d SAFE AI agent items.", count), false)
		}
	case "t":
		a.ageIdx = (a.ageIdx + 1) % len(agentAgePresets)
		a.itemCursor = 0
		a.itemScroll = 0
	case "f":
		a.kindFilter = (a.kindFilter + 1) % 4
		a.itemCursor = 0
		a.itemScroll = 0
	case "s":
		if a.sortBy == "size" {
			a.sortBy = "age"
		} else {
			a.sortBy = "size"
		}
	case "u":
		a.selected = make(map[string]bool)
	case "o":
		if a.focusItems && a.itemCursor >= 0 && a.itemCursor < len(vis) {
			return revealInFinderCmd(vis[a.itemCursor].PrimaryPath)
		}
		if ag != nil {
			return revealInFinderCmd(ag.RootPath)
		}
	case "d":
		targets, blocked := a.gatherDeleteTargets(app)
		if blocked || len(targets) == 0 {
			return nil
		}
		app.openDeleteModal(fsutil.ModeTrash, "agents", "Move AI Agent Items to Trash", "", targets)
	case "D":
		targets, blocked := a.gatherDeleteTargets(app)
		if blocked || len(targets) == 0 {
			return nil
		}
		app.openDeleteModal(fsutil.ModePermanent, "agents", "Delete AI Agent Items Permanently", "Permanent delete removes session or cache files without using Trash.", targets)
	case "r":
		return app.withVolumeRefresh(app.startAgentsScan())
	}

	agentRows := maxInt(1, bodyHeight-4)
	itemRows := maxInt(1, bodyHeight-5)
	if a.agentCursor < a.agentScroll {
		a.agentScroll = a.agentCursor
	}
	if a.agentCursor >= a.agentScroll+agentRows {
		a.agentScroll = a.agentCursor - agentRows + 1
	}
	if a.itemCursor < a.itemScroll {
		a.itemScroll = a.itemCursor
	}
	if a.itemCursor >= a.itemScroll+itemRows {
		a.itemScroll = a.itemCursor - itemRows + 1
	}
	return nil
}

func (a *agentsModel) view(width, height int, spin spinner.Model) string {
	if a.showModels {
		return a.viewModels(width, height, spin)
	}
	if a.scanning {
		msg := fmt.Sprintf("%s Scanning AI agent session and cache folders...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if a.scanErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Agent scan failed: "+a.scanErr))
	}

	var cleanTotal, protTotal int64
	var selCount int
	var selBytes int64
	if a.result != nil {
		cleanTotal = a.result.TotalCleanable
		protTotal = a.result.TotalProtected
		for _, ag := range a.result.Agents {
			for _, it := range ag.Items {
				if a.selected[agentItemKey(it)] {
					selCount++
					selBytes += it.SizeBytes
				}
			}
		}
	}

	topLeft := titleStyle.Render("AI Agent Sessions & Caches")
	topRight := mutedStyle.Render(fmt.Sprintf(
		"Age: %s (t) | Kind: %s (f) | Sort: %s (s) | Cleanable: %s | Protected: %s | Sel: %d (%s)",
		agentAgePresets[a.ageIdx].Label,
		a.kindFilter.String(),
		a.sortBy,
		format.FormatBytes(cleanTotal),
		format.FormatBytes(protTotal),
		selCount,
		format.FormatBytes(selBytes),
	))
	topLine := joinLeftRight(topLeft, topRight, width)

	boxH := height - 3
	if boxH < 4 {
		boxH = 4
	}

	if a.result == nil || len(a.result.Agents) == 0 {
		msg := mutedStyle.Render("No AI agent directories found.")
		return topLine + "\n" + activePanelBorderStyle.Width(width-2).Height(boxH).Render(msg)
	}

	leftW := width * 36 / 100
	if leftW < 28 {
		leftW = 28
	}
	rightW := width - leftW
	if rightW < 36 {
		rightW = 36
		leftW = width - rightW
	}

	leftContent := a.renderAgentsPane(leftW-2, boxH)
	rightContent := a.renderItemsPane(rightW-2, boxH)

	leftStyle := activePanelBorderStyle
	rightStyle := panelBorderStyle
	if a.focusItems {
		leftStyle = panelBorderStyle
		rightStyle = activePanelBorderStyle
	}

	leftBox := leftStyle.Width(leftW - 2).Height(boxH).Render(leftContent)
	rightBox := rightStyle.Width(rightW - 2).Height(boxH).Render(rightContent)
	return topLine + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, leftBox, rightBox)
}

func (a *agentsModel) renderAgentsPane(w, h int) string {
	rows := maxInt(1, h-1)
	if a.agentCursor < a.agentScroll {
		a.agentScroll = a.agentCursor
	}
	if a.agentCursor >= a.agentScroll+rows {
		a.agentScroll = a.agentCursor - rows + 1
	}

	nameW := maxInt(6, w-19)
	lines := []string{ansi.Truncate(mutedStyle.Render(fmt.Sprintf("    %-*s %3s %10s", nameW, "Agent", "Ses", "Clean")), w, "")}

	end := a.agentScroll + rows
	if end > len(a.result.Agents) {
		end = len(a.result.Agents)
	}
	for i := a.agentScroll; i < end; i++ {
		ag := a.result.Agents[i]
		checkedAny := false
		for _, it := range ag.Items {
			if a.selected[agentItemKey(it)] {
				checkedAny = true
				break
			}
		}
		isSel := i == a.agentCursor
		mark := RenderCheckedMark(checkedAny, isSel)
		namePad := padRightWidth(format.TruncateEnd(ag.Name, nameW), nameW)
		sizeStr := format.FormatBytes(ag.TotalBytes)

		var row string
		if isSel {
			row = mark + selectedRowStyle.Render(fmt.Sprintf(" %s %3d %10s", namePad, ag.SessionCount, sizeStr))
		} else {
			row = fmt.Sprintf("%s %s %3d %10s", mark, namePad, ag.SessionCount, sizeStr)
		}
		lines = append(lines, RenderFullWidthRow(w, isSel, row))
	}
	return strings.Join(lines, "\n")
}

func (a *agentsModel) renderItemsPane(w, h int) string {
	ag := a.currentAgent()
	if ag == nil {
		return mutedStyle.Render("Select an AI agent.")
	}

	summaryLine := ansi.Truncate(titleStyle.Render(ag.Name)+"  "+mutedStyle.Render(fmt.Sprintf(
		"Sess: %s | Cache/Log: %s | Snap: %s | Prot: %s",
		format.FormatBytes(ag.SessionBytes),
		format.FormatBytes(ag.CacheLogBytes),
		format.FormatBytes(ag.SnapshotBytes),
		format.FormatBytes(ag.ProtectedBytes),
	)), w, "…")

	vis := a.visibleItemsFor(ag)
	if len(vis) == 0 {
		return summaryLine + "\n" + mutedStyle.Render("No items match the active age and kind filters.")
	}

	rows := maxInt(1, h-2)
	if a.itemCursor >= len(vis) {
		a.itemCursor = len(vis) - 1
	}
	if a.itemCursor < 0 {
		a.itemCursor = 0
	}
	if a.itemCursor < a.itemScroll {
		a.itemScroll = a.itemCursor
	}
	if a.itemCursor >= a.itemScroll+rows {
		a.itemScroll = a.itemCursor - rows + 1
	}

	showKind := w >= 44
	fixed := 32 // mark(4) + badge(10) + age(7) + size(11)
	if showKind {
		fixed += 5 // kind(4) + space(1)
	}
	titleW := maxInt(8, w-fixed)

	colHdr := ansi.Truncate(mutedStyle.Render("    Safety    Title / Age / Size"), w, "")
	lines := []string{summaryLine, colHdr}

	now := time.Now()
	end := a.itemScroll + rows
	if end > len(vis) {
		end = len(vis)
	}
	for i := a.itemScroll; i < end; i++ {
		it := vis[i]
		isActiveSel := i == a.itemCursor && a.focusItems
		mark := RenderCheckedMark(a.selected[agentItemKey(it)], isActiveSel)
		badge := RenderAgentSafetyBadge(it.Safety, isActiveSel)
		titlePad := padRightWidth(format.TruncateMiddle(it.Title, titleW), titleW)
		ageStr := format.FormatAge(it.ModTime, now)
		sizeStr := format.FormatBytes(it.SizeBytes)

		var row string
		if isActiveSel {
			if showKind {
				row = mark + selectedRowStyle.Render(" ") + badge + selectedRowStyle.Render(fmt.Sprintf(" %s %s %6s %10s", shortKindTag(it.Kind), titlePad, ageStr, sizeStr))
			} else {
				row = mark + selectedRowStyle.Render(" ") + badge + selectedRowStyle.Render(fmt.Sprintf(" %s %6s %10s", titlePad, ageStr, sizeStr))
			}
		} else {
			if showKind {
				row = fmt.Sprintf("%s %s %s %s %6s %10s", mark, badge, shortKindTag(it.Kind), titlePad, ageStr, sizeStr)
			} else {
				row = fmt.Sprintf("%s %s %s %6s %10s", mark, badge, titlePad, ageStr, sizeStr)
			}
			if i == a.itemCursor {
				row = normalTextStyle.Render(row)
			}
		}
		lines = append(lines, RenderFullWidthRow(w, isActiveSel, row))
	}
	return strings.Join(lines, "\n")
}

func shortKindTag(k agents.ItemKind) string {
	switch k {
	case agents.KindSession:
		return "sess"
	case agents.KindArchive:
		return "arch"
	case agents.KindCache:
		return "cach"
	case agents.KindLog:
		return "log "
	case agents.KindSnapshot:
		return "snap"
	default:
		return "item"
	}
}

func (a *agentsModel) setModelResult(res *models.ScanResult, err error) {
	a.modelScanning = false
	a.modelLoaded = true
	if err != nil {
		a.modelErr = err.Error()
		return
	}
	a.modelErr = ""
	a.modelResult = res
	a.modelSelected = make(map[string]bool)
	if res == nil || a.providerCursor >= len(res.Providers) {
		a.providerCursor = 0
	}
	a.providerScroll = 0
	a.modelCursor = 0
	a.modelScroll = 0
	a.focusModels = false
}

func (a *agentsModel) currentProvider() *models.ProviderSummary {
	if a.modelResult == nil || a.providerCursor < 0 || a.providerCursor >= len(a.modelResult.Providers) {
		return nil
	}
	return &a.modelResult.Providers[a.providerCursor]
}

func (a *agentsModel) visibleModelsFor(ps *models.ProviderSummary) []models.ModelItem {
	if ps == nil {
		return nil
	}
	minAge := agentAgePresets[a.ageIdx].Dur
	out := make([]models.ModelItem, 0, len(ps.Items))
	for _, it := range ps.Items {
		if minAge > 0 && it.Age < minAge {
			continue
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a.sortBy == "age" {
			if out[i].Age != out[j].Age {
				return out[i].Age > out[j].Age
			}
		}
		if out[i].SizeBytes != out[j].SizeBytes {
			return out[i].SizeBytes > out[j].SizeBytes
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (a *agentsModel) applyModelsDelete(succeeded []DeleteTarget) {
	if a.modelResult == nil {
		return
	}
	deleted := make(map[string]bool, len(succeeded))
	for _, s := range succeeded {
		deleted[s.Path] = true
	}

	var keptProviders []models.ProviderSummary
	var allItems []models.ModelItem
	var totalBytes int64
	for _, ps := range a.modelResult.Providers {
		var keptItems []models.ModelItem
		var provBytes int64
		for _, it := range ps.Items {
			var remPaths []string
			for _, p := range it.Paths {
				if !deleted[p] {
					remPaths = append(remPaths, p)
				}
			}
			if len(remPaths) == 0 || deleted[it.PrimaryPath] {
				delete(a.modelSelected, it.ID)
				continue
			}
			it.Paths = remPaths
			keptItems = append(keptItems, it)
			provBytes += it.SizeBytes
			allItems = append(allItems, it)
		}
		ps.Items = keptItems
		ps.ModelCount = len(keptItems)
		ps.TotalBytes = provBytes
		if len(keptItems) > 0 {
			keptProviders = append(keptProviders, ps)
			totalBytes += provBytes
		}
	}
	a.modelResult.Providers = keptProviders
	a.modelResult.Items = allItems
	a.modelResult.TotalBytes = totalBytes
	a.modelResult.TotalCount = len(allItems)
	if a.providerCursor >= len(keptProviders) {
		a.providerCursor = len(keptProviders) - 1
	}
	if a.providerCursor < 0 {
		a.providerCursor = 0
	}
	a.modelCursor = 0
	a.modelScroll = 0
}

func (a *agentsModel) gatherModelDeleteTargets() ([]DeleteTarget, bool) {
	if a.modelResult == nil {
		return nil, false
	}
	var chosen []models.ModelItem
	for _, ps := range a.modelResult.Providers {
		for _, it := range ps.Items {
			if a.modelSelected[it.ID] {
				chosen = append(chosen, it)
			}
		}
	}
	if len(chosen) == 0 {
		ps := a.currentProvider()
		vis := a.visibleModelsFor(ps)
		if a.focusModels && a.modelCursor >= 0 && a.modelCursor < len(vis) {
			chosen = append(chosen, vis[a.modelCursor])
		} else {
			chosen = append(chosen, vis...)
		}
	}
	var targets []DeleteTarget
	seenPaths := make(map[string]bool)
	hasShared := false
	for _, it := range chosen {
		if it.SharedBlobs {
			hasShared = true
		}
		paths := it.Paths
		if len(paths) == 0 && it.PrimaryPath != "" {
			paths = []string{it.PrimaryPath}
		}
		for _, p := range paths {
			if seenPaths[p] {
				continue
			}
			seenPaths[p] = true
			sz, _ := fsutil.MeasurePathSize(p)
			if sz == 0 && len(paths) == 1 {
				sz = it.SizeBytes
			}
			targets = append(targets, DeleteTarget{
				Path:  p,
				Label: it.Name,
				Bytes: sz,
				Meta:  it.ID,
			})
		}
	}
	return targets, hasShared
}

func (a *agentsModel) updateModels(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	ps := a.currentProvider()
	vis := a.visibleModelsFor(ps)

	switch msg.String() {
	case "j", "down":
		if a.focusModels {
			if a.modelCursor < len(vis)-1 {
				a.modelCursor++
			}
		} else if a.modelResult != nil && a.providerCursor < len(a.modelResult.Providers)-1 {
			a.providerCursor++
			a.modelCursor = 0
			a.modelScroll = 0
		}
	case "k", "up":
		if a.focusModels {
			if a.modelCursor > 0 {
				a.modelCursor--
			}
		} else if a.providerCursor > 0 {
			a.providerCursor--
			a.modelCursor = 0
			a.modelScroll = 0
		}
	case "g":
		if a.focusModels {
			a.modelCursor = 0
			a.modelScroll = 0
		} else {
			a.providerCursor = 0
			a.providerScroll = 0
			a.modelCursor = 0
		}
	case "G":
		if a.focusModels {
			if len(vis) > 0 {
				a.modelCursor = len(vis) - 1
			}
		} else if a.modelResult != nil && len(a.modelResult.Providers) > 0 {
			a.providerCursor = len(a.modelResult.Providers) - 1
			a.modelCursor = 0
		}
	case "enter", "l", "right":
		if len(vis) > 0 {
			a.focusModels = true
		}
	case "h", "left", "esc":
		a.focusModels = false
	case " ":
		if a.focusModels {
			if a.modelCursor >= 0 && a.modelCursor < len(vis) {
				it := vis[a.modelCursor]
				if a.modelSelected[it.ID] {
					delete(a.modelSelected, it.ID)
				} else {
					a.modelSelected[it.ID] = true
				}
			}
		} else if len(vis) > 0 {
			allChecked := true
			for _, it := range vis {
				if !a.modelSelected[it.ID] {
					allChecked = false
					break
				}
			}
			for _, it := range vis {
				if allChecked {
					delete(a.modelSelected, it.ID)
				} else {
					a.modelSelected[it.ID] = true
				}
			}
		}
	case "u":
		a.modelSelected = make(map[string]bool)
	case "t":
		a.ageIdx = (a.ageIdx + 1) % len(agentAgePresets)
		a.modelCursor = 0
		a.modelScroll = 0
	case "s":
		if a.sortBy == "size" {
			a.sortBy = "age"
		} else {
			a.sortBy = "size"
		}
	case "o":
		if a.focusModels && a.modelCursor >= 0 && a.modelCursor < len(vis) {
			return revealInFinderCmd(vis[a.modelCursor].PrimaryPath)
		}
		if ps != nil && len(ps.RootPaths) > 0 {
			return revealInFinderCmd(ps.RootPaths[0])
		}
	case "d":
		targets, hasShared := a.gatherModelDeleteTargets()
		if len(targets) == 0 {
			return nil
		}
		if hasShared {
			app.setToast("Shared Ollama blobs stay protected. Use ollama rm to remove all unused layers.", false)
		}
		app.openDeleteModal(fsutil.ModeTrash, "models", "Move Local AI Models to Trash", "", targets)
	case "D":
		targets, hasShared := a.gatherModelDeleteTargets()
		if len(targets) == 0 {
			return nil
		}
		warn := "Permanent delete removes local model weights without using Trash."
		if hasShared {
			warn = "Shared Ollama blobs remain protected. Permanent delete removes only unshared files."
		}
		app.openDeleteModal(fsutil.ModePermanent, "models", "Delete Local AI Models Permanently", warn, targets)
	case "r":
		return app.withVolumeRefresh(app.startModelsScan())
	}

	provRows := maxInt(1, bodyHeight-4)
	modRows := maxInt(1, bodyHeight-5)
	if a.providerCursor < a.providerScroll {
		a.providerScroll = a.providerCursor
	}
	if a.providerCursor >= a.providerScroll+provRows {
		a.providerScroll = a.providerCursor - provRows + 1
	}
	if a.modelCursor < a.modelScroll {
		a.modelScroll = a.modelCursor
	}
	if a.modelCursor >= a.modelScroll+modRows {
		a.modelScroll = a.modelCursor - modRows + 1
	}
	return nil
}

func (a *agentsModel) viewModels(width, height int, spin spinner.Model) string {
	if a.modelScanning {
		msg := fmt.Sprintf("%s Scanning local AI model stores...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if a.modelErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Local models scan failed: "+a.modelErr))
	}

	var totalBytes, selBytes int64
	var selCount int
	if a.modelResult != nil {
		totalBytes = a.modelResult.TotalBytes
		for _, ps := range a.modelResult.Providers {
			for _, it := range ps.Items {
				if a.modelSelected[it.ID] {
					selCount++
					selBytes += it.SizeBytes
				}
			}
		}
	}

	topLeft := titleStyle.Render("Local AI Models")
	topRight := mutedStyle.Render(fmt.Sprintf(
		"Age: %s (t) | Sort: %s (s) | Total: %s | Sel: %d (%s) | v: Agents",
		agentAgePresets[a.ageIdx].Label,
		a.sortBy,
		format.FormatBytes(totalBytes),
		selCount,
		format.FormatBytes(selBytes),
	))
	topLine := joinLeftRight(topLeft, topRight, width)

	boxH := height - 3
	if boxH < 4 {
		boxH = 4
	}

	if a.modelResult == nil || len(a.modelResult.Providers) == 0 {
		emptyMsg := "No local AI model stores found."
		if !a.modelLoaded {
			emptyMsg = "Press r to scan local AI model stores."
		}
		return topLine + "\n" + activePanelBorderStyle.Width(width-2).Height(boxH).Render(mutedStyle.Render(emptyMsg))
	}

	leftW := width * 36 / 100
	if leftW < 28 {
		leftW = 28
	}
	rightW := width - leftW
	if rightW < 36 {
		rightW = 36
		leftW = width - rightW
	}

	leftContent := a.renderProvidersPane(leftW-2, boxH)
	rightContent := a.renderModelsPane(rightW-2, boxH)

	leftStyle := activePanelBorderStyle
	rightStyle := panelBorderStyle
	if a.focusModels {
		leftStyle = panelBorderStyle
		rightStyle = activePanelBorderStyle
	}
	leftBox := leftStyle.Width(leftW - 2).Height(boxH).Render(leftContent)
	rightBox := rightStyle.Width(rightW - 2).Height(boxH).Render(rightContent)
	return topLine + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, leftBox, rightBox)
}

func (a *agentsModel) renderProvidersPane(w, h int) string {
	rows := maxInt(1, h-1)
	if a.providerCursor < a.providerScroll {
		a.providerScroll = a.providerCursor
	}
	if a.providerCursor >= a.providerScroll+rows {
		a.providerScroll = a.providerCursor - rows + 1
	}

	nameW := maxInt(6, w-19)
	lines := []string{ansi.Truncate(mutedStyle.Render(fmt.Sprintf("    %-*s %3s %10s", nameW, "Provider", "Num", "Size")), w, "")}

	end := a.providerScroll + rows
	if end > len(a.modelResult.Providers) {
		end = len(a.modelResult.Providers)
	}
	for i := a.providerScroll; i < end; i++ {
		ps := a.modelResult.Providers[i]
		checkedAny := false
		for _, it := range ps.Items {
			if a.modelSelected[it.ID] {
				checkedAny = true
				break
			}
		}
		isSel := i == a.providerCursor
		mark := RenderCheckedMark(checkedAny, isSel)
		namePad := padRightWidth(format.TruncateEnd(ps.Name, nameW), nameW)
		sizeStr := format.FormatBytes(ps.TotalBytes)

		var row string
		if isSel {
			row = mark + selectedRowStyle.Render(fmt.Sprintf(" %s %3d %10s", namePad, ps.ModelCount, sizeStr))
		} else {
			row = fmt.Sprintf("%s %s %3d %10s", mark, namePad, ps.ModelCount, sizeStr)
		}
		lines = append(lines, RenderFullWidthRow(w, isSel, row))
	}
	return strings.Join(lines, "\n")
}

func (a *agentsModel) renderModelsPane(w, h int) string {
	ps := a.currentProvider()
	if ps == nil {
		return mutedStyle.Render("Select an AI model provider.")
	}

	summaryLine := ansi.Truncate(titleStyle.Render(ps.Name)+"  "+mutedStyle.Render(fmt.Sprintf(
		"%d models | %s",
		ps.ModelCount,
		format.FormatBytes(ps.TotalBytes),
	)), w, "…")

	vis := a.visibleModelsFor(ps)
	if len(vis) == 0 {
		return summaryLine + "\n" + mutedStyle.Render("No models match the active age filter.")
	}

	rows := maxInt(1, h-2)
	if a.modelCursor >= len(vis) {
		a.modelCursor = len(vis) - 1
	}
	if a.modelCursor < 0 {
		a.modelCursor = 0
	}
	if a.modelCursor < a.modelScroll {
		a.modelScroll = a.modelCursor
	}
	if a.modelCursor >= a.modelScroll+rows {
		a.modelScroll = a.modelCursor - rows + 1
	}

	curItem := vis[a.modelCursor]
	subHdr := mutedStyle.Render("    Safety    Model / Age / Size")
	if curItem.Hint != "" {
		subHdr = badgeCautionStyle.Render(curItem.Hint)
	}
	lines := []string{summaryLine, ansi.Truncate(subHdr, w, "…")}

	fixed := 32 // mark(4) + badge(9) + spaces(2) + age(6) + size(10) + 1
	nameW := maxInt(8, w-fixed)
	now := time.Now()
	end := a.modelScroll + rows
	if end > len(vis) {
		end = len(vis)
	}
	for i := a.modelScroll; i < end; i++ {
		it := vis[i]
		isActiveSel := i == a.modelCursor && a.focusModels
		mark := RenderCheckedMark(a.modelSelected[it.ID], isActiveSel)
		badge := badgeCautionStyle.Render("[CAUTION]")
		if isActiveSel {
			badge = badgeCautionStyle.Background(colorSelectedBg).Render("[CAUTION]")
		}
		namePad := padRightWidth(format.TruncateMiddle(it.Name, nameW), nameW)
		ageStr := format.FormatAge(it.ModTime, now)
		sizeStr := format.FormatBytes(it.SizeBytes)

		var row string
		if isActiveSel {
			row = mark + selectedRowStyle.Render(" ") + badge + selectedRowStyle.Render(fmt.Sprintf(" %s %6s %10s", namePad, ageStr, sizeStr))
		} else {
			row = fmt.Sprintf("%s %s %s %6s %10s", mark, badge, namePad, ageStr, sizeStr)
			if i == a.modelCursor {
				row = normalTextStyle.Render(row)
			}
		}
		lines = append(lines, RenderFullWidthRow(w, isActiveSel, row))
	}
	return strings.Join(lines, "\n")
}
