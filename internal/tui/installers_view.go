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
	"github.com/jeon/macdisk/internal/installers"
)

var installerKinds = []string{"", "dmg", "pkg", "zip", "iso", "xip"}

var installerAgePresets = []agePreset{
	{Label: "Any", Dur: 0},
	{Label: "7d", Dur: 7 * 24 * time.Hour},
	{Label: "30d", Dur: 30 * 24 * time.Hour},
	{Label: "90d", Dur: 90 * 24 * time.Hour},
}

type installersModel struct {
	result   *installers.ScanResult
	selected map[string]bool
	cursor   int
	scroll   int
	kindIdx  int
	ageIdx   int
	sortBy   string
	scanning bool
	loaded   bool
	scanErr  string
}

func newInstallersModel() installersModel {
	return installersModel{
		selected: make(map[string]bool),
		sortBy:   "size",
	}
}

func (m *installersModel) setResult(res *installers.ScanResult, err error) {
	m.scanning = false
	m.loaded = true
	if err != nil {
		m.scanErr = err.Error()
		return
	}
	m.scanErr = ""
	m.result = res
	m.selected = make(map[string]bool)
	m.cursor = 0
	m.scroll = 0
}

func (m *installersModel) kindLabel() string {
	k := installerKinds[m.kindIdx]
	if k == "" {
		return "All"
	}
	return strings.ToUpper(k)
}

func (m *installersModel) visibleItems() []installers.InstallerItem {
	if m.result == nil {
		return nil
	}
	wantKind := installerKinds[m.kindIdx]
	minAge := installerAgePresets[m.ageIdx].Dur
	out := make([]installers.InstallerItem, 0, len(m.result.Items))
	for _, it := range m.result.Items {
		if wantKind != "" && it.Kind != wantKind {
			continue
		}
		if minAge > 0 && it.Age < minAge {
			continue
		}
		out = append(out, it)
	}

	sort.SliceStable(out, func(i, j int) bool {
		switch m.sortBy {
		case "age":
			if out[i].Age != out[j].Age {
				return out[i].Age > out[j].Age
			}
		case "source":
			ls := strings.ToLower(out[i].Source)
			rs := strings.ToLower(out[j].Source)
			if ls != rs {
				return ls < rs
			}
		}
		if out[i].SizeBytes != out[j].SizeBytes {
			return out[i].SizeBytes > out[j].SizeBytes
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func (m *installersModel) applyDelete(succeeded []DeleteTarget) {
	if m.result == nil {
		return
	}
	deleted := make(map[string]bool, len(succeeded))
	for _, s := range succeeded {
		deleted[s.Path] = true
		delete(m.selected, s.Path)
	}
	var kept []installers.InstallerItem
	var totalBytes int64
	for _, it := range m.result.Items {
		if deleted[it.Path] {
			continue
		}
		kept = append(kept, it)
		totalBytes += it.SizeBytes
	}
	m.result.Items = kept
	m.result.TotalBytes = totalBytes
	m.result.TotalCount = len(kept)

	vis := m.visibleItems()
	if m.cursor >= len(vis) {
		m.cursor = len(vis) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func (m *installersModel) gatherDeleteTargets() []DeleteTarget {
	if m.result == nil {
		return nil
	}
	var chosen []installers.InstallerItem
	for _, it := range m.result.Items {
		if m.selected[it.Path] {
			chosen = append(chosen, it)
		}
	}
	if len(chosen) == 0 {
		vis := m.visibleItems()
		if m.cursor >= 0 && m.cursor < len(vis) {
			chosen = append(chosen, vis[m.cursor])
		}
	}
	targets := make([]DeleteTarget, 0, len(chosen))
	for _, it := range chosen {
		targets = append(targets, DeleteTarget{
			Path:  it.Path,
			Label: it.Name,
			Bytes: it.SizeBytes,
			Meta:  it.Kind,
		})
	}
	return targets
}

func (m *installersModel) update(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	vis := m.visibleItems()

	switch msg.String() {
	case "j", "down":
		if m.cursor < len(vis)-1 {
			m.cursor++
		}
	case "k", "up":
		if m.cursor > 0 {
			m.cursor--
		}
	case "g":
		m.cursor = 0
		m.scroll = 0
	case "G":
		if len(vis) > 0 {
			m.cursor = len(vis) - 1
		}
	case " ":
		if m.cursor >= 0 && m.cursor < len(vis) {
			it := vis[m.cursor]
			if m.selected[it.Path] {
				delete(m.selected, it.Path)
			} else {
				m.selected[it.Path] = true
			}
		}
	case "S":
		count := 0
		minAge := installerAgePresets[m.ageIdx].Dur
		if m.ageIdx == 0 {
			minAge = 7 * 24 * time.Hour
		}
		for _, it := range vis {
			if it.Age >= minAge {
				m.selected[it.Path] = true
				count++
			}
		}
		app.setToast(fmt.Sprintf("Selected %d visible installers.", count), false)
	case "u":
		m.selected = make(map[string]bool)
	case "f":
		m.kindIdx = (m.kindIdx + 1) % len(installerKinds)
		m.cursor = 0
		m.scroll = 0
	case "t":
		m.ageIdx = (m.ageIdx + 1) % len(installerAgePresets)
		m.cursor = 0
		m.scroll = 0
	case "s":
		switch m.sortBy {
		case "size":
			m.sortBy = "age"
		case "age":
			m.sortBy = "source"
		default:
			m.sortBy = "size"
		}
	case "o":
		if m.cursor >= 0 && m.cursor < len(vis) {
			return revealInFinderCmd(vis[m.cursor].Path)
		}
	case "d":
		targets := m.gatherDeleteTargets()
		if len(targets) == 0 {
			return nil
		}
		app.openDeleteModal(fsutil.ModeTrash, "installers", "Move Installers to Trash", "", targets)
	case "D":
		targets := m.gatherDeleteTargets()
		if len(targets) == 0 {
			return nil
		}
		app.openDeleteModal(fsutil.ModePermanent, "installers", "Delete Installers Permanently", "Permanent delete removes installer files without using Trash.", targets)
	case "r":
		return app.withVolumeRefresh(app.startInstallersScan())
	}

	detailH := 5
	if bodyHeight < 18 {
		detailH = 4
	}
	listRows := maxInt(1, bodyHeight-detailH-3)
	if m.cursor < m.scroll {
		m.scroll = m.cursor
	}
	if m.cursor >= m.scroll+listRows {
		m.scroll = m.cursor - listRows + 1
	}
	return nil
}

func (m *installersModel) view(width, height int, spin spinner.Model) string {
	if m.scanning {
		msg := fmt.Sprintf("%s Scanning leftover installer packages and disk images...", spin.View())
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}
	if m.scanErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Installer scan failed: "+m.scanErr))
	}

	var totalBytes, selBytes int64
	var selCount int
	if m.result != nil {
		totalBytes = m.result.TotalBytes
		for _, it := range m.result.Items {
			if m.selected[it.Path] {
				selCount++
				selBytes += it.SizeBytes
			}
		}
	}

	topLeft := titleStyle.Render("Forgotten Installers & Disk Images")
	topRight := mutedStyle.Render(fmt.Sprintf(
		"Kind: %s (f) | Age: %s (t) | Sort: %s (s) | Total: %s | Sel: %d (%s)",
		m.kindLabel(),
		installerAgePresets[m.ageIdx].Label,
		m.sortBy,
		format.FormatBytes(totalBytes),
		selCount,
		format.FormatBytes(selBytes),
	))
	topLine := joinLeftRight(topLeft, topRight, width)

	detailH := 5
	if height < 18 {
		detailH = 4
	}
	listBoxH := height - detailH - 3
	if listBoxH < 5 {
		listBoxH = 5
	}
	innerW := maxInt(10, width-2)

	vis := m.visibleItems()
	if len(vis) == 0 {
		msg := mutedStyle.Render("No leftover installer files found.")
		if m.result != nil && len(m.result.Items) > 0 {
			msg = mutedStyle.Render("No installers match the active kind and age filters.")
		}
		listBox := activePanelBorderStyle.Width(innerW).Height(listBoxH).Render(msg)
		detailBox := panelBorderStyle.Width(innerW).Height(maxInt(1, detailH-2)).Render("")
		return topLine + "\n" + listBox + "\n" + detailBox
	}

	listRows := maxInt(1, listBoxH-1)
	if m.cursor >= len(vis) {
		m.cursor = len(vis) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor < m.scroll {
		m.scroll = m.cursor
	}
	if m.cursor >= m.scroll+listRows {
		m.scroll = m.cursor - listRows + 1
	}

	kindW := 5
	srcW := 16
	ageW := 6
	sizeW := 10
	// mark(3) + kind(5) + src(16) + age(6) + size(10) + 5 spaces.
	nameW := maxInt(10, innerW-3-kindW-srcW-ageW-sizeW-5)

	hdr := ansi.Truncate(mutedStyle.Render("    Kind  Source           File"), innerW, "")
	lines := []string{hdr}

	now := time.Now()
	end := m.scroll + listRows
	if end > len(vis) {
		end = len(vis)
	}
	for i := m.scroll; i < end; i++ {
		it := vis[i]
		isSel := i == m.cursor
		mark := RenderCheckedMark(m.selected[it.Path], isSel)
		kindPad := padRightWidth(strings.ToUpper(it.Kind), kindW)
		srcPad := padRightWidth(format.TruncateEnd(it.Source, srcW), srcW)
		namePad := padRightWidth(format.TruncateMiddle(it.Name, nameW), nameW)
		ageStr := format.FormatAge(it.ModTime, now)
		sizeStr := format.FormatBytes(it.SizeBytes)

		var row string
		if isSel {
			row = mark + selectedRowStyle.Render(fmt.Sprintf(" %s %s %s %6s %10s", kindPad, srcPad, namePad, ageStr, sizeStr))
		} else {
			row = fmt.Sprintf("%s %s %s %s %6s %10s", mark, badgeSafeStyle.Render(kindPad), mutedStyle.Render(srcPad), namePad, ageStr, sizeStr)
		}
		lines = append(lines, RenderFullWidthRow(innerW, isSel, row))
	}
	listBox := activePanelBorderStyle.Width(innerW).Height(listBoxH).Render(strings.Join(lines, "\n"))

	var detailLines []string
	if m.cursor >= 0 && m.cursor < len(vis) {
		it := vis[m.cursor]
		detailLines = append(detailLines, ansi.Truncate(titleStyle.Render(format.SanitizeDisplay(it.Name))+"  "+mutedStyle.Render(fmt.Sprintf("(%s, %s)", strings.ToUpper(it.Kind), it.Source)), innerW, "…"))
		detailLines = append(detailLines, format.TruncateMiddle(it.Path, innerW))
	}
	maxDetail := maxInt(1, detailH-2)
	if len(detailLines) > maxDetail {
		detailLines = detailLines[:maxDetail]
	}
	detailBox := panelBorderStyle.Width(innerW).Height(maxDetail).Render(strings.Join(detailLines, "\n"))
	return topLine + "\n" + listBox + "\n" + detailBox
}
