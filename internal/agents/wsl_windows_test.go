package agents

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The real WSL: reading, connecting, and starting ucu.exe from Linux by what was written. It
// all happens in a home folder of its own; the user's settings there are not read. UCU must
// be installed, and a system already running: the test starts none.
func TestConnectWSL(t *testing.T) {
	exe := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "UCU", "bin", "ucu.exe")
	if !exists(exe) {
		t.Skip("UCU is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	all := linuxSystems()
	systems := runningSystems(ctx, all)
	t.Logf("installed %v, running %v", all, systems)
	if len(systems) == 0 {
		t.Skip("no Linux system is running")
	}
	for _, name := range systems {
		t.Run(name, func(t *testing.T) { connectInTrial(ctx, t, name, exe) })
	}
}

func connectInTrial(ctx context.Context, t *testing.T, name, exe string) {
	real := shellIn(name)
	must := func(sh linuxShell, script string) string {
		t.Helper()
		out, err := sh(ctx, script)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	// The home has the claude the user has, by a link, and what a shell reads to find it.
	home := strings.TrimSpace(must(real, asUser+`
home=$(mktemp -d /tmp/ucu-trial.XXXXXX) && cd "$home" && mkdir -p bin .codex .pi/agent .gemini/config || exit 1
if c=$(command -v claude); then ln -s "$(readlink -f "$c")" bin/claude; fi
echo 'PATH=$HOME/bin:$PATH' | tee .profile >.zprofile
printf 'model = "x"\n' >.codex/config.toml; chmod 640 .codex/config.toml
printf '{"mcpServers":{"other":{"command":"x"}}}' >.pi/agent/mcp.json
printf '%s' "$home"
`))
	if !strings.HasPrefix(home, "/tmp/ucu-trial.") {
		t.Fatalf("the trial's home is %q", home)
	}
	defer real(ctx, "rm -rf "+quoted(home))
	sh := func(ctx context.Context, script string) ([]byte, error) {
		return real(ctx, "unset CODEX_HOME CLAUDE_CONFIG_DIR; export HOME="+quoted(home)+"; cd\n"+script)
	}

	start := time.Now()
	s, err := readLinux(ctx, sh)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("read in %v: installed %v, Codex' folder %s", time.Since(start), s.has, s.codex)
	for id := range s.has {
		start := time.Now()
		if err := connectLinux(ctx, sh, s, id, exe, `C:\none`); err != nil {
			t.Errorf("%s: %v", id, err)
		}
		t.Logf("%s connected in %v", id, time.Since(start))
	}
	after, err := readLinux(ctx, sh)
	if err != nil {
		t.Fatal(err)
	}
	for id, at := range after.seats(`C:\none`) {
		if at.Installed && !at.Connected {
			t.Errorf("%s is not connected: %s", id, after.files[id])
		}
	}
	t.Logf("modes and owners:\n%s", must(sh, "ls -ln .codex/config.toml .pi/agent/mcp.json .gemini/config/mcp_config.json; id -u"))
	if !strings.HasPrefix(string(after.files["codex"]), "model = \"x\"\n") || !strings.Contains(string(after.files["pi"]), `"other"`) {
		t.Errorf("lost what was there: %s %s", after.files["codex"], after.files["pi"])
	}

	// What an agent there does with the entry.
	const talk = `{ printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"ucu-trial","version":"1"}}}' ` +
		`'{"jsonrpc":"2.0","method":"notifications/initialized"}' '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'; sleep 5; } | `
	lists := func(how, command string) {
		t.Helper()
		out := must(sh, asUser+"PATH=$all; "+talk+command+" 2>/dev/null\n")
		first, _, _ := strings.Cut(out, "\n")
		if !json.Valid([]byte(first)) || !strings.Contains(out, `"get_app_state"`) {
			t.Errorf("%s: answered %.500q", how, out)
		}
	}
	var pi struct {
		MCPServers map[string]struct{ Command string } `json:"mcpServers"`
	}
	_ = json.Unmarshal(after.files["pi"], &pi)
	lists("by the Linux path", quoted(pi.MCPServers["ucu"].Command)+" mcp")

	// A Codex there that uses the folder of Windows' Codex.
	shared, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(shared, "config.toml")
	if err := os.WriteFile(config, []byte("model = \"x\"\n"+codexEntry(exe)), 0o600); err != nil {
		t.Fatal(err)
	}
	must(sh, "echo \"export CODEX_HOME='$(wslpath -u "+quoted(shared)+")'\" | tee -a .profile >>.zprofile\n")
	if s, err = readLinux(ctx, sh); err != nil {
		t.Fatal(err)
	}
	if !s.sharesCodex(shared) {
		t.Fatalf("the shared folder %s is read as %s", shared, s.codex)
	}
	if err := connectLinux(ctx, sh, s, "codex", exe, shared); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(config)
	t.Logf("shared: %s", b)
	lists("through cmd.exe", "cmd.exe /d /c "+quoted(exe)+" mcp")
}
