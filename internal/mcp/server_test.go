package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"ucu/internal/daemon"
	"ucu/internal/engine"
	"ucu/internal/version"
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
	if (first != "run_script" && first != "get_app_state") || strings.Contains(instructions, "list_windows") {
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

func TestResourcesListAndRead(t *testing.T) {
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"test"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"ucu://guides/run-script"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"ucu://guides/missing"}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d replies, want 4:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"resources":{}`) {
		t.Fatalf("initialize missing resources capability: %s", lines[0])
	}
	var listed struct {
		Result struct {
			Resources []engine.Guide `json:"resources"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listed); err != nil || len(listed.Result.Resources) != len(engine.Guides) {
		t.Fatalf("resources/list reply: %s", lines[1])
	}
	var read struct {
		Result struct {
			Contents []struct {
				URI      string `json:"uri"`
				MIMEType string `json:"mimeType"`
				Text     string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &read); err != nil || len(read.Result.Contents) != 1 ||
		read.Result.Contents[0].URI != "ucu://guides/run-script" || !strings.Contains(read.Result.Contents[0].Text, "app(") {
		t.Fatalf("resources/read reply: %s", lines[2])
	}
	if !strings.Contains(lines[3], `"code":-32002`) {
		t.Fatalf("missing resource should return -32002: %s", lines[3])
	}
}

// Guards against Codex's 40,000-character truncation when it repeats server instructions
// after every tool description, while ensuring no tools were dropped.
func TestToolCatalogBudget(t *testing.T) {
	if len(engine.Tools) != 35 {
		t.Fatalf("expected all 35 tools preserved (34 original + browser_find), got %d", len(engine.Tools))
	}
	raw, err := json.Marshal(engine.Tools)
	if err != nil {
		t.Fatal(err)
	}
	codexTotal := len(raw) + len(engine.Tools)*len(instructions)
	t.Logf("tools JSON = %d chars, instructions = %d chars, Codex combined = %d chars", len(raw), len(instructions), codexTotal)
	if len(raw) > 20000 {
		t.Errorf("tools JSON too large: %d chars (want <= 20000)", len(raw))
	}
	if codexTotal > 34000 {
		t.Errorf("Codex combined catalog too close to 40,000-char limit: %d chars", codexTotal)
	}
}

func TestToolResultImageMIME(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	jpgBytes := []byte{0xFF, 0xD8, 0xFF, 0xE0}
	res := toolResult(engine.Result{Text: "ok", Images: [][]byte{pngBytes, jpgBytes}})
	content := res["content"].([]map[string]any)
	if content[1]["mimeType"] != "image/png" || content[2]["mimeType"] != "image/jpeg" {
		t.Fatalf("unexpected MIME types: %v, %v", content[1]["mimeType"], content[2]["mimeType"])
	}
}

// Verifies that the MCP server declares image-format capability to the daemon so the
// daemon knows this client inspects image MIME types rather than assuming PNG.
func TestMCPDeclaresImageFormatsToDaemon(t *testing.T) {
	dir, err := os.MkdirTemp("", "um")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("UCU_HOME", dir)
	ln, err := net.Listen("unix", daemon.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	sawFlag := make(chan bool, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
		for {
			var req daemon.Request
			if dec.Decode(&req) != nil {
				return
			}
			if req.Op == "hello" {
				_ = enc.Encode(daemon.Response{Version: version.Identity()})
				continue
			}
			sawFlag <- req.ImageFormats
			_ = enc.Encode(daemon.Response{Seq: req.Seq, Result: &engine.Result{Text: "ok"}})
		}
	}()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(inR, outW) }()

	lines := bufio.NewReader(outR)
	writeMsg := func(msg string) string {
		if _, err := io.WriteString(inW, msg+"\n"); err != nil {
			t.Fatal(err)
		}
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	writeMsg(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"test"}}}`)
	writeMsg(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_apps","arguments":{}}}`)
	_ = inW.Close()
	_ = outR.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !<-sawFlag {
		t.Fatalf("MCP server did not set ImageFormats=true on daemon Request")
	}
}
