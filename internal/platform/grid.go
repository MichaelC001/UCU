package platform

// gridParts gives the roles of the rows and cells of a Windows Forms grid, by id. To UI
// Automation its row is a group with a header and data items, the cells, while elsewhere a
// data item is a row (Windows 11, 2026-12-13). Rows that an app has put in groups hold their
// cells themselves and lie below each other.
func gridParts(nodes []Node) map[int]string {
	parts := map[int]string{}
	table := -1
	for i, row := range nodes {
		if table >= 0 && row.Depth <= nodes[table].Depth {
			table = -1
		}
		if row.Role == "AXTable" {
			table = i
		}
		if table < 0 || row.Role != "AXGroup" || row.Depth != nodes[table].Depth+1 {
			continue
		}
		var cells []int
		one := true
		for j := i + 1; j < len(nodes) && nodes[j].Depth > row.Depth; j++ {
			c := nodes[j]
			if c.Role != "AXRow" || c.Depth != row.Depth+1 {
				continue
			}
			holds := j+1 < len(nodes) && nodes[j+1].Depth > c.Depth
			one = one && !holds && (len(cells) == 0 || c.Y == nodes[cells[0]].Y)
			cells = append(cells, j)
		}
		if !one || len(cells) == 0 {
			continue
		}
		parts[row.ID] = "AXRow"
		for _, j := range cells {
			parts[nodes[j].ID] = "AXCell"
		}
	}
	return parts
}
