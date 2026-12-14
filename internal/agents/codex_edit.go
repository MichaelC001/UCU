package agents

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"

	"github.com/pelletier/go-toml/v2/unstable"

	"ucu/internal/identity"
)

const desktopPlugin = "computer-use@openai-bundled"

var managedCodexPlugins = []string{
	desktopPlugin,
	"browser@openai-bundled",
	"unified-computer-use@openai-bundled",
	"chrome@openai-bundled",
}

func locatePluginSetting(data []byte, plugin string, hasValue bool) codexLocation {
	key := []string{"plugins", plugin}
	target := []string{"plugins", plugin, "enabled"}
	var p unstable.Parser
	p.Reset(data)
	var table []string
	for p.NextExpression() {
		node := p.Expression()
		switch node.Kind {
		case unstable.Table, unstable.ArrayTable:
			table = codexKeys(node)
			if !hasValue && node.Kind == unstable.Table && slices.Equal(table, key) {
				keys := node.Key()
				keys.Next()
				start := int(keys.Node().Raw.Offset)
				if n := bytes.IndexByte(data[start:], '\n'); n >= 0 {
					at := start + n + 1
					return codexLocation{at, at, "table"}
				}
				return codexLocation{len(data), len(data), "table-at-end"}
			}
		case unstable.KeyValue:
			if found, ok := locateCodexValue(&p, node, table, target, hasValue); ok {
				return found
			}
			if !hasValue && len(table) == 0 && slices.Equal(codexKeys(node), key[:1]) && node.Value().Kind == unstable.InlineTable {
				at := int(node.Value().Raw.Offset) + 1
				syntax := "inline-plugins"
				if node.Value().Child() != nil {
					syntax = "inline-plugins-with-fields"
				}
				return codexLocation{at, at, syntax}
			}
		}
	}
	if hasValue {
		return codexLocation{}
	}
	return codexLocation{len(data), len(data), "append"}
}

// A change either replaces a literal true or inserts text whose exact removal reverses it.
type codexChange struct {
	Replaced bool   `json:"replaced,omitempty"`
	Inserted string `json:"inserted,omitempty"`
}

func disableCodexPlugin(data []byte, doc codexDocument, plugin string) ([]byte, codexChange, error) {
	key := []string{"plugins", plugin}
	value, set := doc.table(key)["enabled"]
	if value == false {
		return data, codexChange{}, nil
	}
	if set && value != true {
		return nil, codexChange{}, fmt.Errorf("Codex plugin %s has a non-boolean enabled setting", plugin)
	}
	loc := locatePluginSetting(data, plugin, set)
	var add string
	switch loc.syntax {
	case "boolean":
		return replaceBytes(data, loc.start, loc.end, "false"), codexChange{Replaced: true}, nil
	case "table":
		add = "enabled = false\n"
	case "table-at-end":
		add = "\nenabled = false\n"
	case "inline":
		add = "enabled = false"
	case "inline-with-fields":
		add = "enabled = false, "
	case "inline-plugins":
		add = fmt.Sprintf("%q.enabled = false", plugin)
	case "inline-plugins-with-fields":
		add = fmt.Sprintf("%q.enabled = false, ", plugin)
	case "append":
		add = "\n[plugins.\"" + plugin + "\"]\nenabled = false\n"
	default:
		return nil, codexChange{}, fmt.Errorf("cannot locate the enabled setting for Codex plugin %s", plugin)
	}
	add = newlines(data, add)
	next := replaceBytes(data, loc.start, loc.end, add)
	after, err := readCodexDocument(next)
	if err != nil || after.table(key)["enabled"] != false {
		return nil, codexChange{}, fmt.Errorf("cannot insert the enabled setting for Codex plugin %s", plugin)
	}
	return next, codexChange{Inserted: add}, nil
}

func restoreCodexPlugin(data []byte, doc codexDocument, plugin string, change codexChange) ([]byte, error) {
	key := []string{"plugins", plugin}
	settings := doc.table(key)
	if settings["enabled"] != false {
		return data, nil
	}
	if change.Inserted != "" {
		delete(settings, "enabled")
		if restored, ok := removeCodexInsertion(data, change.Inserted, doc); ok {
			return restored, nil
		}
		if len(settings) == 0 {
			delete(doc.table(key[:1]), plugin)
			if restored, ok := removeCodexInsertion(data, change.Inserted, doc); ok {
				return restored, nil
			}
			if len(doc.table(key[:1])) == 0 {
				delete(doc, key[0])
				if restored, ok := removeCodexInsertion(data, change.Inserted, doc); ok {
					return restored, nil
				}
			}
		}
	}
	if change.Replaced || change.Inserted != "" {
		loc := locatePluginSetting(data, plugin, true)
		if loc.syntax != "boolean" {
			return nil, fmt.Errorf("cannot locate the enabled setting for Codex plugin %s", plugin)
		}
		return replaceBytes(data, loc.start, loc.end, "true"), nil
	}
	return data, nil
}

func removeCodexServer(data []byte, doc codexDocument, inserted string) ([]byte, error) {
	servers := doc.table(serverKey[:1])
	if _, exists := servers[identity.Command]; !exists || inserted == "" {
		return data, nil
	}
	owned, err := readCodexDocument([]byte(inserted))
	if err != nil {
		return nil, err
	}
	command, _ := owned.table(serverKey)["command"].(string)
	shared := newlines([]byte(inserted), sharedCodexEntry(command))
	delete(servers, identity.Command)
	for _, entry := range []string{inserted, shared} {
		if restored, ok := removeCodexInsertion(data, entry, doc); ok {
			return restored, nil
		}
	}
	withoutTables := stripCodexServerTables(data)
	actual, err := readCodexDocument(withoutTables)
	if err == nil && reflect.DeepEqual(actual, doc) {
		return withoutTables, nil
	}
	if len(servers) == 0 {
		delete(doc, serverKey[0])
		for _, entry := range []string{inserted, shared} {
			if restored, ok := removeCodexInsertion(data, entry, doc); ok {
				return restored, nil
			}
		}
		if err == nil && reflect.DeepEqual(actual, doc) {
			return withoutTables, nil
		}
	}
	return nil, fmt.Errorf("cannot locate the UCU connection in Codex settings")
}

func stripCodexServerTables(data []byte) []byte {
	var p unstable.Parser
	p.Reset(data)
	var out []byte
	copied, remove := 0, -1
	for p.NextExpression() {
		node := p.Expression()
		if node.Kind != unstable.Table && node.Kind != unstable.ArrayTable {
			continue
		}
		start := codexExpressionStart(data, node)
		key := codexKeys(node)
		if len(key) >= len(serverKey) && slices.Equal(key[:len(serverKey)], serverKey) {
			if remove == -1 {
				remove = start
			}
		} else if remove >= 0 {
			out = append(out, data[copied:remove]...)
			copied = codexTableContentEnd(data, remove, start)
			remove = -1
		}
	}
	if remove >= 0 {
		out = append(out, data[copied:remove]...)
		copied = codexTableContentEnd(data, remove, len(data))
	}
	return append(out, data[copied:]...)
}
