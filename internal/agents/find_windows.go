package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"ucu/internal/fileutil"
)

// ucuCommand is how agents should start ucu: bin\ucu.exe, since UCU.exe has no console.
func ucuCommand() string {
	exe, _ := fileutil.Executable()
	return fileutil.CommandLine(exe)
}

// findProgram looks for a command on the user's search path as it is now: a program started
// before an agent was installed, as this daemon often is, still has the old one. Every way to
// install an agent's command line puts it there.
func findProgram(name string) string {
	path := os.Getenv("PATH")
	if env, err := windows.GetCurrentProcessToken().Environ(false); err == nil {
		for _, kv := range env {
			if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, "PATH") {
				path = v + ";" + path
			}
		}
	}
	for _, dir := range filepath.SplitList(path) {
		for _, ext := range []string{".exe", ".cmd"} { // an installer's, npm's
			if p := filepath.Join(dir, name+ext); filepath.IsAbs(p) && exists(p) {
				return p
			}
		}
	}
	return ""
}

// findClaude also looks where Claude Code's installer puts it: it leaves the search path to
// the user.
func findClaude() string {
	if p := findProgram("claude"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	if p := filepath.Join(home, ".local", "bin", "claude.exe"); exists(p) {
		return p
	}
	return ""
}

// findCodex reports whether Codex is installed: its folder, which it makes when it first
// runs, its command line, or its app, which can be there alone and not opened yet.
func findCodex() bool {
	home, _ := os.UserHomeDir()
	if exists(filepath.Dir(codexConfig(home))) || findProgram("codex") != "" {
		return true
	}
	return findCodexDesktop()
}

func findCodexDesktop() bool {
	// The user's packages, from the Store, OpenAI's installer or a file, those put there for
	// everyone on the computer included. The app's is OpenAI.Codex (2026-12-12).
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return false
	}
	defer k.Close()
	packages, _ := k.ReadSubKeyNames(-1)
	return slices.ContainsFunc(packages, func(name string) bool { return strings.HasPrefix(name, "OpenAI.Codex_") })
}

func runClaude(ctx context.Context, claude string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, claude, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = time.Second
	return cmd
}

func findSetupCodex() string {
	return findProgram("codex")
}

func setupCommand(ctx context.Context, executable string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}
