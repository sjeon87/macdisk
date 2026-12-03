package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/jeon/macdisk/internal/agents"
	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/projects"
	"github.com/jeon/macdisk/internal/treemap"
)

var (
	colorPrimary    = lipgloss.AdaptiveColor{Light: "#0369A1", Dark: "#38BDF8"}
	colorAccent     = lipgloss.AdaptiveColor{Light: "#0F766E", Dark: "#2DD4BF"}
	colorMuted      = lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#94A3B8"}
	colorBorder     = lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#334155"}
	colorSurface    = lipgloss.AdaptiveColor{Light: "#F1F5F9", Dark: "#1E293B"}
	colorText       = lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#F8FAFC"}
	colorSelectedBg = lipgloss.AdaptiveColor{Light: "#DBEAFE", Dark: "#1E3A5F"}
	colorSelectedFg = lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#F8FAFC"}

	colorSafe    = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#4ADE80"}
	colorCaution = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}
	colorDanger  = lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"}

	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary)

	mutedStyle = lipgloss.NewStyle().
			Foreground(colorMuted)

	normalTextStyle = lipgloss.NewStyle().
			Foreground(colorText)

	selectedRowStyle = lipgloss.NewStyle().
				Bold(true).
				Background(colorSelectedBg).
				Foreground(colorSelectedFg)

	checkedMarkStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorSafe)

	activeTabStyle = lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1).
			Background(colorPrimary).
			Foreground(lipgloss.Color("#0B1120"))

	inactiveTabStyle = lipgloss.NewStyle().
				Padding(0, 1).
				Foreground(colorMuted)

	panelBorderStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorBorder)

	activePanelBorderStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorPrimary)

	footerBarStyle = lipgloss.NewStyle().
			Foreground(colorMuted)

	toastSuccessStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorSafe)

	toastErrorStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorDanger)

	barFilledStyle = lipgloss.NewStyle().
			Foreground(colorPrimary)

	barEmptyStyle = lipgloss.NewStyle().
			Foreground(colorBorder)

	barWarnStyle = lipgloss.NewStyle().
			Foreground(colorCaution)

	barDangerStyle = lipgloss.NewStyle().
			Foreground(colorDanger)

	badgeSafeStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorSafe)

	badgeCautionStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorCaution)

	badgeTrashStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorDanger)
)

var treemapPalette = []lipgloss.Color{
	lipgloss.Color("#0EA5E9"),
	lipgloss.Color("#14B8A6"),
	lipgloss.Color("#22C55E"),
	lipgloss.Color("#EAB308"),
	lipgloss.Color("#F97316"),
	lipgloss.Color("#EC4899"),
	lipgloss.Color("#8B5CF6"),
	lipgloss.Color("#6366F1"),
}

// RenderSafetyBadge returns a colored status tag for a cache safety level.
func RenderSafetyBadge(level caches.SafetyLevel) string {
	switch level {
	case caches.SafetySafe:
		return badgeSafeStyle.Render("[SAFE]   ")
	case caches.SafetyCaution:
		return badgeCautionStyle.Render("[CAUTION]")
	case caches.SafetyTrash:
		return badgeTrashStyle.Render("[TRASH]  ")
	default:
		return mutedStyle.Render("[OTHER]  ")
	}
}

// RenderSafetyBadgeSelected returns a colored status tag with the selected row background.
func RenderSafetyBadgeSelected(level caches.SafetyLevel) string {
	switch level {
	case caches.SafetySafe:
		return badgeSafeStyle.Background(colorSelectedBg).Render("[SAFE]   ")
	case caches.SafetyCaution:
		return badgeCautionStyle.Background(colorSelectedBg).Render("[CAUTION]")
	case caches.SafetyTrash:
		return badgeTrashStyle.Background(colorSelectedBg).Render("[TRASH]  ")
	default:
		return mutedStyle.Bold(true).Background(colorSelectedBg).Render("[OTHER]  ")
	}
}

// RenderAgentSafetyBadge renders an agent item safety badge with optional selection background.
func RenderAgentSafetyBadge(level agents.SafetyLevel, selected bool) string {
	switch level {
	case agents.SafetySafe:
		st := badgeSafeStyle
		if selected {
			st = st.Background(colorSelectedBg)
		}
		return st.Render("[SAFE]   ")
	case agents.SafetyCaution:
		st := badgeCautionStyle
		if selected {
			st = st.Background(colorSelectedBg)
		}
		return st.Render("[CAUTION]")
	case agents.SafetyActive:
		st := badgeTrashStyle
		if selected {
			st = st.Background(colorSelectedBg)
		}
		return st.Render("[ACTIVE] ")
	default:
		st := mutedStyle
		if selected {
			st = st.Bold(true).Background(colorSelectedBg)
		}
		return st.Render("[OTHER]  ")
	}
}

// RenderProjectSafetyBadge renders a project artifact safety badge with optional selection background.
func RenderProjectSafetyBadge(level projects.SafetyLevel, selected bool) string {
	switch level {
	case projects.SafetySafe:
		st := badgeSafeStyle
		if selected {
			st = st.Background(colorSelectedBg)
		}
		return st.Render("[SAFE]   ")
	case projects.SafetyCaution:
		st := badgeCautionStyle
		if selected {
			st = st.Background(colorSelectedBg)
		}
		return st.Render("[CAUTION]")
	case projects.SafetyActive:
		st := badgeTrashStyle
		if selected {
			st = st.Background(colorSelectedBg)
		}
		return st.Render("[ACTIVE] ")
	case projects.SafetyProtected:
		st := badgeTrashStyle
		if selected {
			st = st.Background(colorSelectedBg)
		}
		return st.Render("[PROTECT]")
	default:
		st := mutedStyle
		if selected {
			st = st.Bold(true).Background(colorSelectedBg)
		}
		return st.Render("[OTHER]  ")
	}
}

// RenderCheckedMark renders a checkbox token with optional selection background.
func RenderCheckedMark(checked, selected bool) string {
	if selected {
		if checked {
			return checkedMarkStyle.Background(colorSelectedBg).Render("[x]")
		}
		return selectedRowStyle.Render("[ ]")
	}
	if checked {
		return checkedMarkStyle.Render("[x]")
	}
	return "[ ]"
}

// RenderFullWidthRow clamps content to width and pads selected rows with the selection background.
func RenderFullWidthRow(width int, selected bool, content string) string {
	if width <= 0 {
		return ""
	}
	clamped := ansi.Truncate(content, width, "")
	if !selected {
		return clamped
	}
	pad := width - lipgloss.Width(clamped)
	if pad > 0 {
		return clamped + selectedRowStyle.Render(strings.Repeat(" ", pad))
	}
	return clamped
}

// RenderBar draws a horizontal proportional bar with fixed width.
func RenderBar(ratio float64, width int) string {
	return RenderBarWithSelection(ratio, width, false)
}

// RenderBarWithSelection draws a proportional bar with optional selected row background.
func RenderBarWithSelection(ratio float64, width int, selected bool) string {
	if width <= 0 {
		return ""
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio * float64(width))
	if ratio > 0 && filled == 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	empty := width - filled

	fillStyle := barFilledStyle
	if ratio >= 0.90 {
		fillStyle = barDangerStyle
	} else if ratio >= 0.75 {
		fillStyle = barWarnStyle
	}
	emptyStyle := barEmptyStyle
	if selected {
		fillStyle = fillStyle.Background(colorSelectedBg)
		emptyStyle = emptyStyle.Background(colorSelectedBg)
	}

	return fillStyle.Render(strings.Repeat("█", filled)) +
		emptyStyle.Render(strings.Repeat("░", empty))
}

// TileColor selects a consistent terminal color for a treemap item.
func TileColor(item treemap.Item, isOther bool) lipgloss.Color {
	if isOther {
		return lipgloss.Color("#64748B")
	}
	if item.IsDir {
		sum := 0
		for _, r := range item.Label {
			sum += int(r)
		}
		return treemapPalette[sum%len(treemapPalette)]
	}
	switch item.Category {
	case "archive":
		return lipgloss.Color("#F97316")
	case "media":
		return lipgloss.Color("#EC4899")
	case "code":
		return lipgloss.Color("#14B8A6")
	default:
		return lipgloss.Color("#38BDF8")
	}
}

type treemapCell struct {
	str   string
	skip  bool
	style lipgloss.Style
}

// RenderTreemap renders non-overlapping treemap tiles in width by height cells.
func RenderTreemap(tiles []treemap.Tile, width, height int, selectedID string) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if len(tiles) == 0 {
		msg := mutedStyle.Render("No items with allocated bytes.")
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, msg)
	}

	grid := make([][]treemapCell, height)
	defaultStyle := lipgloss.NewStyle()
	for y := 0; y < height; y++ {
		row := make([]treemapCell, width)
		for x := 0; x < width; x++ {
			row[x] = treemapCell{str: " ", style: defaultStyle}
		}
		grid[y] = row
	}

	for _, tile := range tiles {
		drawTile(grid, width, height, tile, tile.Item.ID != "" && tile.Item.ID == selectedID)
	}

	lines := make([]string, height)
	for y := 0; y < height; y++ {
		var b strings.Builder
		x := 0
		for x < width {
			if grid[y][x].skip {
				x++
				continue
			}
			curStyle := grid[y][x].style
			var run strings.Builder
			for x < width {
				if grid[y][x].skip {
					x++
					continue
				}
				if !stylesEqual(grid[y][x].style, curStyle) {
					break
				}
				run.WriteString(grid[y][x].str)
				x++
			}
			b.WriteString(curStyle.Render(run.String()))
		}
		lines[y] = b.String()
	}

	return strings.Join(lines, "\n")
}

func drawTile(grid [][]treemapCell, maxW, maxH int, tile treemap.Tile, selected bool) {
	color := TileColor(tile.Item, tile.IsOther)
	borderStyle := lipgloss.NewStyle().Foreground(color)
	textStyle := lipgloss.NewStyle().Foreground(colorText)
	if selected {
		borderStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#F8FAFC"))
		textStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#F8FAFC")).Background(color)
	}

	x0, y0 := tile.X, tile.Y
	x1 := x0 + tile.W - 1
	y1 := y0 + tile.H - 1
	if x0 < 0 || y0 < 0 || x1 >= maxW || y1 >= maxH {
		return
	}

	if tile.W >= 3 && tile.H >= 3 {
		tl, tr, bl, br, hz, vt := "┌", "┐", "└", "┘", "─", "│"
		if selected {
			tl, tr, bl, br, hz, vt = "┏", "┓", "┗", "┛", "━", "┃"
		}
		grid[y0][x0] = treemapCell{str: tl, style: borderStyle}
		grid[y0][x1] = treemapCell{str: tr, style: borderStyle}
		grid[y1][x0] = treemapCell{str: bl, style: borderStyle}
		grid[y1][x1] = treemapCell{str: br, style: borderStyle}
		for x := x0 + 1; x < x1; x++ {
			grid[y0][x] = treemapCell{str: hz, style: borderStyle}
			grid[y1][x] = treemapCell{str: hz, style: borderStyle}
		}
		for y := y0 + 1; y < y1; y++ {
			grid[y][x0] = treemapCell{str: vt, style: borderStyle}
			grid[y][x1] = treemapCell{str: vt, style: borderStyle}
			for x := x0 + 1; x < x1; x++ {
				grid[y][x] = treemapCell{str: " ", style: textStyle}
			}
		}

		innerW := tile.W - 2
		sizeStr := format.FormatBytes(tile.Item.Size)
		if tile.H >= 4 {
			writeGridText(grid, x0+1, y0+1, innerW, format.TruncateEnd(tile.Item.Label, innerW), textStyle)
			writeGridText(grid, x0+1, y0+2, innerW, format.TruncateEnd(sizeStr, innerW), textStyle)
		} else {
			combined := format.SanitizeDisplay(tile.Item.Label) + " (" + sizeStr + ")"
			if innerW < format.DisplayWidth(sizeStr)+4 {
				combined = tile.Item.Label
			}
			writeGridText(grid, x0+1, y0+1, innerW, format.TruncateEnd(combined, innerW), textStyle)
		}
		return
	}

	fillStr := "▒"
	if selected {
		fillStr = "█"
	}
	fillStyle := lipgloss.NewStyle().Foreground(color)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			grid[y][x] = treemapCell{str: fillStr, style: fillStyle}
		}
	}
	if tile.W >= 4 && tile.H >= 1 {
		writeGridText(grid, x0, y0, tile.W, format.TruncateEnd(tile.Item.Label, tile.W), textStyle)
	}
}

func writeGridText(grid [][]treemapCell, startX, y, maxW int, s string, style lipgloss.Style) {
	col := 0
	gr := uniseg.NewGraphemes(format.SanitizeDisplay(s))
	for gr.Next() {
		gw := gr.Width()
		if gw <= 0 {
			continue
		}
		if col+gw > maxW {
			break
		}
		grid[y][startX+col] = treemapCell{str: gr.Str(), style: style}
		for k := 1; k < gw && startX+col+k < len(grid[y]); k++ {
			grid[y][startX+col+k] = treemapCell{skip: true, style: style}
		}
		col += gw
	}
}

func stylesEqual(a, b lipgloss.Style) bool {
	return fmt.Sprintf("%v|%v|%v", a.GetForeground(), a.GetBackground(), a.GetBold()) ==
		fmt.Sprintf("%v|%v|%v", b.GetForeground(), b.GetBackground(), b.GetBold())
}
