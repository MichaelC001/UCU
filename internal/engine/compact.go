package engine

import (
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
		}
		out = append(out, n)
		i = end - 1
	}
	return out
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

// hideWrappers drops unlabeled structural nodes and lifts their descendants.
func hideWrappers(nodes []platform.Node) []platform.Node {
	out := make([]platform.Node, 0, len(nodes))
	var hidden []int // depths of hidden ancestors of the current node
	for _, n := range nodes {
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
