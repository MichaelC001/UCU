package platform

import (
	"maps"
	"testing"
)

// A .NET list whose rows have a new identity at every read: a click on Save that did
// nothing was reported as confirmed, with 20 elements changed (2026-12-12).
func TestRenumberedRowsAreTheSame(t *testing.T) {
	row := func(id int, label string, y float64) Node {
		return Node{ID: id, Role: "AXRow", Label: label, X: 10, Y: y, W: 200, H: 20}
	}
	save := Node{ID: 5, Role: "AXButton", Label: "Save", X: 10, Y: 300, W: 80, H: 30}
	before := []Node{save, row(8, "Pens", 40), row(9, "Pens", 60), row(10, "Glue", 80)}

	again := []Node{save, row(11, "Pens", 40), row(12, "Pens", 60), row(13, "Glue", 80)}
	if got, want := renumbered(before, again, 10), map[int]int{11: 8, 12: 9, 13: 10}; !maps.Equal(got, want) {
		t.Errorf("the same rows read again: %v, want %v", got, want)
	}
	saved := append(again, row(14, "Tape", 100))
	if got := renumbered(before, saved, 10); got[14] != 0 || len(got) != 3 {
		t.Errorf("with a row added: %v", got)
	}
	// A row that kept its identity is not a new one, whatever it looks like.
	if got := renumbered(before, []Node{save, row(8, "Glue", 80)}, 10); len(got) != 0 {
		t.Errorf("a row that moved: %v", got)
	}
}
