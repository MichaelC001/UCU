package agents

import (
	"os"
	"path/filepath"
	"sync"
)

var codexSettingsMu sync.Mutex

func codexConfig(home string) string {
	if dir := os.Getenv("CODEX_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "config.toml")
	}
	return filepath.Join(home, ".codex", "config.toml")
}

func codexConnected(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	doc, err := readCodexDocument(data)
	return err == nil && doc.connected()
}

func connectLocalCodex(path string) error {
	codexSettingsMu.Lock()
	defer codexSettingsMu.Unlock()
	return connectCodex(filepath.Join(Dir, "codex-integration.json"), path, ucuCommand())
}

// ReconcileCodex updates the connected Windows Codex for its next conversation.
func ReconcileCodex(enabled bool) error {
	if os.Getenv("UCU_HOME") != "" && os.Getenv("CODEX_HOME") == "" {
		return nil
	}
	codexSettingsMu.Lock()
	defer codexSettingsMu.Unlock()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return reconcileCodex(filepath.Join(Dir, "codex-integration.json"), codexConfig(home), enabled, enabled && findCodexDesktop())
}

// UninstallCodex restores settings before the installer removes UCU's state.
func UninstallCodex(ucuHome string) error {
	statePath := filepath.Join(ucuHome, "codex-integration.json")
	state, err := readCodexState(statePath)
	if err != nil {
		return err
	}
	return restoreCodex(statePath, state, true)
}
