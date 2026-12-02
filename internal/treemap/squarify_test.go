package treemap

import (
	"fmt"
	"strings"
	"testing"
)

func verifyTiles(t *testing.T, tiles []Tile, width, height int) {
	t.Helper()
	grid := make([][]int, height)
	for y := range grid {
		grid[y] = make([]int, width)
	}

	for idx, tile := range tiles {
		if tile.W < 1 || tile.H < 1 {
			t.Fatalf("tile %d has invalid size %dx%d", idx, tile.W, tile.H)
		}
		if tile.X < 0 || tile.Y < 0 || tile.X+tile.W > width || tile.Y+tile.H > height {
			t.Fatalf("tile %d out of bounds (%d,%d %dx%d) in %dx%d", idx, tile.X, tile.Y, tile.W, tile.H, width, height)
		}
		for y := tile.Y; y < tile.Y+tile.H; y++ {
			for x := tile.X; x < tile.X+tile.W; x++ {
				if grid[y][x] != 0 {
					t.Fatalf("overlap at (%d,%d) between tile %d and tile %d", x, y, grid[y][x]-1, idx)
				}
				grid[y][x] = idx + 1
			}
		}
	}
}

func TestLayoutEmptyAndZeroSizes(t *testing.T) {
	if got := Layout(nil, 40, 20); len(got) != 0 {
		t.Fatalf("expected empty layout for nil items, got %d", len(got))
	}
	if got := Layout([]Item{{ID: "a", Label: "a", Size: 0}}, 40, 20); len(got) != 0 {
		t.Fatalf("expected empty layout for zero-size item, got %d", len(got))
	}
	if got := Layout([]Item{{ID: "a", Label: "a", Size: 100}}, 0, 20); len(got) != 0 {
		t.Fatalf("expected empty layout for zero width, got %d", len(got))
	}
}

func TestLayoutSingleItem(t *testing.T) {
	tiles := Layout([]Item{{ID: "a", Label: "big", Size: 500}}, 40, 12)
	if len(tiles) != 1 {
		t.Fatalf("len(tiles) = %d, want 1", len(tiles))
	}
	verifyTiles(t, tiles, 40, 12)
	if tiles[0].X != 0 || tiles[0].Y != 0 || tiles[0].W != 40 || tiles[0].H != 12 {
		t.Fatalf("unexpected single tile rect: %+v", tiles[0])
	}
}

func TestLayoutHundredItemsAndSmallBox(t *testing.T) {
	items := make([]Item, 100)
	for i := 0; i < 100; i++ {
		items[i] = Item{
			ID:    fmt.Sprintf("id-%d", i),
			Label: fmt.Sprintf("item-%d", i),
			Size:  int64((100 - i) * 1024),
			IsDir: i%2 == 0,
		}
	}

	large := Layout(items, 80, 24)
	if len(large) == 0 {
		t.Fatal("large layout returned empty")
	}
	verifyTiles(t, large, 80, 24)

	small := Layout(items, 10, 4)
	if len(small) == 0 {
		t.Fatal("small layout returned empty")
	}
	verifyTiles(t, small, 10, 4)

	hasOther := false
	for _, tile := range small {
		if tile.IsOther && strings.HasPrefix(tile.Item.Label, "Other (") {
			hasOther = true
		}
	}
	if !hasOther {
		t.Fatalf("expected Other aggregation tile in 10x4 layout with 100 items")
	}
}
