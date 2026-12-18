package agents

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"

	"ucu/internal/fileutil"
	"ucu/internal/identity"
)

var (
	serverKey = []string{"mcp_servers", identity.Command}
)

type codexDocument map[string]any

func readCodexDocument(data []byte) (codexDocument, error) {
	doc := make(codexDocument)
	if err := toml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("invalid Codex settings: %w", err)
	}
	return doc, nil
}

func (d codexDocument) table(path []string) codexDocument {
	for _, key := range path {
		d, _ = d[key].(map[string]any)
	}
	return d
}

type codexConnection int

const (
	codexMissing codexConnection = iota
	codexConnectedState
	codexDisabled
)

func (d codexDocument) status(requireShared bool) codexConnection {
	server := d.table(serverKey)
	if server == nil {
		return codexMissing
	}
	if server["enabled"] == false {
		return codexDisabled
	}
	if requireShared && !sharedCodex(server) {
		return codexMissing
	}
	return codexConnectedState
}

func (d codexDocument) connected() bool {
	return d.status(false) == codexConnectedState
}

func codexFileStatus(path string) codexConnection {
	if path == "" {
		return codexMissing
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return codexMissing
	}
	doc, err := readCodexDocument(data)
	if err != nil {
		return codexMissing
	}
	return doc.status(false)
}

// codexEntryGone reports whether the Codex settings file at path no longer exists or no
// longer defines the UCU MCP server table.
func codexEntryGone(path string) bool {
	target, err := settingsTarget(path)
	if err != nil {
		return os.IsNotExist(err)
	}
	data, err := readCodexSettings(target)
	if err != nil {
		return false
	}
	if data == nil {
		return true
	}
	doc, err := readCodexDocument(data)
	return err == nil && doc.table(serverKey) == nil
}

func replaceBytes(data []byte, start, end int, replacement string) []byte {
	out := make([]byte, 0, len(data)+len(replacement)-(end-start))
	out = append(out, data[:start]...)
	out = append(out, replacement...)
	return append(out, data[end:]...)
}

func newlines(data []byte, text string) string {
	if bytes.Contains(data, []byte("\r\n")) {
		return strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text
}

func codexKeys(node *unstable.Node) []string {
	var keys []string
	for iter := node.Key(); iter.Next(); {
		keys = append(keys, string(iter.Node().Data))
	}
	return keys
}

// The parser provides offsets for individual tokens so the rest of the file stays byte for byte.
type codexLocation struct {
	start, end int
	syntax     string
}

func locateCodexValue(p *unstable.Parser, node *unstable.Node, base, target []string, hasValue bool) (codexLocation, bool) {
	key := append(slices.Clone(base), codexKeys(node)...)
	if len(key) > len(target) || !slices.Equal(key, target[:len(key)]) {
		return codexLocation{}, false
	}
	value := node.Value()
	if len(key) == len(target) && value.Kind == unstable.Bool {
		start := int(p.Range(value.Data).Offset)
		return codexLocation{start, start + len(value.Data), "boolean"}, true
	}
	if value.Kind == unstable.InlineTable && len(key) < len(target) {
		if !hasValue && len(key) == len(target)-1 {
			// A new field goes immediately after the opening brace. A comma is needed only
			// when there is already a field, regardless of the whitespace before it.
			syntax := "inline"
			if value.Child() != nil {
				syntax = "inline-with-fields"
			}
			at := int(value.Raw.Offset) + 1
			return codexLocation{at, at, syntax}, true
		}
		for child := value.Children(); child.Next(); {
			if found, ok := locateCodexValue(p, child.Node(), key, target, hasValue); ok {
				return found, true
			}
		}
	}
	return codexLocation{}, false
}

// A byte match inside a comment or multiline string is not a settings entry. Check that
// removing a candidate changes only the owned table or field before touching the file.
func removeCodexInsertion(data []byte, inserted string, expected codexDocument) ([]byte, bool) {
	if inserted == "" {
		return data, false
	}
	for start := 0; start < len(data); {
		at := bytes.Index(data[start:], []byte(inserted))
		if at < 0 {
			break
		}
		start += at
		next := replaceBytes(data, start, start+len(inserted), "")
		if doc, err := readCodexDocument(next); err == nil && reflect.DeepEqual(doc, expected) {
			return next, true
		}
		start++
	}
	return data, false
}

// Separators and standalone comments before the next table can belong to that table.
func codexTableContentEnd(data []byte, start, end int) int {
	for end > start {
		lineEnd := end
		if data[end-1] == '\n' {
			lineEnd--
		}
		lineStart := bytes.LastIndexByte(data[start:lineEnd], '\n') + start + 1
		line := bytes.TrimSpace(data[lineStart:lineEnd])
		if len(line) != 0 && line[0] != '#' {
			break
		}
		end = lineStart
	}
	return end
}

func readCodexSettings(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return data, err
}

func writeCodexSettings(path string, before, after []byte) error {
	if bytes.Equal(before, after) && (after == nil) == (before == nil) {
		return nil
	}
	if _, err := readCodexDocument(after); err != nil {
		return err
	}
	path, err := settingsTarget(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	current, err := readCodexSettings(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, before) || (current == nil) != (before == nil) {
		return fmt.Errorf("Codex settings changed while UCU was reading them; retry")
	}
	if after == nil {
		return os.Remove(path)
	}
	return fileutil.WriteWhole(path, after)
}
