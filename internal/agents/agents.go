// Package agents connects coding agents to UCU from its window: each gets an MCP server
// entry, only when the user clicks “接入”.
package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"ucu/internal/fileutil"
	"ucu/internal/identity"
)

// Agent is one coding agent as the window lists it.
type Agent struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	Available bool   `json:"available"`
}

var (
	integrationsMu   sync.Mutex
	integrationsAt   time.Time
	integrationsLast []Agent
)

// ucuCommand is how agents should start ucu: the CLI link when it points at this app,
// else this binary.
func ucuCommand() string {
	exe, _ := fileutil.Executable() // a link that does not resolve keeps its path, never ""
	home, _ := os.UserHomeDir()
	link := filepath.Join(home, ".local", "bin", identity.Command)
	if target, err := filepath.EvalSymlinks(link); err == nil && target == exe {
		return link
	}
	return exe
}

// searchPath: apps started by LaunchServices get a minimal PATH; agents' CLIs live in
// the usual install places.
func searchPath() string {
	home, _ := os.UserHomeDir()
	return strings.Join([]string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local"),
		"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"}, ":")
}

func findClaude() string {
	for _, dir := range strings.Split(searchPath(), ":") {
		p := filepath.Join(dir, "claude")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// hasMCPServer reports whether a JSON config (Claude Code's, pi's) lists ucu.
func hasMCPServer(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var cfg struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	_ = json.Unmarshal(b, &cfg)
	_, ok := cfg.MCPServers[identity.Command]
	return ok
}

// codexTable is ucu's table in Codex's settings; one commented out is not there.
var codexTable = regexp.MustCompile(`(?m)^[ \t]*\[mcp_servers\.` + identity.Command + `\]`)

func hasCodexTable(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && codexTable.Match(b)
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// addPiServer adds ucu to pi's mcp.json, keeping what else is there. Its tools load when
// needed, and the timeout outlasts a step handed to the user (pi's default is 60 seconds).
func addPiServer(path string) error {
	cfg := map[string]json.RawMessage{}
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &cfg)
	} else if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return err
	}
	if cfg == nil { // the file holds null
		cfg = map[string]json.RawMessage{}
	}
	servers := map[string]json.RawMessage{}
	if raw, ok := cfg["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return err
		}
	}
	if servers == nil {
		servers = map[string]json.RawMessage{}
	}
	servers[identity.Command], _ = json.Marshal(map[string]any{"command": ucuCommand(), "args": []string{"mcp"},
		"exposure": "deferred", "timeout": 660})
	cfg["mcpServers"], _ = json.Marshal(servers)
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fileutil.WriteWhole(path, append(out, '\n'))
}

// List reports each agent's state, re-read at most every few seconds unless fresh.
func List(fresh bool) []Agent {
	integrationsMu.Lock()
	defer integrationsMu.Unlock()
	if !fresh && time.Since(integrationsAt) < 5*time.Second {
		return integrationsLast
	}
	home, _ := os.UserHomeDir()
	integrationsLast = []Agent{
		{ID: "claude", Name: "Claude Code",
			Connected: hasMCPServer(filepath.Join(home, ".claude.json")), Available: findClaude() != ""},
		{ID: "codex", Name: "Codex",
			Connected: hasCodexTable(filepath.Join(home, ".codex", "config.toml")),
			Available: exists(filepath.Join(home, ".codex"))},
		{ID: "pi", Name: "Pi",
			Connected: hasMCPServer(filepath.Join(home, ".pi", "agent", "mcp.json")),
			Available: exists(filepath.Join(home, ".pi"))},
	}
	integrationsAt = time.Now()
	return integrationsLast
}

// Connect adds ucu to an agent.
func Connect(id string) error {
	home, _ := os.UserHomeDir()
	switch id {
	case "claude":
		claude := findClaude()
		if claude == "" {
			return fmt.Errorf("claude not found")
		}
		cmd := exec.Command(claude, "mcp", "add", "-s", "user", identity.Command, "--", ucuCommand(), "mcp")
		cmd.Env = append(os.Environ(), "PATH="+searchPath())
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("claude mcp add: %v %s", err, out)
		}
	case "codex":
		path := filepath.Join(home, ".codex", "config.toml")
		if hasCodexTable(path) {
			return nil
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = fmt.Fprintf(f, "\n[mcp_servers.%s]\ncommand = %q\nargs = [\"mcp\"]\n", identity.Command, ucuCommand())
		return err
	case "pi":
		return addPiServer(filepath.Join(home, ".pi", "agent", "mcp.json"))
	}
	return nil
}
