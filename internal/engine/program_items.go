package engine

import (
	"slices"
	"strings"

	"ucu/internal/platform"
)

// Rows on Windows. A list's items have a role of their own there (platform.ItemRole), the
// cells of a table may have that of a row, the items of a tree hold those below them, and a
// cell is often named after its column, with what it shows as its value.

// How the system's apps show rows and take text; variables for tests.
var (
	itemRole    = platform.ItemRole
	writesWhole = platform.WritesWhole
	inViewOnly  = platform.InViewOnly
)

// itemOwners tells of every element the row it is in, by index, -1 for none; a row is its
// own.
func itemOwners(nodes []platform.Node) []int {
	owner := make([]int, len(nodes))
	var above []int // what the element is in, outermost first
	for i, n := range nodes {
		for len(above) > 0 && nodes[above[len(above)-1]].Depth >= n.Depth {
			above = above[:len(above)-1]
		}
		row, list := -1, -1
		for _, j := range above {
			if listRoles[nodes[j].Role] {
				list = j
			}
		}
		if len(above) > 0 {
			row = owner[above[len(above)-1]]
		}
		owner[i] = row
		switch {
		case n.Role == "AXRow" || n.Role == itemRole:
			if row < 0 || list > row || list >= 0 && nodes[list].Role == "AXOutline" {
				owner[i] = i
			}
		}
		above = append(above, i)
	}
	return owner
}

// itemCells gives the texts of each row, by its id.
func itemCells(nodes []platform.Node) map[int][]string {
	owner := itemOwners(nodes)
	cells := map[int][]string{}
	for i, n := range nodes {
		if owner[i] != i {
			continue
		}
		var texts []string
		depth, last := 0, ""
		numbered := false // "Price Row 0" in "Row 0": a name the grid made up
		for j := i + 1; j < len(nodes) && nodes[j].Depth > n.Depth; j++ {
			c := nodes[j]
			if owner[j] != i || c.Role == "AXImage" {
				continue
			}
			if n.Label != "" && c.Role == "AXCell" && c.Value != nil && strings.HasSuffix(c.Label, " "+n.Label) {
				if !numbered { // what stands before the first cell is the row's header
					numbered, texts = true, nil
				}
			}
			text, shows := cellText(c)
			if !shows || len(texts) > 0 && c.Depth > depth && text == last { // the text in a cell of that name
				continue
			}
			texts, depth, last = append(texts, text), c.Depth, text
		}
		if !numbered {
			texts = withName(shownName(n), texts)
		}
		cells[n.ID] = texts
	}
	return cells
}

// cellText is what a cell shows; shows is false for one that has nothing to show.
func cellText(n platform.Node) (text string, shows bool) {
	if secret(&n) {
		return n.Label, n.Label != ""
	}
	if v, ok := n.Value.(string); ok && !stateRoles[n.Role] && (v != "" || n.Role == "AXTextField" || n.Label != "" && !n.Web) {
		return rawText(v), true
	}
	if n.Label == "" && n.Value != nil {
		return listedValue(n), true
	}
	return n.Label, n.Label != ""
}

// withName puts a row's own name before its cells, unless they say it already.
func withName(name string, texts []string) []string {
	name = strings.TrimSpace(name)
	all := len(texts) > 1
	for _, t := range texts {
		all = all && strings.Contains(name, strings.TrimSpace(t))
	}
	switch {
	case name == "" || len(texts) > 0 && (all || platform.TypeName(name)) || slices.ContainsFunc(texts, func(t string) bool { return strings.TrimSpace(t) == name }):
		return texts
	}
	return append([]string{name}, texts...)
}

// itemTexts is rowsOf for such lists: an item of a tree without the ones below it.
func itemTexts(nodes []platform.Node) map[int]*rowText {
	of := map[int]*rowText{}
	for i, at := range itemOwners(nodes) {
		if at < 0 {
			continue
		}
		r := of[nodes[at].ID]
		if r == nil {
			r = &rowText{row: nodes[at].ID}
		}
		n := nodes[i]
		of[n.ID] = r
		if text := textInItem(n); text != "" || n.TextInput {
			r.ids, r.texts = append(r.ids, n.ID), append(r.texts, text)
		}
	}
	return of
}

func textInItem(n platform.Node) string {
	if v, ok := n.Value.(string); ok && !secret(&n) && !stateRoles[n.Role] {
		return n.Label + "\x01" + rawText(v)
	}
	return n.Label
}

// withoutParts leaves out what lies in a row that fits as well: File Explorer names a file
// by its item and again by the cell with its name.
func withoutParts(found []platform.Node, rows map[int]*rowText) []platform.Node {
	fits := map[int]bool{}
	for _, n := range found {
		fits[n.ID] = true
	}
	return slices.DeleteFunc(slices.Clone(found), func(n platform.Node) bool {
		r := rows[n.ID]
		return r != nil && r.row != n.ID && fits[r.row]
	})
}
