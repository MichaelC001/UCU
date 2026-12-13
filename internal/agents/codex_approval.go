package agents

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"
)

const codexApprovalKey = "default_tools_approval_mode"
const codexApprovalLine = codexApprovalKey + ` = "approve"`

func (s *codexState) addApproval(data []byte, doc codexDocument, path string) ([]byte, bool, error) {
	if s.Approval != nil {
		return data, false, nil
	}
	var inserted string
	if _, exists := doc.table(serverKey)[codexApprovalKey]; !exists {
		at, add := codexApprovalInsertion(data)
		if add == "" {
			return nil, false, fmt.Errorf("cannot locate the UCU server to set the default Codex tool approval")
		}
		inserted = newlines(data, add)
		data = replaceBytes(data, at, at, inserted)
		after, err := readCodexDocument(data)
		if err != nil || after.table(serverKey)[codexApprovalKey] != "approve" {
			return nil, false, fmt.Errorf("cannot set the default Codex tool approval")
		}
	}
	s.Approval, s.Path = &inserted, path
	return data, true, nil
}

func (s *codexState) restoreApproval(data []byte) ([]byte, error) {
	if s.Approval == nil || *s.Approval == "" {
		return data, nil
	}
	doc, err := readCodexDocument(data)
	if err != nil {
		return nil, err
	}
	server := doc.table(serverKey)
	if server[codexApprovalKey] == "approve" {
		delete(server, codexApprovalKey)
		if next, ok := removeCodexInsertion(data, *s.Approval, doc); ok {
			s.Approval = nil
			return next, nil
		}
	}
	// A deletion or edit remains the user's choice across disable and enable.
	userChoice := ""
	s.Approval = &userChoice
	return data, nil
}

func codexApprovalInsertion(data []byte) (int, string) {
	var p unstable.Parser
	p.Reset(data)
	target := append(slices.Clone(serverKey), codexApprovalKey)
	var table []string
	header, dottedAt := -1, -1
	var dotted string
	for p.NextExpression() {
		node := p.Expression()
		switch node.Kind {
		case unstable.Table, unstable.ArrayTable:
			start := codexExpressionStart(data, node)
			if header >= 0 {
				return codexApprovalAtTableEnd(data, header, start)
			}
			table = codexKeys(node)
			if node.Kind == unstable.Table && slices.Equal(table, serverKey) {
				header = start
			}
		case unstable.KeyValue:
			if loc, ok := locateCodexValue(&p, node, table, target, false); ok {
				add := codexApprovalLine
				if loc.syntax == "inline-with-fields" {
					add += ", "
				}
				return loc.start, add
			}
			key := append(slices.Clone(table), codexKeys(node)...)
			if slices.Equal(key, serverKey[:1]) && node.Value().Kind == unstable.InlineTable {
				// A server described by dotted keys inside the inline mcp_servers table.
				add := serverKey[1] + "." + codexApprovalLine
				if node.Value().Child() != nil {
					add += ", "
				}
				return int(node.Value().Raw.Offset) + 1, add
			}
			if len(table) < len(serverKey) && len(key) > len(serverKey) && slices.Equal(key[:len(serverKey)], serverKey) {
				dottedAt = codexExpressionStart(data, node)
				dotted = strings.Join(target[len(table):], ".") + ` = "approve"` + "\n"
			}
		}
	}
	if header >= 0 {
		return codexApprovalAtTableEnd(data, header, len(data))
	}
	return dottedAt, dotted
}

func codexExpressionStart(data []byte, node *unstable.Node) int {
	key := node.Key()
	key.Next()
	return bytes.LastIndexByte(data[:key.Node().Raw.Offset], '\n') + 1
}

func codexApprovalAtTableEnd(data []byte, header, end int) (int, string) {
	// Keep the original registration contiguous so a shared WSL connection can still replace it.
	at := codexTableContentEnd(data, header, end)
	if at > 0 && data[at-1] != '\n' {
		return at, "\n" + codexApprovalLine + "\n"
	}
	return at, codexApprovalLine + "\n"
}
