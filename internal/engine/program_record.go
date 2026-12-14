package engine

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"ucu/internal/platform"
)

// Lists use the same elements for other rows once they scroll or reload, so an element a
// program kept may stand for another row by the time it acts on it. With each element of a
// row goes the number of what that row showed then (its ref), and the row has to show the
// same still, or what the program itself wrote into it.

// rowText is what a row shows: its texts in order, with the elements they are of.
type rowText struct {
	row   int
	ids   []int
	texts []string
}

var listRoles = map[string]bool{"AXTable": true, "AXOutline": true, "AXList": true, "AXGrid": true, "AXCollection": true}

// stateRoles show a setting as their value, which says nothing of the row they are in.
var stateRoles = map[string]bool{"AXCheckBox": true, "AXRadioButton": true, "AXSlider": true, "AXPopUpButton": true,
	"AXIncrementor": true, "AXDisclosureTriangle": true, "AXProgressIndicator": true, "AXLevelIndicator": true}

// rowsOf gives every element in a row what that row shows. A row of a page's list is
// whatever the list holds.
func rowsOf(nodes []platform.Node) map[int]*rowText {
	if itemRole != "" {
		return itemTexts(nodes)
	}
	of := map[int]*rowText{}
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		if n.Role != "AXRow" && !listed(nodes, i) {
			continue
		}
		r := &rowText{row: n.ID}
		end := i
		for ; end < len(nodes) && (end == i || nodes[end].Depth > n.Depth); end++ {
			c := nodes[end]
			of[c.ID] = r
			if text := textInRow(c); text != "" || c.TextInput {
				r.ids, r.texts = append(r.ids, c.ID), append(r.texts, text)
			}
		}
		if n.Role == "AXRow" { // a list inside it is part of it
			i = end - 1
		}
	}
	return of
}

func textInRow(n platform.Node) string {
	if itemRole != "" {
		return textInItem(n)
	}
	if secret(&n) || stateRoles[n.Role] || n.Label != "" && !n.TextInput {
		return n.Label
	}
	return n.Label + rawText(n.Value)
}

// listed is whether a node is directly in a list.
func listed(nodes []platform.Node, i int) bool {
	for j := i - 1; j >= 0; j-- {
		if nodes[j].Depth < nodes[i].Depth {
			return listRoles[nodes[j].Role]
		}
	}
	return false
}

// lastRef numbers what rows showed, for all programs: an element kept for a later one is not
// taken for one of its own.
var lastRef atomic.Int64

// refOf is the number a program gets with an element for what its row shows, or for being
// in none.
func (p *program) refOf(id int) int64 {
	r := p.rows[id]
	if r == nil {
		r = &rowText{}
	}
	return p.refTo(r)
}

func (p *program) refTo(r *rowText) int64 {
	key := strconv.Itoa(r.row) + "\x00" + strings.Join(r.texts, "\x00")
	if p.refs[key] == 0 {
		p.refs[key] = lastRef.Add(1)
		p.kept[p.refs[key]] = r
	}
	return p.refs[key]
}

// sameRow tells when an element a program kept is in a row that shows something else now.
func (p *program) sameRow(a *aim, n platform.Node) error {
	if a == nil || a.Ref == 0 {
		return nil
	}
	was, now := p.kept[a.Ref], p.rows[n.ID]
	switch {
	case was == nil:
		return errors.New("this element was found by an earlier program: look for it again")
	case was.row == 0, now != nil && slices.Equal(was.texts, now.texts):
		return nil
	}
	return errors.New("the app shows something else in the row this element was in: it uses its rows again, or the row changed. Look for the one you mean once more")
}

// wrote takes over what a field of a row was read back to hold after the program wrote into
// it: that row is the same one still. Another row the same elements showed before is not.
func (p *program) wrote(n platform.Node) {
	now := p.rows[n.ID]
	if now == nil || secret(&n) {
		return
	}
	at := slices.Index(now.ids, n.ID)
	if at < 0 {
		return
	}
	before := slices.Clone(now.texts)
	after := &rowText{row: now.row, ids: now.ids, texts: slices.Clone(now.texts)}
	after.texts[at] = textInRow(n)
	p.rows = maps.Clone(p.rows)
	for id, r := range p.rows {
		if r == now {
			p.rows[id] = after
		}
	}
	for ref, r := range p.kept {
		if r.row == now.row && slices.Equal(r.texts, before) {
			p.kept[ref] = after
		}
	}
	maps.DeleteFunc(p.refs, func(_ string, ref int64) bool { return p.kept[ref] == after })
}
