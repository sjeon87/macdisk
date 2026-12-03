package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/projects"
)

var projectAgePresets = []agePreset{
	{Label: "Any", Dur: 0},
	{Label: "7d", Dur: 7 * 24 * time.Hour},
	{Label: "30d", Dur: 30 * 24 * time.Hour},
	{Label: "90d", Dur: 90 * 24 * time.Hour},
}

type projectsModel struct {
	result     *projects.ScanResult
	selected   map[string]bool
	cursor     int
	scroll     int
	profileIdx int
	ageIdx     int
	sortBy     string
	scanning   bool
	loaded     bool
	scanErr    string
}

func newProjectsModel() projectsModel {
	return projectsModel{
		selected: make(map[string]bool),
		sortBy:   "size",
	}
}

func (p *projectsModel) setResult(res *projects.ScanResult, err error) {
	p.scanning = false
	p.loaded = true
	if err != nil {
		p.scanErr = err.Error()
		return
	}
	p.scanErr = ""
	p.result = res
	p.selected = make(map[string]bool)
	p.profileIdx = 0
	p.cursor = 0
	p.scroll = 0
}

func (p *projectsModel) profileOptions() []string {
	opts := []string{"all"}
	if p.result == nil {
		return opts
	}
	seen := make(map[string]bool)
	for _, it := range p.result.Items {
		if it.ProfileID != "" && !seen[it.ProfileID] {
			seen[it.ProfileID] = true
			opts = append(opts, it.ProfileID)
		}
	}
	sort.Strings(opts[1:])
	return opts
}

func (p *projectsModel) activeProfileFilter() string {
	opts := p.profileOptions()
	if p.profileIdx < 0 || p.profileIdx >= len(opts) {
		return "all"
	}
	return opts[p.profileIdx]
}

func (p *projectsModel) visibleItems() []projects.ArtifactItem {
	if p.result == nil {
		return nil
	}
	prof := p.activeProfileFilter()
	minAge := projectAgePresets[p.ageIdx].Dur
	out := make([]projects.ArtifactItem, 0, len(p.result.Items))
	for _, it := range p.result.Items {
		if prof != "all" && it.ProfileID != prof {
			continue
		}
		if minAge > 0 && it.Age < minAge {
			continue
		}
		out = append(out, it)
	}

	sort.SliceStable(out, func(i, j int) bool {
		switch p.sortBy {
		case "age":
			if out[i].Age != out[j].Age {
				return out[i].Age > out[j].Age
			}
		case "project":
			lp := strings.ToLower(out[i].ProjectPath)
			rp := strings.ToLower(out[j].ProjectPath)
			if lp != rp {
				return lp < rp
			}
		}
		if out[i].SizeBytes != out[j].SizeBytes {
			return out[i].SizeBytes > out[j].SizeBytes
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func (p *projectsModel) applyDelete(succeeded []DeleteTarget) {
	if p.result == nil {
		return
	}
	deleted := make(map[string]bool, len(succeeded))
	for _, s := range succeeded {
		deleted[s.Path] = true
		delete(p.selected, s.Path)
	}
	var kept []projects.ArtifactItem
	var totalBytes, cleanBytes int64
	var activeCount, protCount int
	for _, it := range p.result.Items {
		if deleted[it.Path] {
			continue
		}
		kept = append(kept, it)
		totalBytes += it.SizeBytes
		if it.Protected {
			protCount++
		} else if it.Active {
			activeCount++
		} else {
			cleanBytes += it.SizeBytes
		}
	}
	p.result.Items = kept
	p.result.TotalBytes = totalBytes
	p.result.CleanableBytes = cleanBytes
	p.result.TotalCount = len(kept)
	p.result.ActiveCount = activeCount
	p.result.ProtectedCount = protCount

	vis := p.visibleItems()
	if p.cursor >= len(vis) {
		p.cursor = len(vis) - 1
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
}

func (p *projectsModel) gatherDeleteTargets(app *Model) ([]DeleteTarget, bool) {
	if p.result == nil {
		return nil, false
	}
	var chosen []projects.ArtifactItem
	for _, it := range p.result.Items {
		if p.selected[it.Path] && !it.Protected {
			chosen = append(chosen, it)
		}
	}
	if len(chosen) == 0 {
		vis := p.visibleItems()
		if p.cursor >= 0 && p.cursor < len(vis) {
			it := vis[p.cursor]
			if it.Protected {
				app.setToast("Protected item cannot be cleaned: "+it.ProtectReason, true)
				return nil, true
			}
			chosen = append(chosen, it)
		}
	}
	targets := make([]DeleteTarget, 0, len(chosen))
	for _, it := range chosen {
		targets = append(targets, DeleteTarget{
			Path:  it.Path,
			Label: it.Name,
			Bytes: it.SizeBytes,
			Meta:  it.ProfileID,
		})
	}
	return targets, false
}

func (p *projectsModel) update(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	vis := p.visibleItems()

	switch msg.String() {
	case "j", "down":
		if p.cursor < len(vis)-1 {
			p.cursor++
		}
	case "k", "up":
		if p.cursor > 0 {
			p.cursor--
		}
	case "g":
		p.cursor = 0
		p.scroll = 0
	case "G":
		if len(vis) > 0 {
			p.cursor = len(vis) - 1
		}
	case " ":
		if p.cursor >= 0 && p.cursor < len(vis) {
			it := vis[p.cursor]
			if it.Protected {
				app.setToast("Protected item cannot be cleaned: "+it.ProtectReason, true)
				return nil
			}
			if p.selected[it.Path] {
				delete(p.selected, it.Path)
			} else {
				p.selected[it.Path] = true
			}
		}
	case "S":
		count := 0
		for _, it := range vis {
			if !it.Protected && !it.Active && it.Safety == projects.SafetySafe {
				p.selected[it.Path] = true
				count++
			}
		}
		app.setToast(fmt.Sprintf("Selected %d SAFE stale project folders.", count), false)
	case "u":
		p.selected = make(map[string]bool)
	case "f":
		opts := p.profileOptions()
		p.profileIdx = (p.profileIdx + 1) % len(opts)
		p.cursor = 0
		p.scroll = 0
	case "t":
		p.ageIdx = (p.ageIdx + 1) % len(projectAgePresets)
		p.cursor = 0
		p.scroll = 0
	case "s":
		switch p.sortBy {
		case "size":
			p.sortBy = "age"
		case "age":
			p.sortBy = "project"
		default:
			p.sortBy = "size"
		}
	case "o":
		if p.cursor >= 0 && p.cursor < len(vis) {
			return revealInFinderCmd(vis[p.cursor].Path)
		}
	case "d":
		targets, blocked := p.gatherDeleteTargets(app)
		if blocked || len(targets) == 0 {
			return nil
		}
		app.openDeleteModal(fsutil.ModeTrash, "projects", "Move Project Artifacts to Trash", "", targets)
	case "D":
		targets, blocked := p.gatherDeleteTargets(app)
		if blocked || len(targets) == 0 {
			return nil
		}
		app.openDeleteModal(fsutil.ModePermanent, "projects", "Delete Project Artifacts Permanently", "Permanent delete removes build and dependency folders without using Trash.", targets)
	case "r":
		return app.withVolumeRefresh(app.startProjectsScan())
	}

	detailH := 6
	if bodyHeight < 18 {
		detailH = 4
	}
	listRows := maxInt(1, bodyHeight-detailH-3)
	if p.cursor < p.scroll {
		p.scroll = p.cursor
	}
	if p.cursor >= p.scroll+listRows {
		p.scroll = p.cursor - listRows + 1
	}
	return nil
}

func (p *projectsModel) view(width, height int, spin spinner.Model) string {
	if p.scanning {
		msg := fmt.Sprintf("%s Scanning project build and dependency folders...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if p.scanErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Project scan failed: "+p.scanErr))
	}

	var totalBytes, selBytes int64
	var selCount int
	if p.result != nil {
		totalBytes = p.result.TotalBytes
		for _, it := range p.result.Items {
			if p.selected[it.Path] {
				selCount++
				selBytes += it.SizeBytes
			}
		}
	}

	topLeft := titleStyle.Render("Project Build & Dependency Folders")
	topRight := mutedStyle.Render(fmt.Sprintf(
		"Prof: %s (f) | Age: %s (t) | Sort: %s (s) | Total: %s | Sel: %d (%s)",
		p.activeProfileFilter(),
		projectAgePresets[p.ageIdx].Label,
		p.sortBy,
		format.FormatBytes(totalBytes),
		selCount,
		format.FormatBytes(selBytes),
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
	innerW := maxInt(10, width-2)

	vis := p.visibleItems()
	if len(vis) == 0 {
		msg := mutedStyle.Render("No project build or dependency folders found.")
		if p.result != nil && len(p.result.Items) > 0 {
			msg = mutedStyle.Render("No project folders match the active profile and age filters.")
		}
		listBox := activePanelBorderStyle.Width(innerW).Height(listBoxH).Render(msg)
		detailBox := panelBorderStyle.Width(innerW).Height(maxInt(1, detailH-2)).Render("")
		return topLine + "\n" + listBox + "\n" + detailBox
	}

	listRows := maxInt(1, listBoxH-1)
	if p.cursor >= len(vis) {
		p.cursor = len(vis) - 1
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
	if p.cursor < p.scroll {
		p.scroll = p.cursor
	}
	if p.cursor >= p.scroll+listRows {
		p.scroll = p.cursor - listRows + 1
	}

	profW := 8
	artW := 14
	ageW := 6
	sizeW := 10
	// mark(3) + badge(9) + prof + art + age + size + 5 spaces.
	fixed := 3 + 9 + profW + artW + ageW + sizeW + 6
	projW := maxInt(10, innerW-fixed)

	hdr := ansi.Truncate(mutedStyle.Render("    Safety    Profile  Artifact       Project"), innerW, "")
	lines := []string{hdr}

	now := time.Now()
	end := p.scroll + listRows
	if end > len(vis) {
		end = len(vis)
	}
	for i := p.scroll; i < end; i++ {
		it := vis[i]
		isSel := i == p.cursor
		mark := RenderCheckedMark(p.selected[it.Path], isSel)
		badge := RenderProjectSafetyBadge(it.Safety, isSel)
		prof := padRightWidth(format.TruncateEnd(it.ProfileID, profW), profW)
		art := padRightWidth(format.TruncateEnd(it.Name, artW), artW)
		proj := padRightWidth(format.TruncateMiddle(it.ProjectName, projW), projW)
		ageStr := format.FormatAge(it.ProjectModTime, now)
		sizeStr := format.FormatBytes(it.SizeBytes)

		var row string
		if isSel {
			row = mark + selectedRowStyle.Render(" ") + badge +
				selectedRowStyle.Render(fmt.Sprintf(" %s %s %s %6s %10s", prof, art, proj, ageStr, sizeStr))
		} else {
			row = fmt.Sprintf("%s %s %s %s %s %6s %10s", mark, badge, prof, art, proj, ageStr, sizeStr)
		}
		lines = append(lines, RenderFullWidthRow(innerW, isSel, row))
	}
	listBox := activePanelBorderStyle.Width(innerW).Height(listBoxH).Render(strings.Join(lines, "\n"))

	var detailLines []string
	if p.cursor >= 0 && p.cursor < len(vis) {
		it := vis[p.cursor]
		detailLines = append(detailLines, ansi.Truncate(titleStyle.Render(format.SanitizeDisplay(it.ProjectName)+"/"+format.SanitizeDisplay(it.Name))+"  "+mutedStyle.Render(fmt.Sprintf("(%s, %d files)", strings.Join(it.Profiles, ", "), it.FileCount)), innerW, "…"))
		detailLines = append(detailLines, format.TruncateMiddle(it.Path, innerW))
		if it.Protected {
			detailLines = append(detailLines, toastErrorStyle.Render(format.TruncateEnd("Protected: "+it.ProtectReason, innerW)))
		} else if it.Note != "" {
			detailLines = append(detailLines, badgeCautionStyle.Render(format.TruncateEnd("Note: "+it.Note, innerW)))
		} else if it.Active {
			detailLines = append(detailLines, badgeCautionStyle.Render(format.TruncateEnd("Workspace changed within 7 days. Review before deletion.", innerW)))
		}
	}
	maxDetail := maxInt(1, detailH-2)
	if len(detailLines) > maxDetail {
		detailLines = detailLines[:maxDetail]
	}
	detailBox := panelBorderStyle.Width(innerW).Height(maxDetail).Render(strings.Join(detailLines, "\n"))
	return topLine + "\n" + listBox + "\n" + detailBox
}
