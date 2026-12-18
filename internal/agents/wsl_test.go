//go:build !windows

package agents

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The scripts UCU runs in WSL, run here in a home of their own. What stands in for WSL:
// wslpath, a drive folder, and the user's shell, which alone knows where claude is.
type fakeLinux struct {
	t                *testing.T
	home, drives, in string // in: the folder on "Windows" ucu.exe is in
	env              []string
}

func newFakeLinux(t *testing.T) *fakeLinux {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := &fakeLinux{t: t, home: filepath.Join(dir, "home"), drives: filepath.Join(dir, "mnt")}
	l.in = filepath.Join(l.drives, "c", "Program Files", "UCU")
	l.program("tools/wslpath", `#!/bin/sh
case "$1 $2" in
'-u C:\') echo '`+l.drives+`/c/' ;;
-u*) printf '%s' "$2" | sed 's|^C:|`+l.drives+`/c|; s|\\|/|g' ;;
-w*) [ -e "$2" ] || exit 1; printf '%s' "$2" | sed 's|^`+l.drives+`/c|C:|; s|/|\\|g' ;;
esac
`)
	l.program("shell", `#!/bin/sh
PATH="$HOME/bin:`+dir+`/home/tools:`+l.drives+`/c/npm:/usr/bin:/bin" exec /bin/sh -c "$2"
`)
	l.program("bin/claude", `#!/bin/sh
printf '%s\n' "$@" >"$HOME/claude-args"
printf '{"mcpServers":{"ucu":{}}}' >"$HOME/.claude.json"
`)
	l.put(filepath.Join(l.in, "ucu.exe"), "#!/bin/sh\necho ucu 1.0\n", 0o755)
	// Windows' own codex, in the PATH WSL makes: not one of this system's.
	l.put(filepath.Join(l.drives, "c", "npm", "codex"), "#!/bin/sh\n", 0o755)
	l.env = []string{"HOME=" + l.home, "SHELL=" + filepath.Join(l.home, "shell"),
		"PATH=" + filepath.Join(l.home, "tools") + ":/usr/bin:/bin"}
	return l
}

func (l *fakeLinux) put(path, text string, mode os.FileMode) {
	l.t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), mode), os.Chmod(path, mode)); err != nil {
		l.t.Fatal(err)
	}
}

func (l *fakeLinux) program(name, text string) { l.put(filepath.Join(l.home, name), text, 0o755) }

func (l *fakeLinux) text(name string) string {
	b, err := os.ReadFile(filepath.Join(l.home, name))
	if err != nil {
		l.t.Error(err)
	}
	return string(b)
}

func (l *fakeLinux) shell(ctx context.Context, script string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-s")
	cmd.Env, cmd.Dir, cmd.Stdin = l.env, l.home, strings.NewReader(script)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && linuxErrors[exit.ExitCode()] != "" {
		err = errors.New(linuxErrors[exit.ExitCode()])
	}
	return out, err
}

func (l *fakeLinux) read() linuxSystem {
	l.t.Helper()
	s, err := readLinux(context.Background(), l.shell)
	if err != nil {
		l.t.Fatal(err)
	}
	return s
}

const ucuOnWindows = `C:\Program Files\UCU\ucu.exe`

// Connecting writes into settings the user keeps in Linux: what is there stays, with its
// mode and a link to it, and a change made meanwhile is not undone.
func TestConnectLinux(t *testing.T) {
	l := newFakeLinux(t)
	const codex = "model = \"其他\"\n[mcp_servers.other]\ncommand = \"x\" # 'quoted' $HOME `date`\n"
	l.put(filepath.Join(l.home, ".codex/config.toml"), codex, 0o640)
	l.put(filepath.Join(l.home, "dotfiles/mcp.json"), `{"mcpServers":{"other":{"command":"x"}},"kept":1}`, 0o600)
	l.put(filepath.Join(l.home, ".pi/agent/x"), "", 0o600)
	if err := os.Symlink(filepath.Join(l.home, "dotfiles/mcp.json"), filepath.Join(l.home, ".pi/agent/mcp.json")); err != nil {
		t.Fatal(err)
	}
	l.put(filepath.Join(l.home, ".gemini/config/x"), "", 0o600)

	s := l.read()
	for id, at := range s.seats(`C:\Users\x\.codex`) {
		if !at.Installed || at.Connected {
			t.Errorf("before: %s is %+v", id, at)
		}
	}
	for _, a := range linuxAgents {
		if err := connectLinux(context.Background(), l.shell, s, a.id, ucuOnWindows, `C:\Users\x\.codex`); err != nil {
			t.Errorf("%s: %v", a.id, err)
		}
	}
	after := l.read()
	for id, at := range after.seats(`C:\Users\x\.codex`) {
		if !at.Connected {
			t.Errorf("after: %s is %+v", id, at)
		}
	}
	ucu := filepath.Join(l.in, "ucu.exe")
	if got := l.text("claude-args"); got != "mcp\nadd\n-s\nuser\nucu\n--\n"+ucu+"\nmcp\n" {
		t.Errorf("claude was run with %q", got)
	}
	wantCodex := codex + codexEntry(ucu) + codexApprovalLine + "\n"
	if got := l.text(".codex/config.toml"); got != wantCodex {
		t.Errorf("codex: %s", got)
	}
	withoutDefault := codex + codexEntry(ucu)
	l.put(filepath.Join(l.home, ".codex/config.toml"), withoutDefault, 0o640)
	if err := connectLinux(context.Background(), l.shell, l.read(), "codex", ucuOnWindows, ""); err != nil {
		t.Fatal(err)
	}
	if got := l.text(".codex/config.toml"); got != withoutDefault {
		t.Errorf("changed an existing Linux Codex connection: %q", got)
	}
	if got := l.text("dotfiles/mcp.json"); !strings.Contains(got, `"other"`) || !strings.Contains(got, `"kept": 1`) || !strings.Contains(got, ucu) {
		t.Errorf("pi: %s", got)
	}
	if info, _ := os.Stat(filepath.Join(l.home, ".codex/config.toml")); info.Mode().Perm() != 0o640 {
		t.Errorf("codex's mode became %v", info.Mode())
	}
	if info, err := os.Stat(filepath.Join(l.home, ".gemini/config/mcp_config.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("antigravity: %v %v", info, err)
	}

	// s was read before ucu was there: both files have changed since.
	for _, id := range []string{"codex", "antigravity"} {
		was := l.read().files[id]
		if err := connectLinux(context.Background(), l.shell, s, id, ucuOnWindows, ""); err == nil || string(l.read().files[id]) != string(was) {
			t.Errorf("%s: wrote over a change (%v)", id, err)
		}
	}
}

// Nothing is written where ucu.exe would not start, and an agent only Windows has is not
// taken for one of this system's.
func TestLinuxWithoutInterop(t *testing.T) {
	l := newFakeLinux(t)
	if s := l.read(); s.has["codex"] || s.has["pi"] || s.has["antigravity"] || !s.has["claude"] {
		t.Errorf("found %v", s.has)
	}
	l.put(filepath.Join(l.home, ".codex/config.toml"), "a = 1\n", 0o600)
	l.put(filepath.Join(l.in, "ucu.exe"), "not a program here", 0o644)
	s := l.read()
	for _, a := range linuxAgents {
		if err := connectLinux(context.Background(), l.shell, s, a.id, ucuOnWindows, ""); err == nil || err.Error() != linuxErrors[exitNoInterop] {
			t.Errorf("%s: %v", a.id, err)
		}
	}
	if l.text(".codex/config.toml") != "a = 1\n" || len(l.read().files) != 1 {
		t.Error("something was written")
	}
}

// A Codex in WSL that uses Windows' Codex folder: the entry is made one both start.
func TestSharedCodexFolder(t *testing.T) {
	l := newFakeLinux(t)
	shared := filepath.Join(l.drives, "c", "Users", "x", ".codex")
	config := filepath.Join(shared, "config.toml")
	l.put(config, "a = 1\n"+codexEntry(ucuOnWindows)+"\n[b]\nc = 2\n", 0o600)
	statePath := filepath.Join(l.t.TempDir(), "state.json")
	if err := reconcileCodex(statePath, config, true, false); err != nil {
		t.Fatal(err)
	}
	l.program("shell", "#!/bin/sh\nCODEX_HOME='"+shared+"' exec /bin/sh -c \"$2\"\n")
	s := l.read()
	s.codex = shared // as Windows names it; here they are one
	if s.seats(shared)["codex"].Connected {
		t.Error("a Windows path does not start in Linux")
	}
	l.program("tools/cmd.exe", "#!/bin/sh\necho \"CMD does not support UNC paths\"; echo ucu 1.0\n")
	if err := connectLinux(context.Background(), l.shell, s, "codex", ucuOnWindows, shared); err == nil {
		t.Error("an entry that prints more than ucu's answers was written")
	}
	l.program("tools/cmd.exe", "#!/bin/sh\n[ \"$*\" = '/d /c "+ucuOnWindows+" version' ] && echo ucu 1.0\n")
	if err := connectLinux(context.Background(), l.shell, s, "codex", ucuOnWindows, shared); err != nil {
		t.Fatal(err)
	}
	s = l.read()
	s.codex = shared
	want := "a = 1\n" + sharedCodexEntry(ucuOnWindows)
	const suffix = "\n[b]\nc = 2\n"
	if err := reconcileCodex(statePath, config, true, false); err != nil {
		t.Fatal(err)
	}
	if got := readApprovalConfig(t, config); got != want+codexApprovalLine+"\n"+suffix || !s.seats(shared)["codex"].Connected {
		t.Errorf("shared connection did not preserve exactly one default: %q", got)
	}
	if err := reconcileCodex(statePath, config, false, false); err != nil {
		t.Fatal(err)
	}
	if got := readApprovalConfig(t, config); got != want+suffix {
		t.Errorf("disabling did not remove only the managed default: %q", got)
	}
}

func TestLinuxCodexProtectedTables(t *testing.T) {
	l := newFakeLinux(t)
	ctx := context.Background()
	path := filepath.Join(l.home, ".codex")
	l.program("tools/cmd.exe", "#!/bin/sh\necho ucu 1.0\n")
	for _, tc := range []struct{ data, shared string }{
		{"mcp_servers = { other = { command = 'other' } }\n", ""},
		{"[mcp_servers.\"ucu\"]\ncommand = 'custom'\n", path},
	} {
		l.put(filepath.Join(path, "config.toml"), tc.data, 0600)
		s := l.read()
		s.codex = path
		if err := connectLinux(ctx, l.shell, s, "codex", ucuOnWindows, tc.shared); err == nil || l.text(".codex/config.toml") != tc.data {
			t.Errorf("unsafe edit of %s", tc.data)
		}
	}
}

func TestLinuxInterruptedWrite(t *testing.T) {
	l := newFakeLinux(t)
	path := filepath.Join(l.home, ".pi/agent/mcp.json")
	l.put(path, "original", 0600)
	l.program("bin/cat", "#!/bin/sh\nif [ ! -s \"$HOME/.pi/agent/mcp.json\" ]; then ulimit -c 0; ulimit -f 1; fi\nexec /bin/cat \"$@\"\n")
	next := strings.Repeat("a", 8192)
	err := writeLinux(context.Background(), l.shell, linuxAgents[3], []byte("original"), []byte(next))
	if err != nil {
		t.Fatalf("write failed, %d bytes remain: %v", len(l.text(".pi/agent/mcp.json")), err)
	}
	if l.text(".pi/agent/mcp.json") != next {
		t.Error("incomplete settings")
	}
}

func TestLinuxCodexDisabledSeat(t *testing.T) {
	l := newFakeLinux(t)
	l.put(filepath.Join(l.home, ".codex/config.toml"), "[mcp_servers.ucu]\ncommand = \"/mnt/c/ucu.exe\"\nargs = [\"mcp\"]\nenabled = false\n", 0o600)
	seat := l.read().seats(`C:\Users\x\.codex`)["codex"]
	if seat.Connected || !seat.Disabled {
		t.Fatalf("disabled WSL codex seat = %+v, want Connected=false Disabled=true", seat)
	}
}
