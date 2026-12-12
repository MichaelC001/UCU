// Package agents connects coding agents to UCU from its window: each gets an MCP server
// entry, only when the user clicks “接入”.
package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/hujson"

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

// jsonServers reads a JSON config that lists MCP servers (Claude Code's, pi's, Antigravity's)
// and its servers. Antigravity's may hold comments and trailing commas.
func jsonServers(b []byte) (cfg hujson.Value, servers map[string]json.RawMessage, err error) {
	if b = bytes.TrimSpace(b); len(b) == 0 || string(b) == "null" {
		b = []byte("{}")
	}
	if cfg, err = hujson.Parse(b); err != nil {
		return cfg, nil, err
	}
	plain := cfg.Clone()
	plain.Standardize()
	var list struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	err = json.Unmarshal(plain.Pack(), &list)
	return cfg, list.MCPServers, err
}

// mcpServer is ucu's entry in a JSON config, if it has one.
func mcpServer(path string) (json.RawMessage, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	_, servers, _ := jsonServers(b)
	raw, ok := servers[identity.Command]
	return raw, ok
}

func hasMCPServer(path string) bool { _, ok := mcpServer(path); return ok }

// hasAntigravityServer: Antigravity can also switch a server off and keep it in its file.
func hasAntigravityServer(path string) bool {
	raw, ok := mcpServer(path)
	var entry struct{ Disabled bool }
	_ = json.Unmarshal(raw, &entry)
	return ok && !entry.Disabled
}

// codexTable is ucu's table in Codex's settings; one commented out is not there.
var codexTable = regexp.MustCompile(`(?m)^[ \t]*\[mcp_servers\.` + identity.Command + `\]`)

func hasCodexTable(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && codexTable.Match(b)
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// addServer lists ucu in a JSON config, starting it as given plus extra; what else the file
// holds stays, comments included. An entry already there keeps its own fields and is on again.
func addServer(path string, extra map[string]any) error {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	cfg, servers, err := jsonServers(b)
	if err != nil {
		return err
	}
	entry := map[string]any{"command": ucuCommand(), "args": []string{"mcp"}}
	maps.Copy(entry, extra)
	if raw, ok := servers[identity.Command]; ok {
		var own map[string]any
		if err := json.Unmarshal(raw, &own); err != nil {
			return err
		}
		maps.Copy(entry, own)
		delete(entry, "disabled")
	}
	type op struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}
	var ops []op
	if servers == nil {
		ops = append(ops, op{"add", "/mcpServers", map[string]any{}})
	}
	patch, err := json.Marshal(append(ops, op{"add", "/mcpServers/" + identity.Command, entry}))
	if err != nil {
		return err
	}
	if err := cfg.Patch(patch); err != nil {
		return err
	}
	out := cfg.Pack()
	if cfg.IsStandard() { // no comments: laid out as the agents write it
		var laid bytes.Buffer
		if err := json.Indent(&laid, out, "", "  "); err != nil {
			return err
		}
		out = laid.Bytes()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fileutil.WriteWhole(path, append(bytes.TrimSpace(out), '\n'))
}

// Where each agent keeps its servers. Antigravity's app, editor and command line share one file.
func piConfig(home string) string { return filepath.Join(home, ".pi", "agent", "mcp.json") }
func antigravityConfig(home string) string {
	return filepath.Join(home, ".gemini", "config", "mcp_config.json")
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
		{ID: "antigravity", Name: "Antigravity", // its folder: Gemini CLI uses .gemini too
			Connected: hasAntigravityServer(antigravityConfig(home)),
			Available: exists(filepath.Dir(antigravityConfig(home)))},
		{ID: "pi", Name: "Pi",
			Connected: hasMCPServer(piConfig(home)),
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
	// The timeouts, in seconds, outlast a step handed to the user, 10 minutes at most: a call
	// gets 3 minutes in Antigravity and 1 in pi otherwise.
	case "antigravity":
		return addServer(antigravityConfig(home), map[string]any{"timeoutSeconds": 660})
	case "pi": // its tools load when needed
		return addServer(piConfig(home), map[string]any{"exposure": "deferred", "timeout": 660})
	}
	return nil
}
