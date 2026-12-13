package engine

import (
	"slices"
	"strings"

	"ucu/internal/platform"
)

// Roles that only wrap content: a row or cell whose subtree is plain text reads better
// as one line carrying that text.
var wrapperRoles = map[string]bool{"AXRow": true, "AXCell": true, "AXGroup": true}

var passiveRoles = map[string]bool{"AXStaticText": true, "AXImage": true, "AXCell": true, "AXGroup": true}

// compactNodes folds unlabeled rows, cells and groups whose subtree holds only text
// into a single node labeled with that text. The folded node keeps its id.
func compactNodes(nodes []platform.Node) []platform.Node {
	out := make([]platform.Node, 0, len(nodes))
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		end := i + 1
		for end < len(nodes) && nodes[end].Depth > n.Depth {
			end++
		}
		sub := nodes[i+1 : end]
		if n.Role == "AXRuler" && i > 0 && len(sub) > 0 { // TextEdit's has 15 tab stops
			n.More = len(sub)
			for _, c := range sub {
				n.Folded = append(n.Folded, c.ID)
			}
			out = append(out, n)
			i = end - 1
			continue
		}
		if file, ok := fileRow(n, sub); ok {
			out = append(out, file)
			for _, c := range sub {
				if c.Role == "AXDisclosureTriangle" {
					c.Depth = n.Depth + 1
					out = append(out, c)
				}
			}
			i = end - 1
			continue
		}
		if !wrapperRoles[n.Role] || n.Label != "" || n.Value != nil || len(sub) == 0 || !allPassive(sub) {
			out = append(out, n)
			continue
		}
		var texts []string
		for _, c := range sub {
			if t := nodeText(c); t != "" && len(texts) < 3 {
				texts = append(texts, t)
			}
		}
		if len(texts) == 0 {
			out = append(out, n)
			continue
		}
		n.Label = strings.Join(texts, " · ")
		for _, c := range sub {
			n.Focused = n.Focused || c.Focused
			n.Selected = n.Selected || c.Selected
			n.Folded = append(n.Folded, c.ID)
		}
		out = append(out, n)
		i = end - 1
	}
	return out
}

// fileRow folds a row of a list of things to open, such as Finder's files, into the line of
// its first cell: that one opens it, and a click on it selects the row, where one on the
// name's text field may begin to rename the file. A row with anything else to act on stays
// as it is, and so does one whose name is being edited.
func fileRow(row platform.Node, sub []platform.Node) (platform.Node, bool) {
	if row.Role != "AXRow" || len(sub) == 0 || sub[0].Role != "AXCell" || !sub[0].HasAction("Open") {
		return row, false
	}
	n := sub[0]
	n.Depth, n.Role, n.Label, n.Value = row.Depth, row.Role, "", nil
	n.Selected = n.Selected || row.Selected
	n.Folded = []int{row.ID}
	var texts []string
	fields := 0
	for i, c := range sub {
		if c.Role == "AXDisclosureTriangle" { // a folder's, which keeps a line of its own
			continue
		}
		if c.TextInput {
			fields++
		} else if !passiveRoles[c.Role] {
			return row, false
		}
		for _, a := range c.Actions {
			if !quietActions[a] && a != "Open" {
				return row, false
			}
		}
		if c.Focused || fields > 1 {
			return row, false
		}
		if t := nodeText(c); t != "" && len(texts) < 5 && !slices.Contains(texts, t) {
			texts = append(texts, t)
		}
		if i > 0 {
			n.Folded = append(n.Folded, c.ID)
		}
	}
	if len(texts) == 0 {
		return row, false
	}
	n.Label = strings.Join(texts, " · ")
	return n, true
}

func allPassive(nodes []platform.Node) bool {
	for _, c := range nodes {
		if !passiveRoles[c.Role] {
			return false
		}
		for _, a := range c.Actions {
			if !quietActions[a] {
				return false
			}
		}
	}
	return true
}

func nodeText(n platform.Node) string {
	if n.Label != "" {
		return n.Label
	}
	if s, ok := n.Value.(string); ok {
		return s
	}
	return ""
}

// Roles that only structure the page: unlabeled ones are left out of the listing and
// their children move up a level. Their ids stay valid.
var structuralRoles = map[string]bool{"AXGroup": true, "AXGenericElement": true, "AXSplitGroup": true, "AXLayoutArea": true, "AXWebArea": true, "AXScrollArea": true}

func isWrapper(n platform.Node) bool {
	if !structuralRoles[n.Role] || n.Label != "" || n.Value != nil || n.Focused || n.Selected || n.Unlisted > 0 {
		return false
	}
	for _, a := range n.Actions {
		if !quietActions[a] {
			return false
		}
	}
	// A large scroll area is a useful scroll target even without a label.
	return !(n.Role == "AXScrollArea" && n.W >= 120 && n.H >= 120)
}

// labels reports a page's text that the control beside it has as its name.
func labels(text, control platform.Node) bool {
	if text.Role != "AXStaticText" || !text.Web || !control.Web || control.Label == "" || strings.TrimSpace(nodeText(text)) != strings.TrimSpace(control.Label) {
		return false
	}
	switch control.Role {
	case "AXCheckBox", "AXRadioButton", "AXPopUpButton", "AXComboBox":
		return true
	}
	return control.TextInput
}

// hideWrappers drops unlabeled structural nodes and lifts their descendants.
func hideWrappers(nodes []platform.Node) []platform.Node {
	out := make([]platform.Node, 0, len(nodes))
	var hidden []int // depths of hidden ancestors of the current node
	for i, n := range nodes {
		if i > 0 && labels(n, nodes[i-1]) || i+1 < len(nodes) && labels(n, nodes[i+1]) {
			continue
		}
		for len(hidden) > 0 && hidden[len(hidden)-1] >= n.Depth {
			hidden = hidden[:len(hidden)-1]
		}
		if isWrapper(n) {
			hidden = append(hidden, n.Depth)
			continue
		}
		n.Depth -= len(hidden)
		out = append(out, n)
	}
	return out
}

// liftDepth shifts a group of nodes so the shallowest starts at depth 0.
func liftDepth(nodes []platform.Node) []platform.Node {
	min := -1
	for _, n := range nodes {
		if min < 0 || n.Depth < min {
			min = n.Depth
		}
	}
	out := make([]platform.Node, len(nodes))
	for i, n := range nodes {
		n.Depth -= min
		out[i] = n
	}
	return out
}
