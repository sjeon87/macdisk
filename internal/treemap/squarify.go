package treemap

import (
	"fmt"
	"math"
	"sort"
)

const charAspect = 2.0

// Item describes one input entry for treemap layout.
type Item struct {
	ID       string
	Label    string
	Size     int64
	IsDir    bool
	Category string
}

// Tile describes one placed rectangle in terminal cell coordinates.
type Tile struct {
	X          int
	Y          int
	W          int
	H          int
	Item       Item
	IsOther    bool
	OtherCount int
}

// Layout computes non-overlapping integer rectangles inside width by height.
func Layout(items []Item, width, height int) []Tile {
	if width <= 0 || height <= 0 {
		return nil
	}

	filtered := make([]Item, 0, len(items))
	var total int64
	for _, it := range items {
		if it.Size > 0 {
			filtered = append(filtered, it)
			total += it.Size
		}
	}
	if len(filtered) == 0 || total <= 0 {
		return nil
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Size != filtered[j].Size {
			return filtered[i].Size > filtered[j].Size
		}
		return filtered[i].Label < filtered[j].Label
	})

	var tiles []Tile
	rx, ry, rw, rh := 0, 0, width, height
	rem := filtered
	remTotal := total

	for len(rem) > 0 && rw >= 1 && rh >= 1 {
		if len(rem) == 1 {
			tiles = append(tiles, Tile{
				X:    rx,
				Y:    ry,
				W:    rw,
				H:    rh,
				Item: rem[0],
			})
			break
		}

		if rw < 4 || rh < 2 {
			tiles = append(tiles, makeOtherTile(rx, ry, rw, rh, rem, remTotal))
			break
		}

		visW := float64(rw)
		visH := float64(rh) * charAspect
		vertical := visW >= visH

		stripLenVis := visH
		stripAxisCells := rh
		perpAxisCells := rw
		if !vertical {
			stripLenVis = visW
			stripAxisCells = rw
			perpAxisCells = rh
		}

		visArea := visW * visH
		areaFactor := visArea / float64(remTotal)

		rowEnd := 1
		rowSum := rem[0].Size
		bestWorst := worstRatio(rem[:1], rowSum, stripLenVis, areaFactor)

		for rowEnd < len(rem) && rowEnd < stripAxisCells {
			candEnd := rowEnd + 1
			candSum := rowSum + rem[rowEnd].Size
			candWorst := worstRatio(rem[:candEnd], candSum, stripLenVis, areaFactor)
			if candWorst > bestWorst {
				break
			}
			rowEnd = candEnd
			rowSum = candSum
			bestWorst = candWorst
		}

		if rowEnd == len(rem) && perpAxisCells >= 1 {
			// Fit all remaining items cleanly in this final strip.
			tiles = append(tiles, sliceStrip(rx, ry, rw, rh, vertical, rem, rowSum)...)
			break
		}

		share := float64(rowSum) / float64(remTotal)
		stripThick := int(math.Round(float64(perpAxisCells) * share))
		if stripThick < 1 {
			stripThick = 1
		}
		if perpAxisCells-stripThick < 1 {
			if perpAxisCells >= 2 {
				stripThick = perpAxisCells - 1
			} else {
				tiles = append(tiles, makeOtherTile(rx, ry, rw, rh, rem, remTotal))
				break
			}
		}

		if vertical {
			tiles = append(tiles, sliceStrip(rx, ry, stripThick, rh, true, rem[:rowEnd], rowSum)...)
			rx += stripThick
			rw -= stripThick
		} else {
			tiles = append(tiles, sliceStrip(rx, ry, rw, stripThick, false, rem[:rowEnd], rowSum)...)
			ry += stripThick
			rh -= stripThick
		}

		rem = rem[rowEnd:]
		remTotal -= rowSum
	}

	return tiles
}

func worstRatio(row []Item, rowSum int64, stripLenVis, areaFactor float64) float64 {
	if len(row) == 0 || rowSum <= 0 || stripLenVis <= 0 || areaFactor <= 0 {
		return math.Inf(1)
	}
	rowArea := float64(rowSum) * areaFactor
	thick := rowArea / stripLenVis
	if thick <= 0 {
		return math.Inf(1)
	}

	worst := 0.0
	for _, it := range row {
		itemArea := float64(it.Size) * areaFactor
		length := itemArea / thick
		if length <= 0 {
			return math.Inf(1)
		}
		ratio := thick / length
		if length > thick {
			ratio = length / thick
		}
		if ratio > worst {
			worst = ratio
		}
	}
	return worst
}

func sliceStrip(rx, ry, rw, rh int, vertical bool, row []Item, rowSum int64) []Tile {
	tiles := make([]Tile, 0, len(row))
	k := len(row)
	if k == 0 {
		return tiles
	}

	if vertical {
		curY := ry
		remRows := rh
		remSize := rowSum
		for i, it := range row {
			var h int
			if i == k-1 {
				h = remRows
			} else {
				ideal := int(math.Round(float64(remRows) * float64(it.Size) / float64(remSize)))
				maxAllowed := remRows - (k - 1 - i)
				h = clampInt(ideal, 1, maxAllowed)
			}
			tiles = append(tiles, Tile{
				X:    rx,
				Y:    curY,
				W:    rw,
				H:    h,
				Item: it,
			})
			curY += h
			remRows -= h
			remSize -= it.Size
		}
		return tiles
	}

	curX := rx
	remCols := rw
	remSize := rowSum
	for i, it := range row {
		var w int
		if i == k-1 {
			w = remCols
		} else {
			ideal := int(math.Round(float64(remCols) * float64(it.Size) / float64(remSize)))
			maxAllowed := remCols - (k - 1 - i)
			w = clampInt(ideal, 1, maxAllowed)
		}
		tiles = append(tiles, Tile{
			X:    curX,
			Y:    ry,
			W:    w,
			H:    rh,
			Item: it,
		})
		curX += w
		remCols -= w
		remSize -= it.Size
	}
	return tiles
}

func makeOtherTile(rx, ry, rw, rh int, rem []Item, remTotal int64) Tile {
	return Tile{
		X:          rx,
		Y:          ry,
		W:          rw,
		H:          rh,
		IsOther:    true,
		OtherCount: len(rem),
		Item: Item{
			ID:       "__other__",
			Label:    fmt.Sprintf("Other (%d items)", len(rem)),
			Size:     remTotal,
			Category: "other",
		},
	}
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
