package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The user's own Codex settings are rewritten here: turning the option on and off again
// must leave every byte as it was, and while on only one line may differ.
func TestCodexSkipsPromptsAndBack(t *testing.T) {
	rest := `# mine
model = "gpt-6" # fast

[mcp_servers.other]
command = "other"
default_tools_approval_mode = "approve"

`
	tools := `
[mcp_servers.ucu.tools.click]
approval_mode = "prompt"  # asked for

[tui]
theme   =   'x'`
	for name, content := range map[string]string{
		"as UCU writes it":                   rest + "[mcp_servers.ucu]\ncommand = \"ucu\"\nargs = [\"mcp\"]\n",
		"more after it":                      rest + "  [mcp_servers.ucu]  # computer use\ncommand = \"ucu\"\nargs = [\"mcp\"]\n" + tools,
		"the user's own value":               rest + "[mcp_servers.ucu]\ncommand = \"ucu\"\n  default_tools_approval_mode = 'writes' # for now\nargs = [\"mcp\"]\n" + tools,
		"their value at the end of the file": rest + "[mcp_servers.ucu]\ncommand = \"ucu\"\ndefault_tools_approval_mode = \"prompt\"",
	} {
		for _, content := range []string{content, strings.ReplaceAll(content, "\n", "\r\n")} {
			dir := t.TempDir()
			path, real := filepath.Join(dir, "config.toml"), filepath.Join(dir, "dotfiles.toml")
			if err := os.WriteFile(real, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, path); err != nil {
				t.Skip(err) // Windows without developer mode
			}
			if connected, skips := codexState(path); !connected || skips {
				t.Fatalf("%s: before: connected %v, skips %v", name, connected, skips)
			}
			for range 2 { // asking again for what is already so changes nothing
				if err := setCodexSkips(path, true); err != nil {
					t.Fatal(err)
				}
			}
			on, _ := os.ReadFile(real)
			if _, skips := codexState(path); !skips || otherLines(string(on)) != otherLines(content) {
				t.Errorf("%s: on:\n%s", name, on)
			}
			for range 2 {
				if err := setCodexSkips(path, false); err != nil {
					t.Fatal(err)
				}
			}
			if off, _ := os.ReadFile(real); string(off) != content {
				t.Errorf("%s: off again:\n%q\nwant\n%q", name, off, content)
			}
			if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("%s: the link to the settings is gone", name)
			}
		}
	}
}

// otherLines is the file without the lines that set the approval of a whole server's tools.
func otherLines(s string) string {
	var out []string
	for _, l := range strings.SplitAfter(s, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), codexMode) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "")
}
