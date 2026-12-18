package agents

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"ucu/internal/identity"
)

// Agents installed in a Linux system of WSL's have settings of their own, in a home Windows
// programs do not share. They start ucu.exe by its Linux path, which WSL runs as the Windows
// program it is. All reading and writing there is done by a shell script run as the
// system's own user, so what it makes belongs to that user and what is there keeps its
// owner and mode; tests run the same scripts in a folder of their own.

// linuxAgent is an agent in a Linux system: a test of being installed, and its settings
// file, both for the script of readLinux.
type linuxAgent struct{ id, has, file string }

var linuxAgents = []linuxAgent{
	{"claude", `command -v claude`, `${CLAUDE_CONFIG_DIR:-$HOME}/.claude.json`},
	{"codex", `[ -d "$codex" ] || command -v codex`, `$codex/config.toml`},
	{"antigravity", `[ -d "$HOME/.gemini/config" ] || command -v antigravity || command -v agy`, `$HOME/.gemini/config/mcp_config.json`},
	{"pi", `[ -d "$HOME/.pi" ] || command -v pi`, `$HOME/.pi/agent/mcp.json`},
}

// seat is an agent in one Linux system, as last seen.
type seat struct {
	Installed bool `json:"installed"`
	Connected bool `json:"connected"`
	Disabled  bool `json:"disabled,omitempty"`
}

// linuxShell runs a script in a Linux system, as its user, and returns what it prints.
type linuxShell func(ctx context.Context, script string) ([]byte, error)

// Exit codes of the scripts, and what they mean.
const (
	exitNoInterop = 41
	exitChanged   = 42
)

var linuxErrors = map[int]string{
	exitNoInterop: "it starts no Windows programs",
	exitChanged:   "the agent's settings changed meanwhile",
}

// asUser is how every script begins. The user's own shell says where commands are and where
// they moved an agent's settings (CODEX_HOME): npm's folder is often known to it alone.
// Commands on Windows' drives are left out, since WSL puts Windows' PATH behind its own, and
// the codex found there would be the Windows one.
const asUser = `
shell=$(getent passwd "$(id -u)" 2>/dev/null | cut -d: -f7)
[ -x "$shell" ] || shell=${SHELL:-/bin/sh}
said=$("$shell" -lic 'printf "\n@@1%s\n@@2%s\n@@3%s\n" "$PATH" "$CODEX_HOME" "$CLAUDE_CONFIG_DIR"' </dev/null 2>/dev/null)
part() { printf '%s\n' "$said" | sed -n "s/^@@$1//p" | tail -n 1; }
drives=$(dirname "$(wslpath -u 'C:\' 2>/dev/null)" 2>/dev/null)
all=$(part 1)
PATH=$(printf '%s' "${all:-$PATH}" | tr ':' '\n' | grep -Ev "^${drives%/}/[a-z](/|\$)" | paste -sd: -)
export PATH
codex=$(part 2); codex=${codex:-$HOME/.codex}
CLAUDE_CONFIG_DIR=$(part 3)
if [ -n "$CLAUDE_CONFIG_DIR" ]; then export CLAUDE_CONFIG_DIR; else unset CLAUDE_CONFIG_DIR; fi
`

func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// linuxSystem is what readLinux found.
type linuxSystem struct {
	files map[string][]byte // agent -> its settings, nil for none
	has   map[string]bool
	codex string // the Codex folder as Windows names it
}

func readLinux(ctx context.Context, sh linuxShell) (linuxSystem, error) {
	script := asUser + `printf 'codex %s\n' "$(wslpath -w "$(readlink -f "$codex")" 2>/dev/null)"` + "\n"
	for _, a := range linuxAgents {
		script += "if " + a.has + " >/dev/null 2>&1; then echo has " + a.id + "; fi\n" +
			`f="` + a.file + `"; if [ -f "$f" ]; then printf 'file ` + a.id + ` %s\n' "$(base64 <"$f" | tr -d '\n')"; fi` + "\n"
	}
	out, err := sh(ctx, script+"echo end\n")
	if err != nil {
		return linuxSystem{}, err
	}
	s := linuxSystem{files: map[string][]byte{}, has: map[string]bool{}}
	for line := range strings.Lines(string(out)) {
		word, rest, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		switch word {
		case "codex":
			s.codex = rest
		case "has":
			s.has[rest] = true
		case "file":
			id, text, _ := strings.Cut(rest, " ")
			if s.files[id], err = base64.StdEncoding.DecodeString(text); err != nil {
				return s, err
			}
		case "end":
			return s, nil
		}
	}
	return s, errors.New("the Linux system's answer was cut short")
}

// seats is each agent's state. winCodex is Windows' own Codex folder.
func (s linuxSystem) seats(winCodex string) map[string]seat {
	out := map[string]seat{}
	for _, a := range linuxAgents {
		if a.id == "codex" {
			var st codexConnection
			if doc, err := readCodexDocument(s.files[a.id]); err == nil {
				st = doc.status(s.sharesCodex(winCodex))
			}
			out[a.id] = seat{Installed: s.has[a.id], Connected: st == codexConnectedState, Disabled: st == codexDisabled}
			continue
		}
		out[a.id] = seat{Installed: s.has[a.id], Connected: connectedBy(a.id, s.files[a.id])}
	}
	return out
}

func (s linuxSystem) sharesCodex(winCodex string) bool {
	return s.codex != "" && strings.EqualFold(s.codex, winCodex)
}

// connectLinux adds ucu to an agent in a Linux system. exe is ucu.exe as Windows names it.
func connectLinux(ctx context.Context, sh linuxShell, s linuxSystem, id, exe, winCodex string) error {
	// The path agents there start ucu by, tried before it is written anywhere: a system may be
	// set to run no Windows programs.
	ready := asUser + `ucu=$(wslpath -u ` + quoted(exe) + `) && "$ucu" version </dev/null >/dev/null 2>&1 || exit ` + strconv.Itoa(exitNoInterop) + "\n"
	run := func(script string) ([]byte, error) { return sh(ctx, ready+script) }
	var agent linuxAgent
	for _, a := range linuxAgents {
		if a.id == id {
			agent = a
		}
	}
	old := s.files[id]
	switch id {
	case "claude":
		// Claude Code's own command: it may be running, and writes this file as it works. Eight
		// of these at once lost nothing (2.1.345, 2026-12-12).
		_, err := run(`claude mcp add -s user ` + identity.Command + ` -- "$ucu" mcp </dev/null 1>&2` + "\n")
		return err
	case "codex":
		if s.sharesCodex(winCodex) {
			return shareCodex(ctx, sh, exe, winCodex)
		}
		doc, err := readCodexDocument(old)
		if err != nil {
			return err
		}
		if doc.table(serverKey) != nil {
			return nil
		}
		out, err := run(`printf '%s' "$ucu"` + "\n")
		if err != nil {
			return err
		}
		entry := newlines(old, codexEntry(string(out))+codexApprovalLine+"\n")
		return writeLinux(ctx, sh, agent, old, append(bytes.Clone(old), entry...))
	}
	out, err := run(`printf '%s' "$ucu"` + "\n")
	if err != nil {
		return err
	}
	changed, err := withServer(old, id, string(out))
	if err != nil {
		return err
	}
	return writeLinux(ctx, sh, agent, old, changed)
}

// writeLinux puts an agent's settings in place, unless they changed since they were read. The
// replacement is staged beside the resolved target so a full filesystem leaves it intact.
func writeLinux(ctx context.Context, sh linuxShell, a linuxAgent, old, text []byte) error {
	if a.id == "codex" {
		if _, err := readCodexDocument(text); err != nil {
			return err
		}
	}
	enc := base64.StdEncoding.EncodeToString
	_, err := sh(ctx, asUser+`f="`+a.file+`"
if [ -L "$f" ]; then f=$(realpath "$f") && [ -f "$f" ] || exit 1; fi
dir=$(dirname "$f") && mkdir -p "$dir" || exit 1
new=$(mktemp "$dir/.ucu.XXXXXXXX") || exit 1
was=""
trap 'rm -f "$new" "$was"' EXIT
was=$(mktemp) || exit 1
base64 -d >"$was" <<'END' || exit 1
`+enc(old)+`
END
base64 -d >"$new" <<'END' || exit 1
`+enc(text)+`
END
if [ -e "$f" ]; then
  [ -f "$f" ] && [ -w "$f" ] || exit 1
  case $(uname) in
    Darwin) metadata() { stat -f '%u:%g %Lp %l' "$1"; } ;;
    *) metadata() { stat -c '%u:%g %a %h' "$1"; } ;;
  esac
  info=$(metadata "$f") || exit 1
  set -- $info
  [ "$3" = 1 ] || exit 1
  owner=$(metadata "$new") || exit 1
  [ "${owner%% *}" = "$1" ] || chown "$1" "$new" || exit 1
  chmod "$2" "$new" || exit 1
  [ "$(metadata "$new")" = "$info" ] || exit 1
  cmp -s "$f" "$was" || exit `+strconv.Itoa(exitChanged)+`
else
  [ ! -s "$was" ] || exit `+strconv.Itoa(exitChanged)+`
fi
mv -f "$new" "$f"
`)
	return err
}

// A Codex in WSL that was told to use Windows' Codex folder (OpenAI's guide shows how) reads
// the one entry both have, and a path of either system does not start in the other. Windows'
// command processor is found by name in both, and starts ucu.exe by its Windows path.
const sharedCodexStart = `command = "cmd.exe"`

func sharedCodex(server codexDocument) bool {
	args, _ := server["args"].([]any)
	if server["command"] != "cmd.exe" || len(args) != 4 || args[0] != "/d" || args[1] != "/c" || args[3] != "mcp" {
		return false
	}
	exe, _ := args[2].(string)
	return strings.EqualFold(filepath.Base(strings.ReplaceAll(exe, "\\", "/")), "ucu.exe")
}

func shareCodex(ctx context.Context, sh linuxShell, exe, winCodex string) error {
	out, err := sh(ctx, asUser+`PATH=$all; cd "$HOME"; cmd.exe /d /c `+quoted(exe)+" version </dev/null 2>/dev/null\n")
	if err != nil {
		return err
	}
	// MCP speaks over the output, so nothing else may be printed there.
	if said := strings.TrimSpace(string(out)); !strings.HasPrefix(said, "ucu ") || strings.Contains(said, "\n") {
		return fmt.Errorf("starting ucu.exe through cmd.exe printed %.200q", said)
	}
	path := filepath.Join(winCodex, "config.toml")
	b, err := readCodexSettings(path)
	if err != nil {
		return err
	}
	own := newlines(b, codexEntry(exe))
	shared := newlines(b, sharedCodexEntry(exe))
	doc, err := readCodexDocument(b)
	if err != nil {
		return err
	}
	server := doc.table(serverKey)
	if sharedCodex(server) {
		return nil
	}
	next := replaceBytes(b, len(b), len(b), shared)
	if server != nil {
		if server["command"] != exe || !reflect.DeepEqual(server["args"], []any{"mcp"}) || !bytes.Contains(b, []byte(own)) {
			return errors.New("Codex's settings name ucu in another way; they were left alone")
		}
		next = bytes.Replace(b, []byte(own), []byte(shared), 1)
		server["command"] = "cmd.exe"
		server["args"] = []any{"/d", "/c", exe, "mcp"}
		after, err := readCodexDocument(next)
		if err != nil || !reflect.DeepEqual(doc, after) {
			return errors.New("could not isolate UCU's Codex entry")
		}
	}
	return writeCodexSettings(path, b, next)
}

func sharedCodexEntry(exe string) string {
	return fmt.Sprintf("\n[mcp_servers.%s]\n%s\nargs = [\"/d\", \"/c\", %q, \"mcp\"]\n", identity.Command, sharedCodexStart, exe)
}
