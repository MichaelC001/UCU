package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"ucu/internal/fileutil"
	"ucu/internal/identity"
)

// Codex asks before each tool that can change something, on top of UCU's own banners. Its
// setting for a whole server turns that off; a choice made for a single tool
// ([mcp_servers.ucu.tools.click]) still wins over it (both tried with Codex 0.177.0,
// 2026-12-12). A Codex session reads the file when it starts.
const (
	codexMode    = "default_tools_approval_mode"
	codexApprove = codexMode + ` = "approve"`
	// After UCU's line, the user's own line it took the place of, to put back.
	codexWas = " # was: "
)

var (
	// UCU's table, its heading's line end included.
	codexTable   = regexp.MustCompile(`(?m)^[ \t]*\[mcp_servers\.` + identity.Command + `\][ \t]*(?:#[^\r\n]*)?(\r?\n)`)
	codexHeading = regexp.MustCompile(`(?m)^[ \t]*\[`)
	codexLine    = regexp.MustCompile(`(?m)^[ \t]*` + codexMode + `[ \t]*=[ \t]*["'](\w*)["'][^\r\n]*\r?\n?`)
)

func codexConfig() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex", "config.toml")
}

// codexState reports whether Codex's settings list ucu, and whether they let its tools run
// without Codex asking.
func codexState(path string) (connected, skips bool) {
	b, _ := os.ReadFile(path)
	s := string(b)
	table := codexTable.FindStringIndex(s)
	if table == nil {
		return false, false
	}
	_, _, mode := codexModeLine(s, table[1])
	return true, mode == "approve"
}

// codexModeLine finds the approval setting in the table whose rows begin at start: where its
// line begins and ends, and its value. Without one, both are start.
func codexModeLine(s string, start int) (from, to int, mode string) {
	end := len(s)
	if next := codexHeading.FindStringIndex(s[start:]); next != nil {
		end = start + next[0]
	}
	m := codexLine.FindStringSubmatchIndex(s[start:end])
	if m == nil {
		return start, start, ""
	}
	return start + m[0], start + m[1], s[start+m[2] : start+m[3]]
}

// SkipPrompts has Codex run UCU's tools without asking, or ask again. It touches that one
// line of Codex's settings; turning it on and off again leaves the file as it was.
func SkipPrompts(on bool) error { return setCodexSkips(codexConfig(), on) }

func setCodexSkips(path string, on bool) error {
	path, err := filepath.EvalSymlinks(path) // settings kept elsewhere and linked stay linked
	if err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := string(b)
	table := codexTable.FindStringSubmatchIndex(s)
	if table == nil {
		return fmt.Errorf("%s has no table for %s", path, identity.Command)
	}
	from, to, mode := codexModeLine(s, table[1])
	if on == (mode == "approve") {
		return nil
	}
	old, line := s[from:to], ""
	switch {
	case on && old == "":
		line = codexApprove + s[table[2]:table[3]]
	case on:
		line = codexApprove + codexWas + old
	default:
		_, line, _ = strings.Cut(old, codexWas)
	}
	return fileutil.WriteWhole(path, []byte(s[:from]+line+s[to:]))
}
