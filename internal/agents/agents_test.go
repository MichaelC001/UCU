package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAddPiServerKeepsTheRest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(path, []byte(`{"autoEnableCodemode":false,"mcpServers":{"rea":{"command":"rea"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if hasMCPServer(path) {
		t.Fatal("ucu is not there yet")
	}
	if err := addPiServer(path); err != nil {
		t.Fatal(err)
	}
	if !hasMCPServer(path) {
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
func TestAddPiServerToNull(t *testing.T) {
	for _, content := range []string{`null`, `{"mcpServers":null}`} {
		path := filepath.Join(t.TempDir(), "mcp.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := addPiServer(path); err != nil || !hasMCPServer(path) {
			t.Errorf("%s: %v", content, err)
		}
	}
}
