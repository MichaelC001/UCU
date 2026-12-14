package platform

import "testing"

// The rows of a Windows Forms grid are told from rows an app has put in groups: taken for
// cells, those would be missing to a program that goes through the rows.
func TestGridParts(t *testing.T) {
	grid := []Node{
		{ID: 1, Role: "AXTable", Label: "Prices"},
		{ID: 2, Role: "AXGroup", Label: "首行", Depth: 1},
		{ID: 3, Role: "AXGroup", Label: "Article", Depth: 2},
		{ID: 4, Role: "AXGroup", Label: "行 0", Depth: 1},
		{ID: 5, Role: "AXGroup", Label: "行 0", Depth: 2, Y: 20},
		{ID: 6, Role: "AXRow", Label: "Article 行 0", Value: "Salt", Depth: 2, Y: 20},
		{ID: 7, Role: "AXRow", Label: "Price 行 0", Value: "3", Depth: 2, Y: 20},
	}
	got := gridParts(grid)
	if len(got) != 3 || got[4] != "AXRow" || got[6] != "AXCell" || got[7] != "AXCell" {
		t.Errorf("a grid: %v", got)
	}
	grouped := []Node{
		{ID: 1, Role: "AXTable"},
		{ID: 2, Role: "AXGroup", Label: "Fruit", Depth: 1},
		{ID: 3, Role: "AXRow", Depth: 2, Y: 20}, {ID: 4, Role: "AXCell", Label: "Plum", Depth: 3, Y: 20},
		{ID: 5, Role: "AXGroup", Label: "Nuts", Depth: 1},
		{ID: 6, Role: "AXRow", Label: "Almond", Depth: 2, Y: 40}, {ID: 7, Role: "AXRow", Label: "Pecan", Depth: 2, Y: 60},
	}
	if got := gridParts(grouped); len(got) != 0 {
		t.Errorf("rows in groups: %v", got)
	}
}
