package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/scanner"
	"github.com/jeon/macdisk/internal/treemap"
)

type explorerLayoutMode int

const (
	layoutAuto explorerLayoutMode = iota
	layoutTreemapOnly
	layoutListOnly
)

func (m explorerLayoutMode) String() string {
	switch m {
	case layoutTreemapOnly:
		return "Treemap"
	case layoutListOnly:
		return "List"
	default:
		return "Split"
	}
}

type explorerModel struct {
	root         *scanner.Node
	current      *scanner.Node
	visible      []*scanner.Node
	cursor       int
	scroll       int
	selected     map[string]bool
	sortField    scanner.SortField
	useApparent  bool
	layoutMode   explorerLayoutMode
	filterActive bool
	filterInput  textinput.Model
	scanning     bool
	scanErr      string
	permErrors   int64
	progress     scanner.Progress
}

func newExplorerModel(useApparent bool) explorerModel {
	fi := textinput.New()
	fi.Placeholder = "Filter names..."
	fi.CharLimit = 64
	fi.Width = 28
	return explorerModel{
		selected:    make(map[string]bool),
		sortField:   scanner.SortSize,
		useApparent: useApparent,
		filterInput: fi,
	}
}

func (e *explorerModel) setTree(res *scanner.ScanResult) {
	e.scanning = false
	if res == nil || res.Root == nil {
		return
	}
	e.root = res.Root
	e.current = res.Root
	e.permErrors = res.PermissionErrors
	e.scanErr = ""
	e.selected = make(map[string]bool)
	e.cursor = 0
	e.scroll = 0
	e.rebuildVisible()
}

func (e *explorerModel) rebuildVisible() {
	if e.current == nil {
		e.visible = nil
		return
	}
	e.current.SortChildren(e.sortField, e.useApparent)
	query := strings.ToLower(strings.TrimSpace(e.filterInput.Value()))
	if query == "" {
		e.visible = append([]*scanner.Node(nil), e.current.Children...)
	} else {
		e.visible = make([]*scanner.Node, 0, len(e.current.Children))
		for _, child := range e.current.Children {
			if strings.Contains(strings.ToLower(child.Name), query) {
				e.visible = append(e.visible, child)
			}
		}
	}
	if e.cursor >= len(e.visible) {
		e.cursor = len(e.visible) - 1
	}
	if e.cursor < 0 {
		e.cursor = 0
	}
}

func (e *explorerModel) selectedTargets() []DeleteTarget {
	if len(e.selected) > 0 && e.current != nil {
		var out []DeleteTarget
		for _, child := range e.current.Children {
			if e.selected[child.Path] {
				out = append(out, DeleteTarget{
					Path:  child.Path,
					Label: child.Name,
					Bytes: child.Size(e.useApparent),
					Meta:  child,
				})
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if e.cursor >= 0 && e.cursor < len(e.visible) {
		c := e.visible[e.cursor]
		return []DeleteTarget{{
			Path:  c.Path,
			Label: c.Name,
			Bytes: c.Size(e.useApparent),
			Meta:  c,
		}}
	}
	return nil
}

func (e *explorerModel) applyDelete(succeeded []DeleteTarget) {
	for _, t := range succeeded {
		if node, ok := t.Meta.(*scanner.Node); ok && node.Parent != nil {
			node.Parent.RemoveChild(node)
		}
		delete(e.selected, t.Path)
	}
	e.rebuildVisible()
}

func (e *explorerModel) currentCursorNode() *scanner.Node {
	if e.cursor >= 0 && e.cursor < len(e.visible) {
		return e.visible[e.cursor]
	}
	return nil
}

func (e *explorerModel) isTextInputFocused() bool {
	return e.filterActive
}

func (e *explorerModel) update(msg tea.KeyMsg, bodyHeight int, app *Model) tea.Cmd {
	if e.filterActive {
		switch msg.String() {
		case "esc":
			e.filterActive = false
			e.filterInput.Blur()
			e.filterInput.SetValue("")
			e.rebuildVisible()
			return nil
		case "enter":
			e.filterActive = false
			e.filterInput.Blur()
			e.rebuildVisible()
			return nil
		default:
			var cmd tea.Cmd
			e.filterInput, cmd = e.filterInput.Update(msg)
			e.cursor = 0
			e.scroll = 0
			e.rebuildVisible()
			return cmd
		}
	}

	switch msg.String() {
	case "j", "down":
		if e.cursor < len(e.visible)-1 {
			e.cursor++
		}
	case "k", "up":
		if e.cursor > 0 {
			e.cursor--
		}
	case "g":
		e.cursor = 0
		e.scroll = 0
	case "G":
		if len(e.visible) > 0 {
			e.cursor = len(e.visible) - 1
		}
	case "enter", "l", "right":
		if node := e.currentCursorNode(); node != nil && node.IsDir {
			e.current = node
			e.cursor = 0
			e.scroll = 0
			e.filterInput.SetValue("")
			e.rebuildVisible()
		}
	case "backspace", "h", "left":
		if e.current != nil && e.current.Parent != nil {
			prev := e.current
			e.current = e.current.Parent
			e.filterInput.SetValue("")
			e.rebuildVisible()
			for i, child := range e.visible {
				if child == prev {
					e.cursor = i
					break
				}
			}
		}
	case " ":
		if node := e.currentCursorNode(); node != nil {
			if e.selected[node.Path] {
				delete(e.selected, node.Path)
			} else {
				e.selected[node.Path] = true
			}
		}
	case "u":
		e.selected = make(map[string]bool)
	case "/":
		e.filterActive = true
		e.filterInput.Focus()
		return textinput.Blink
	case "s":
		e.sortField = (e.sortField + 1) % 4
		e.rebuildVisible()
	case "a":
		e.useApparent = !e.useApparent
		e.rebuildVisible()
	case "m":
		e.layoutMode = (e.layoutMode + 1) % 3
	case "o":
		if node := e.currentCursorNode(); node != nil {
			return revealInFinderCmd(node.Path)
		}
	case "d":
		targets := e.selectedTargets()
		if len(targets) > 0 {
			app.openDeleteModal(fsutil.ModeTrash, "explorer", "Move Items to Trash", "", targets)
		}
	case "D":
		targets := e.selectedTargets()
		if len(targets) > 0 {
			app.openDeleteModal(fsutil.ModePermanent, "explorer", "Delete Items Permanently", "Permanent delete removes files without using Trash.", targets)
		}
	case "r":
		return app.withVolumeRefresh(app.startExplorerScan())
	}

	e.clampScroll(maxInt(1, bodyHeight-4))
	return nil
}

func (e *explorerModel) clampScroll(listRows int) {
	if listRows < 1 {
		listRows = 1
	}
	if e.cursor < e.scroll {
		e.scroll = e.cursor
	}
	if e.cursor >= e.scroll+listRows {
		e.scroll = e.cursor - listRows + 1
	}
	if e.scroll < 0 {
		e.scroll = 0
	}
}

func (e *explorerModel) view(width, height int, spin spinner.Model) string {
	if e.scanning {
		msg := fmt.Sprintf(
			"%s Scanning %s\n\nFiles: %d   Dirs: %d   Size: %s\nPath: %s",
			spin.View(),
			appPathDisplay(e.root, e.current),
			e.progress.Files,
			e.progress.Dirs,
			format.FormatBytes(e.progress.Bytes),
			format.TruncateMiddle(e.progress.CurrentPath, maxInt(20, width-14)),
		)
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panelBorderStyle.Padding(1, 3).Render(msg))
	}

	if e.scanErr != "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, toastErrorStyle.Render("Scan failed: "+e.scanErr))
	}
	if e.current == nil {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, mutedStyle.Render("Press r to scan the directory."))
	}

	sizeModeLabel := "Allocated"
	if e.useApparent {
		sizeModeLabel = "Apparent"
	}
	headerRight := mutedStyle.Render(fmt.Sprintf(
		"Total: %s | Items: %d | Sort: %s | Size: %s | View: %s",
		format.FormatBytes(e.current.Size(e.useApparent)),
		len(e.visible),
		e.sortField.String(),
		sizeModeLabel,
		e.layoutMode.String(),
	))
	pathBudget := maxInt(8, width-lipgloss.Width(headerRight)-lipgloss.Width("Path: ")-2)
	headerLeft := titleStyle.Render("Path: ") + format.TruncateMiddle(e.current.Path, pathBudget)
	topLine := joinLeftRight(headerLeft, headerRight, width)

	filterLine := ""
	topLinesCount := 1
	if e.filterActive || strings.TrimSpace(e.filterInput.Value()) != "" {
		filterLine = "Filter: " + e.filterInput.View()
		topLinesCount = 2
	}

	contentHeight := height - topLinesCount
	if contentHeight < 5 {
		contentHeight = 5
	}

	showSplit := (e.layoutMode == layoutAuto && width >= 100)
	showTreemap := e.layoutMode == layoutTreemapOnly

	var body string
	if showTreemap {
		tmPanel := e.renderTreemapPane(width-2, contentHeight-2)
		body = activePanelBorderStyle.Width(width - 2).Height(contentHeight - 2).Render(tmPanel)
	} else if showSplit {
		leftOuterW := width * 54 / 100
		if leftOuterW < 46 {
			leftOuterW = 46
		}
		rightOuterW := width - leftOuterW
		if rightOuterW < 24 {
			rightOuterW = 24
			leftOuterW = width - rightOuterW
		}

		listContent := e.renderListPane(leftOuterW-2, contentHeight-2)
		tmContent := e.renderTreemapPane(rightOuterW-2, contentHeight-2)

		leftBox := activePanelBorderStyle.Width(leftOuterW - 2).Height(contentHeight - 2).Render(listContent)
		rightBox := panelBorderStyle.Width(rightOuterW - 2).Height(contentHeight - 2).Render(tmContent)
		body = lipgloss.JoinHorizontal(lipgloss.Top, leftBox, rightBox)
	} else {
		listContent := e.renderListPane(width-2, contentHeight-2)
		body = activePanelBorderStyle.Width(width - 2).Height(contentHeight - 2).Render(listContent)
	}

	if filterLine != "" {
		return topLine + "\n" + filterLine + "\n" + body
	}
	return topLine + "\n" + body
}

func (e *explorerModel) renderListPane(w, h int) string {
	if w < 10 || h < 2 {
		return ""
	}
	if len(e.visible) == 0 {
		return mutedStyle.Render("Directory is empty or no items match the filter.")
	}

	listRows := h - 1
	if listRows < 1 {
		listRows = 1
	}
	e.clampScroll(listRows)

	parentTotal := e.current.Size(e.useApparent)
	if parentTotal <= 0 {
		parentTotal = 1
	}

	barWidth := 10
	if w < 54 {
		barWidth = 6
	}
	sizeWidth := 10
	countWidth := 7
	showCount := w >= 62
	showBar := w >= 42

	fixed := 7 + sizeWidth // "[x] D " (6) + " " before size (1)
	if showBar {
		fixed += barWidth + 2
	}
	if showCount {
		fixed += countWidth + 1
	}
	nameWidth := w - fixed
	if nameWidth < 8 {
		nameWidth = 8
	}

	hdr := mutedStyle.Render(fmt.Sprintf("      %-*s %*s", nameWidth, "Name", sizeWidth, "Size"))
	if showBar {
		hdr += mutedStyle.Render(fmt.Sprintf("  %-*s", barWidth, "Share"))
	}
	if showCount {
		hdr += mutedStyle.Render(fmt.Sprintf(" %*s", countWidth, "Files"))
	}
	hdr = ansi.Truncate(hdr, w, "")

	lines := []string{hdr}
	end := e.scroll + listRows
	if end > len(e.visible) {
		end = len(e.visible)
	}

	for i := e.scroll; i < end; i++ {
		node := e.visible[i]
		isSel := i == e.cursor
		mark := RenderCheckedMark(e.selected[node.Path], isSel)
		kind := "F"
		if node.IsDir {
			kind = "D"
		}

		name := format.TruncateEnd(node.Name, nameWidth)
		namePad := padRightWidth(name, nameWidth)
		sz := node.Size(e.useApparent)
		sizeStr := format.FormatBytes(sz)

		var row string
		if isSel {
			core := fmt.Sprintf(" %s %s %*s", kind, namePad, sizeWidth, sizeStr)
			row = mark + selectedRowStyle.Render(core)
			if showBar {
				ratio := float64(sz) / float64(parentTotal)
				row += selectedRowStyle.Render("  ") + RenderBarWithSelection(ratio, barWidth, true)
			}
			if showCount {
				cnt := "-"
				if node.IsDir {
					cnt = fmt.Sprintf("%d", node.FileCount)
				}
				row += selectedRowStyle.Render(fmt.Sprintf(" %*s", countWidth, cnt))
			}
		} else {
			row = fmt.Sprintf("%s %s %s %*s", mark, kind, namePad, sizeWidth, sizeStr)
			if showBar {
				ratio := float64(sz) / float64(parentTotal)
				row += "  " + RenderBar(ratio, barWidth)
			}
			if showCount {
				cnt := "-"
				if node.IsDir {
					cnt = fmt.Sprintf("%d", node.FileCount)
				}
				row += fmt.Sprintf(" %*s", countWidth, cnt)
			}
		}
		lines = append(lines, RenderFullWidthRow(w, isSel, row))
	}

	return strings.Join(lines, "\n")
}

func (e *explorerModel) renderTreemapPane(w, h int) string {
	if w < 4 || h < 2 {
		return ""
	}
	items := make([]treemap.Item, 0, len(e.visible))
	for _, node := range e.visible {
		items = append(items, treemap.Item{
			ID:       node.Path,
			Label:    node.Name,
			Size:     node.Size(e.useApparent),
			IsDir:    node.IsDir,
			Category: fileCategory(node.Name, node.IsDir),
		})
	}
	tiles := treemap.Layout(items, w, h)
	selectedID := ""
	if cur := e.currentCursorNode(); cur != nil {
		selectedID = cur.Path
	}
	return RenderTreemap(tiles, w, h, selectedID)
}

func fileCategory(name string, isDir bool) string {
	if isDir {
		return "dir"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".zip", ".tar", ".gz", ".xz", ".bz2", ".dmg", ".iso", ".pkg", ".7z", ".rar":
		return "archive"
	case ".mp4", ".mov", ".mkv", ".avi", ".mp3", ".wav", ".flac", ".png", ".jpg", ".jpeg", ".heic":
		return "media"
	case ".go", ".rs", ".ts", ".tsx", ".js", ".py", ".swift", ".c", ".cpp", ".h", ".java":
		return "code"
	default:
		return "other"
	}
}

func appPathDisplay(root, cur *scanner.Node) string {
	if cur != nil {
		return format.SanitizeDisplay(cur.Path)
	}
	if root != nil {
		return format.SanitizeDisplay(root.Path)
	}
	return "directory"
}
