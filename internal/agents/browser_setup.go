package agents

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// BrowserInstaller is a local command line that is already connected to UCU.
type BrowserInstaller struct {
	Name           string
	id, executable string
}

func BrowserInstallers() []BrowserInstaller {
	var list []BrowserInstaller
	for _, candidate := range []BrowserInstaller{
		{Name: "Codex", id: "codex", executable: findSetupCodex()},
		{Name: "Claude Code", id: "claude", executable: findClaude()},
	} {
		if !setupExecutable(candidate.executable) {
			continue
		}
		home, _ := os.UserHomeDir()
		config := filepath.Join(home, ".claude.json")
		if candidate.id == "codex" {
			config = codexConfig(home)
		} else if os.Getenv("UCU_HOME") != "" {
			continue // Isolated UCU sessions must also opt in to an isolated agent configuration.
		}
		if connected(candidate.id, config) {
			list = append(list, candidate)
		}
	}
	return list
}

func (a BrowserInstaller) Run(ctx context.Context, dir, prompt string) error {
	var args []string
	switch a.id {
	case "codex":
		login, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := setupCommand(login, a.executable, "login", "status").Run()
		cancel()
		if err != nil {
			return fmt.Errorf("Codex login status: %w", err)
		}
		args = []string{"exec", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only",
			"--disable", "shell_tool", "--disable", "apps", "--disable", "plugins", "--disable", "browser_use",
			"--disable", "computer_use", "-"}
	case "claude":
		args = []string{"-p", "--no-session-persistence", "--permission-mode", "default", "--tools", ""}
	default:
		return fmt.Errorf("unsupported browser installer")
	}
	cmd := setupCommand(ctx, a.executable, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	return cmd.Run()
}

func setupExecutable(path string) bool {
	return filepath.IsAbs(path) && !strings.EqualFold(filepath.Ext(path), ".cmd")
}

func codexOnPath() string {
	path, _ := exec.LookPath("codex")
	return path
}
