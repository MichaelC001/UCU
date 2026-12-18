package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ucu/internal/fileutil"
	"ucu/internal/identity"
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

func findCodex() bool {
	home, _ := os.UserHomeDir()
	path := codexConfig(home)
	return path != "" && exists(filepath.Dir(path))
}

func runClaude(ctx context.Context, claude string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, claude, args...)
	cmd.Env = append(os.Environ(), "PATH="+searchPath())
	cmd.WaitDelay = time.Second
	return cmd
}

// Only a computer with Windows has the same agents in other systems as well (wsl.go).
func elsewhere(a Agent) Agent       { return a }
func connectElsewhere(string) error { return nil }
func lookElsewhere()                {}
