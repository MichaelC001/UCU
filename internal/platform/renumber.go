package platform

import "fmt"

// renumbered tells which of the elements just read are ones the last read listed under
// another id, as new id → old. Some programs give an element a new identity at every read:
// the rows of a .NET list did, so whatever was done in its window, 20 elements had changed,
// and three clicks on Save that saved nothing were "confirmed" (Windows, 2026-12-12). An
// element first seen now, with an id above last, is the one that went with the same role,
// name and value from the same place.
func renumbered(before, now []Node, last int) map[int]int {
	type looks struct {
		role, sub, label, value string
		x, y, w, h              int
	}
	looksOf := func(n Node) looks {
		return looks{n.Role, n.Sub, n.Label, fmt.Sprint(n.Value), int(n.X), int(n.Y), int(n.W), int(n.H)}
	}
	listed := make(map[int]bool, len(now))
	for _, n := range now {
		listed[n.ID] = true
	}
	gone := map[looks][]int{}
	for _, n := range before {
		if !listed[n.ID] {
			gone[looksOf(n)] = append(gone[looksOf(n)], n.ID)
		}
	}
	same := map[int]int{}
	for _, n := range now {
		if n.ID <= last {
			continue
		}
		l := looksOf(n)
		if old := gone[l]; len(old) > 0 {
			same[n.ID], gone[l] = old[0], old[1:]
		}
	}
	return same
}
