package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddServerKeepsTheRest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(path, []byte(`{"autoEnableCodemode":false,"mcpServers":{"rea":{"command":"rea"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if connected("pi", path) {
		t.Fatal("ucu is not there yet")
	}
	if err := addServer(path, "pi"); err != nil {
		t.Fatal(err)
	}
	if !connected("pi", path) {
		t.Fatal("ucu was not added")
	}
	b, _ := os.ReadFile(path)
	var cfg struct {
		AutoEnableCodemode *bool                      `json:"autoEnableCodemode"`
		MCPServers         map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.AutoEnableCodemode == nil || cfg.MCPServers["rea"] == nil {
		t.Fatalf("lost what was there: %s", b)
	}
}

// A file or a server list that holds null is connected like an empty one.
func TestAddServerToNull(t *testing.T) {
	for _, content := range []string{`null`, `{"mcpServers":null}`} {
		path := filepath.Join(t.TempDir(), "mcp.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := addServer(path, "pi"); err != nil || !connected("pi", path) {
			t.Errorf("%s: %v", content, err)
		}
	}
}

// Antigravity's settings may hold comments, and servers that are there but off.
func TestAddServerToAntigravity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp_config.json")
	before := `{
  "mcpServers": {
    "rea": {"command": "rea"}, // keep me
    // "old": {"command": "old"},
    "ucu": {"command": "my-ucu", "env": {"A": "1"}, "disabled": true},
  },
}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if connected("antigravity", path) {
		t.Fatal("a server that is off counts as connected")
	}
	if err := addServer(path, "antigravity"); err != nil {
		t.Fatal(err)
	}
	if !connected("antigravity", path) {
		t.Fatal("ucu was not switched on")
	}
	b, _ := os.ReadFile(path)
	for _, want := range []string{"// keep me", `// "old": {"command": "old"},`, `"my-ucu"`, `"A":"1"`, `"timeoutSeconds":660`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in:\n%s", want, b)
		}
	}
}

func TestConnectThroughSymlink(t *testing.T) {
	for _, id := range []string{"pi", "antigravity", "codex"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "settings")
		target := filepath.Join(dir, "managed")
		data := []byte("{}")
		if id == "codex" {
			data = []byte("model='example'\n")
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skip(err)
		}
		var err error
		if id == "codex" {
			err = connectCodex(filepath.Join(dir, "state"), path, "ucu")
		} else {
			err = addServer(path, id)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err = os.Readlink(path); err != nil || !connected(id, target) {
			t.Errorf("%s replaced the link", id)
		}
	}
}
