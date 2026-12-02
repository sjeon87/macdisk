package devtools

import (
	"fmt"
	"strings"

	"github.com/jeon/macdisk/internal/caches"
)

// Selection chooses commands from a resolved catalog. The result is the union of all set fields.
type Selection struct {
	IDs []string
	// Safe selects every installed command with safety "safe".
	Safe bool
	// Optimize selects every installed safe command of kind "optimize".
	Optimize bool
	// All selects every installed command.
	All bool
}

// Empty reports whether the selection chooses nothing.
func (s Selection) Empty() bool {
	return len(s.IDs) == 0 && !s.Safe && !s.Optimize && !s.All
}

// Select returns the chosen commands in catalog order.
// Select returns an error for an unknown ID or for an ID whose tool is not installed.
func Select(statuses []Status, sel Selection) ([]Status, error) {
	byID := make(map[string]Status, len(statuses))
	for _, st := range statuses {
		byID[st.ID] = st
	}
	want := make(map[string]bool)
	for _, raw := range sel.IDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		st, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("unknown dev tool command ID %q", id)
		}
		if !st.Installed {
			return nil, fmt.Errorf("command %q needs %s, which is not installed", id, missingName(st))
		}
		want[id] = true
	}

	var out []Status
	for _, st := range statuses {
		chosen := want[st.ID]
		if st.Installed {
			if sel.All {
				chosen = true
			}
			if sel.Safe && st.Safety == caches.SafetySafe {
				chosen = true
			}
			if sel.Optimize && st.Safety == caches.SafetySafe && st.Kind == KindOptimize {
				chosen = true
			}
		}
		if chosen {
			out = append(out, st)
		}
	}
	return out, nil
}

// ForCacheTarget returns the indexes of the commands that link to the cache target ID.
func ForCacheTarget(statuses []Status, targetID string) []int {
	var idx []int
	for i, st := range statuses {
		for _, id := range st.CacheTargetIDs {
			if id == targetID {
				idx = append(idx, i)
				break
			}
		}
	}
	return idx
}
