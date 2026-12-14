package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"ucu/internal/engine"
)

// The handshake and tool listing never touch the daemon.
func TestHandshakeAndToolList(t *testing.T) {
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"test"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"nope"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d replies, want 3 (notifications get none):\n%s", len(lines), out.String())
	}
	var init struct {
		Result struct {
			ProtocolVersion string                `json:"protocolVersion"`
			ServerInfo      struct{ Name string } `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &init); err != nil || init.Result.ProtocolVersion != "2025-06-18" || init.Result.ServerInfo.Name != "ucu" {
		t.Fatalf("initialize reply: %s", lines[0])
	}
	var list struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil || len(list.Result.Tools) < 10 {
		t.Fatalf("tools/list reply: %s", lines[1])
	}
	for _, tool := range list.Result.Tools {
		if tool.InputSchema["type"] != "object" {
			t.Errorf("%s: schema type %v", tool.Name, tool.InputSchema["type"])
		}
	}
	if !strings.Contains(lines[2], `"code":-32601`) {
		t.Fatalf("unknown method reply: %s", lines[2])
	}
}

// Every title on the screen takes the user's consent, and what a task needs first does not:
// told to begin with list_windows, Codex had a banner come up at each task and, refused,
// asked again another way (2026-12-13).
func TestInstructionsBeginWithoutAsking(t *testing.T) {
	first, at := "", len(instructions)
	for _, tool := range engine.Tools {
		if i := strings.Index(instructions, tool.Name); i >= 0 && i < at {
			first, at = tool.Name, i
		}
	}
	if first != "get_app_state" || strings.Contains(instructions, "list_windows") {
		t.Errorf("the first tool named is %q: %s", first, instructions)
	}
	// Codex shows a model these characters before any tool (0.177.3, 2026-12-14).
	// Orders open in a tab were looked for in files until these told of web pages too.
	head := instructions[:min(250, len(instructions))]
	for _, said := range []string{"get_app_state({app", "run_script", "pages", "browser_tabs"} {
		if !strings.Contains(head, said) {
			t.Errorf("%s comes too late: %s", said, head)
		}
	}
}
