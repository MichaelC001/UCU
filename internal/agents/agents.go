// Package agents connects coding agents to UCU from its window: each gets an MCP server
// entry, only when the user clicks “接入”.
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
	Disabled  bool   `json:"disabled,omitempty"`
	Available bool   `json:"available"`
	// Connecting: the user clicked, and it is not done yet.
	Connecting    bool `json:"connecting"`
	ConnectFailed bool `json:"connectFailed,omitempty"`
	// Places are where it is installed, on a computer that has Linux systems too.
	Places []Place `json:"places,omitempty"`
}

var claudeConnectTimeout = 30 * time.Second

var (
	integrationsMu   sync.Mutex
	integrationsAt   time.Time
	integrationsLast []Agent
)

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

// connectedBy reports whether an agent's settings list ucu. Antigravity can also switch a
// server off and keep it in its file.
func connectedBy(id string, settings []byte) bool {
	if id == "codex" {
		doc, err := readCodexDocument(settings)
		return err == nil && doc.connected()
	}
	_, servers, _ := jsonServers(settings)
	raw, ok := servers[identity.Command]
	var entry struct{ Disabled bool }
	_ = json.Unmarshal(raw, &entry)
	return ok && !(id == "antigravity" && entry.Disabled)
}

func connected(id, path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && connectedBy(id, b)
}

// codexEntry is ucu's table in Codex's settings.
func codexEntry(command string) string {
	return fmt.Sprintf("\n[mcp_servers.%s]\ncommand = %q\nargs = [\"mcp\"]\n", identity.Command, command)
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// serverOptions are what an agent that keeps its servers as JSON is told besides how to
// start ucu. The timeouts, in seconds, outlast a step handed to the user, 10 minutes at
// most: a call gets 3 minutes in Antigravity and 1 in pi otherwise. Pi's tools load when
// needed.
var serverOptions = map[string]map[string]any{
	"antigravity": {"timeoutSeconds": 660},
	"pi":          {"exposure": "deferred", "timeout": 660},
}

// withServer lists ucu in a JSON config, starting it by command; what else the config holds
// stays, comments included. An entry already there keeps its own fields and is on again.
func withServer(settings []byte, id, command string) ([]byte, error) {
	cfg, servers, err := jsonServers(settings)
	if err != nil {
		return nil, err
	}
	entry := map[string]any{"command": command, "args": []string{"mcp"}}
	maps.Copy(entry, serverOptions[id])
	if raw, ok := servers[identity.Command]; ok {
		var own map[string]any
		if err := json.Unmarshal(raw, &own); err != nil {
			return nil, err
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
		return nil, err
	}
	if err := cfg.Patch(patch); err != nil {
		return nil, err
	}
	out := cfg.Pack()
	if cfg.IsStandard() { // no comments: laid out as the agents write it
		var laid bytes.Buffer
		if err := json.Indent(&laid, out, "", "  "); err != nil {
			return nil, err
		}
		out = laid.Bytes()
	}
	return append(bytes.TrimSpace(out), '\n'), nil
}

func settingsTarget(path string) (string, error) {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return path, nil
	}
	return filepath.EvalSymlinks(path)
}

// addServer is withServer for a file, made if it is not there.
func addServer(path, id string) error {
	path, err := settingsTarget(path)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if b, err = withServer(b, id, ucuCommand()); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fileutil.WriteWhole(path, b)
}

// Where each agent keeps its servers. Antigravity's app, editor and command line share one file.
func piConfig(home string) string { return filepath.Join(home, ".pi", "agent", "mcp.json") }
func antigravityConfig(home string) string {
	return filepath.Join(home, ".gemini", "config", "mcp_config.json")
}

// Dir is UCU's folder, where what takes long to find out is kept between runs.
var Dir string

// List reports each agent's state, re-read at most every few seconds.
func List() []Agent {
	integrationsMu.Lock()
	defer integrationsMu.Unlock()
	if time.Since(integrationsAt) >= 5*time.Second {
		integrationsLast = listHere()
		for i, a := range integrationsLast {
			integrationsLast[i] = elsewhere(a)
		}
		integrationsAt = time.Now()
	}
	out := slices.Clone(integrationsLast)
	for i := range out {
		id := out[i].ID
		if out[i].Connected {
			delete(connectFailed, id)
		}
		out[i].Connecting = connecting[id]
		out[i].ConnectFailed = connectFailed[id]
	}
	return out
}

// listHere reports the agents installed on the computer itself.
func listHere() []Agent {
	home, _ := os.UserHomeDir()
	codexSt := codexFileStatus(codexConfig(home))
	return []Agent{
		{ID: "claude", Name: "Claude Code",
			Connected: connected("claude", filepath.Join(home, ".claude.json")), Available: findClaude() != ""},
		{ID: "codex", Name: "Codex",
			Connected: codexSt == codexConnectedState,
			Disabled:  codexSt == codexDisabled,
			Available: findCodex()},
		{ID: "antigravity", Name: "Antigravity", // its folder: Gemini CLI uses .gemini too
			Connected: connected("antigravity", antigravityConfig(home)),
			Available: exists(filepath.Dir(antigravityConfig(home)))},
		{ID: "pi", Name: "Pi",
			Connected: connected("pi", piConfig(home)),
			Available: exists(filepath.Join(home, ".pi"))},
	}
}

// connectHere adds ucu to an agent installed on the computer itself.
func connectHere(id string) error {
	home, _ := os.UserHomeDir()
	switch id {
	case "claude":
		claude := findClaude()
		if claude == "" {
			return fmt.Errorf("claude not found")
		}
		ctx, cancel := context.WithTimeout(context.Background(), claudeConnectTimeout)
		defer cancel()
		cmd := runClaude(ctx, claude, "mcp", "add", "-s", "user", identity.Command, "--", ucuCommand(), "mcp")
		if out, err := cmd.CombinedOutput(); err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("claude mcp add timed out after %s", claudeConnectTimeout)
			}
			return fmt.Errorf("claude mcp add: %v %s", err, out)
		}
	case "codex":
		return connectLocalCodex(codexConfig(home))
	case "antigravity":
		return addServer(antigravityConfig(home), id)
	case "pi":
		return addServer(piConfig(home), id)
	}
	return nil
}
