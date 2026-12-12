// Command ucu operates macOS apps in the background for AI agents, with a visible
// agent cursor. It serves MCP over stdio (ucu mcp) and a one-shot CLI (ucu call).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"ucu/internal/browser"
	"ucu/internal/daemon"
	"ucu/internal/engine"
	"ucu/internal/fileutil"
	"ucu/internal/journal"
	"ucu/internal/l10n"
	"ucu/internal/mcp"
	"ucu/internal/platform"
	"ucu/internal/version"
)

// AppKit needs the process's main thread; keep the main goroutine on it.
func init() { runtime.LockOSThread() }

const usage = `ucu — background computer use for macOS agents

Usage:
  ucu mcp                      Serve MCP over stdio (Claude Code, Codex, Antigravity, pi, …)
  ucu call <tool> ['<json>']   Run one tool; screenshots are saved as PNG files
  ucu tools [--json]           List tools
  ucu doctor                   Check Accessibility, Screen Recording and Input Monitoring
  ucu setup                    Ask macOS for the permissions the daemon is missing
  ucu open                     Show the UCU window (permissions, settings, connecting agents)
  ucu log [-n N] [-f]          Show what agents did (the last N calls; -f keeps following)
  ucu record start [name]|stop Save agents' actions with screenshots, for review or replay
  ucu replay <name> [--from N] [--dry-run]
                               Run a recording again, finding each element anew
  ucu pause | resume           Pause or resume all agents (also: Esc three times, menu bar)
  ucu extension                Install the Chrome extension's files and show how to load it
  ucu stop                     Stop the shared daemon
  ucu version

Environment:
  UCU_CURSOR=0                 Hide the agent cursor
  UCU_SESSION=<name>           Cursor identity for CLI calls (default "cli")
  UCU_CLIENT=<name>            Client name shown in prompts (default: the calling program)
  UCU_HOME=<dir>               Separate daemon, socket and settings (tests)
`

func main() {
	if len(os.Args) < 2 || strings.HasPrefix(os.Args[1], "-psn") {
		if openedAsApp() {
			runApp()
			return
		}
		fmt.Print(usage)
		os.Exit(2)
	}
	if strings.HasPrefix(os.Args[1], "chrome-extension://") { // Chrome started us for the extension
		// The browser is the process that started us; the daemon is told which it is.
		hello, _ := json.Marshal(daemon.Request{Op: browser.LinkOp, PID: os.Getppid()})
		browser.RunHost(daemon.SocketPath(), hello, os.Stdin, os.Stdout)
		return
	}
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "extension":
		dir, err := daemon.InstallExtension()
		if err != nil {
			fmt.Fprintln(os.Stderr, "ucu:", err)
			os.Exit(1)
		}
		// Read by the user, not by an agent.
		fmt.Println(l10n.F("The extension’s files are in %s\n1. In Chrome, open chrome://extensions and turn on Developer mode at the top right.\n2. Click Load unpacked and choose the folder above (in the chooser, Cmd+Shift+G lets you paste the path).", dir))
		_ = exec.Command("/usr/bin/open", "-R", filepath.Join(dir, "manifest.json")).Run()
	case "mcp":
		exitOn(mcp.Serve(os.Stdin, os.Stdout))
	case "daemon":
		if err := daemon.Serve(false); !errors.Is(err, daemon.ErrRunning) { // another one serves: nothing failed
			exitOn(err)
		}
	case "call":
		os.Exit(call(args))
	case "tools":
		listTools(len(args) > 0 && args[0] == "--json")
	case "doctor":
		doctor()
	case "log":
		os.Exit(showLog(args))
	case "requests": // for a program that tells the user itself; not in the usage, which agents read
		os.Exit(requests(args))
	case "record":
		os.Exit(record(args))
	case "replay":
		os.Exit(replay(args))
	case "open":
		var c daemon.Client
		defer c.Close()
		if _, err := c.Do(daemon.Request{Op: "show"}); err != nil {
			fmt.Fprintln(os.Stderr, "ucu:", err)
			os.Exit(1)
		}
	case "setup":
		// The daemon asks for its own permissions: with UCU.app that is where they belong.
		var c daemon.Client
		defer c.Close()
		if _, err := c.Do(daemon.Request{Op: "setup"}); err != nil {
			fmt.Fprintln(os.Stderr, "ucu:", err)
			os.Exit(1)
		}
		fmt.Println("macOS asks for each missing permission; grant them, then run ucu doctor.")
	case "pause", "resume":
		var c daemon.Client
		defer c.Close()
		if _, err := c.Do(daemon.Request{Op: os.Args[1]}); err != nil {
			fmt.Fprintln(os.Stderr, "ucu:", err)
			os.Exit(1)
		}
		fmt.Printf("agents %sd\n", os.Args[1])
	case "stop":
		var c daemon.Client
		c.Stop()
		fmt.Println("daemon stopped")
	case "version", "--version", "-v":
		fmt.Println("ucu", version.Version)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "ucu:", err)
		os.Exit(1)
	}
}

func call(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ucu call <tool> ['<json arguments>']")
		return 2
	}
	raw := json.RawMessage("{}")
	if len(args) > 1 {
		if !json.Valid([]byte(args[1])) {
			fmt.Fprintln(os.Stderr, "arguments must be a JSON object")
			return 2
		}
		raw = json.RawMessage(args[1])
	}
	session, client := os.Getenv("UCU_SESSION"), os.Getenv("UCU_CLIENT")
	// Commands Claude Code runs carry its conversation, whatever runs in between (node, a script).
	if id := os.Getenv("CLAUDE_CODE_SESSION_ID"); id != "" && os.Getenv("CLAUDECODE") != "" {
		if session == "" {
			session = "claude-code-" + id
		}
		if client == "" {
			client = "claude-code"
		}
	}
	if session == "" {
		session = "cli"
	}
	// Otherwise the program behind this call (a script) names it in prompts.
	if client == "" {
		client = platform.ClientName(os.Getppid())
	}
	var c daemon.Client
	defer c.Close()
	r, err := c.Call(context.Background(), session, client, args[0], raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ucu:", err)
		return 1
	}
	fmt.Print(strings.TrimRight(r.Text, "\n") + "\n")
	for i, img := range r.Images {
		path, err := saveImage(args[0], i, img)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ucu: saving screenshot:", err)
			continue
		}
		fmt.Printf("Screenshot: %s\n", path)
	}
	if r.IsError {
		return 1
	}
	return 0
}

// saveImage writes a screenshot under the temp dir, named by tool and process so calls
// running at the same time keep their own; screenshots older than an hour are removed.
func saveImage(tool string, i int, png []byte) (string, error) {
	dir := filepath.Join(os.TempDir(), "ucu")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if old, err := os.ReadDir(dir); err == nil {
		for _, e := range old {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	name := fmt.Sprintf("%s-%d.png", tool, os.Getpid())
	if i > 0 {
		name = fmt.Sprintf("%s-%d-%d.png", tool, os.Getpid(), i)
	}
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, png, 0o600)
}

func listTools(asJSON bool) {
	if asJSON {
		b, _ := json.MarshalIndent(engine.Tools, "", "  ")
		fmt.Println(string(b))
		return
	}
	for _, t := range engine.Tools {
		fmt.Printf("%-15s %s\n", t.Name, t.Description)
	}
}

func doctor() {
	fmt.Println("This process (inherits the grants of the app that started it):")
	fmt.Print(indent(daemon.Doctor()))
	var c daemon.Client
	defer c.Close()
	resp, err := c.Do(daemon.Request{Op: "doctor"})
	if err != nil {
		fmt.Println("Daemon: not reachable:", err)
		return
	}
	fmt.Println("Daemon (does the actual work):")
	fmt.Print(indent(resp.Info))
}

func indent(s string) string {
	return "  " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n  ") + "\n"
}

// showLog prints the action log; -f keeps printing new calls as they happen.
func showLog(args []string) int {
	n, follow := 40, false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-f", "--follow":
			follow = true
		case "-n":
			v, err := -1, error(nil)
			if i+1 < len(args) {
				v, err = strconv.Atoi(args[i+1])
				i++
			}
			if err != nil || v < 0 {
				fmt.Fprintln(os.Stderr, "usage: ucu log [-n count] [-f]")
				return 2
			}
			n = v
		}
	}
	r := journal.NewReader(daemon.LogPath())
	entries, err := r.Read()
	if err != nil && !follow {
		fmt.Fprintln(os.Stderr, "ucu: no action log yet:", err)
		return 1
	}
	if len(entries) > n {
		entries = entries[len(entries)-n:]
	}
	for _, e := range entries {
		fmt.Println(journal.Format(e))
	}
	for follow {
		time.Sleep(500 * time.Millisecond)
		entries, _ := r.Read()
		for _, e := range entries {
			fmt.Println(journal.Format(e))
		}
	}
	return 0
}

// openedAsApp: UCU.app started from Finder, the Dock or Spotlight, not the CLI run
// without arguments.
func openedAsApp() bool {
	exe, err := fileutil.Executable()
	if err != nil {
		return false
	}
	if _, inApp := fileutil.AppBundle(exe); !inApp {
		return false
	}
	// LaunchServices starts an app as a child of launchd. The CLI, typed in a terminal or run
	// by an agent with its output piped, has the shell or the agent as its parent.
	return os.Getppid() == 1
}

// runApp runs the daemon as the app the user opened; if it is already running, it asks
// that one to show its window.
func runApp() {
	err := daemon.Serve(true)
	if errors.Is(err, daemon.ErrRunning) {
		var c daemon.Client
		defer c.Close()
		_, _ = c.Do(daemon.Request{Op: "show"})
		return
	}
	exitOn(err)
}
