package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/treemap"
)

var (
	colorPrimary = lipgloss.AdaptiveColor{Light: "#0369A1", Dark: "#38BDF8"}
	colorAccent  = lipgloss.AdaptiveColor{Light: "#0F766E", Dark: "#2DD4BF"}
	colorMuted   = lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#94A3B8"}
	colorBorder  = lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#334155"}
	colorSurface = lipgloss.AdaptiveColor{Light: "#F1F5F9", Dark: "#1E293B"}
	colorText    = lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#F8FAFC"}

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
				Background(colorSurface).
				Foreground(colorPrimary)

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

// RenderBar draws a horizontal proportional bar with fixed width.
func RenderBar(ratio float64, width int) string {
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

	return fillStyle.Render(strings.Repeat("█", filled)) +
		barEmptyStyle.Render(strings.Repeat("░", empty))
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
	ch    rune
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
			row[x] = treemapCell{ch: ' ', style: defaultStyle}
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
				run.WriteRune(grid[y][x].ch)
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
		tl, tr, bl, br, hz, vt := '┌', '┐', '└', '┘', '─', '│'
		if selected {
			tl, tr, bl, br, hz, vt = '┏', '┓', '┗', '┛', '━', '┃'
		}
		grid[y0][x0] = treemapCell{ch: tl, style: borderStyle}
		grid[y0][x1] = treemapCell{ch: tr, style: borderStyle}
		grid[y1][x0] = treemapCell{ch: bl, style: borderStyle}
		grid[y1][x1] = treemapCell{ch: br, style: borderStyle}
		for x := x0 + 1; x < x1; x++ {
			grid[y0][x] = treemapCell{ch: hz, style: borderStyle}
			grid[y1][x] = treemapCell{ch: hz, style: borderStyle}
		}
		for y := y0 + 1; y < y1; y++ {
			grid[y][x0] = treemapCell{ch: vt, style: borderStyle}
			grid[y][x1] = treemapCell{ch: vt, style: borderStyle}
			for x := x0 + 1; x < x1; x++ {
				grid[y][x] = treemapCell{ch: ' ', style: textStyle}
			}
		}

		innerW := tile.W - 2
		sizeStr := format.FormatBytes(tile.Item.Size)
		if tile.H >= 4 {
			writeGridText(grid, x0+1, y0+1, innerW, format.TruncateEnd(tile.Item.Label, innerW), textStyle)
			writeGridText(grid, x0+1, y0+2, innerW, format.TruncateEnd(sizeStr, innerW), textStyle)
		} else {
			combined := tile.Item.Label + " (" + sizeStr + ")"
			if innerW < runewidth.StringWidth(sizeStr)+4 {
				combined = tile.Item.Label
			}
			writeGridText(grid, x0+1, y0+1, innerW, format.TruncateEnd(combined, innerW), textStyle)
		}
		return
	}

	fillChar := '▒'
	if selected {
		fillChar = '█'
	}
	fillStyle := lipgloss.NewStyle().Foreground(color)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			grid[y][x] = treemapCell{ch: fillChar, style: fillStyle}
		}
	}
	if tile.W >= 4 && tile.H >= 1 {
		writeGridText(grid, x0, y0, tile.W, format.TruncateEnd(tile.Item.Label, tile.W), textStyle)
	}
}

func writeGridText(grid [][]treemapCell, startX, y, maxW int, s string, style lipgloss.Style) {
	col := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if rw <= 0 {
			continue
		}
		if col+rw > maxW {
			break
		}
		grid[y][startX+col] = treemapCell{ch: r, style: style}
		if rw == 2 && startX+col+1 < len(grid[y]) {
			grid[y][startX+col+1] = treemapCell{skip: true, style: style}
		}
		col += rw
	}
}

func stylesEqual(a, b lipgloss.Style) bool {
	return fmt.Sprintf("%v|%v|%v", a.GetForeground(), a.GetBackground(), a.GetBold()) ==
		fmt.Sprintf("%v|%v|%v", b.GetForeground(), b.GetBackground(), b.GetBold())
}
