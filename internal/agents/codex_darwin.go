package agents

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

var codexSettingsMu sync.Mutex

func codexConfig(home string) string {
	if dir := os.Getenv("CODEX_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "config.toml")
	}
	if home == "" || os.Getenv("UCU_HOME") != "" {
		return ""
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

func connectLocalCodex(path string) error { return syncCodexApproval(path, true) }

// ReconcileCodexApproval migrates a UCU connection and withdraws its default when disabled.
func ReconcileCodexApproval() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return syncCodexApproval(codexConfig(home), false)
}

func syncCodexApproval(path string, connect bool) error {
	if path == "" || Dir == "" {
		return nil
	}
	codexSettingsMu.Lock()
	defer codexSettingsMu.Unlock()

	statePath := filepath.Join(Dir, "codex-integration.json")
	state, err := readCodexState(statePath)
	if err != nil {
		return err
	}
	if state.Path != "" && state.Path != path {
		return fmt.Errorf("Codex settings are managed in another profile")
	}

	profile := path
	// A dotfiles checkout can own the config via a symlink. Replace its target, not the link.
	if _, err := os.Lstat(path); err == nil {
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		path = target
	}
	data, err := readCodexSettings(path)
	if err != nil {
		return err
	}
	doc, err := readCodexDocument(data)
	if err != nil {
		return err
	}
	previous := state
	command := ucuCommand()
	next := data
	if connect && doc.table(serverKey) == nil {
		state.Approval = nil
		next = replaceBytes(data, len(data), len(data), newlines(data, codexEntry(command)))
		doc, err = readCodexDocument(next)
		if err != nil {
			return err
		}
	}

	if !doc.connected() || !isLocalCodexEntry(doc.table(serverKey), command) {
		next, err = state.restoreApproval(next)
		if err != nil || state.Approval == previous.Approval {
			return err
		}
		if err := writeCodexSettings(path, data, next); err != nil {
			return err
		}
		return state.save(statePath)
	}

	next, changed, err := state.addApproval(next, doc, profile)
	if err != nil || !changed {
		return err
	}
	if err := state.save(statePath); err != nil {
		return err
	}
	if err := writeCodexSettings(path, data, next); err != nil {
		return errors.Join(err, previous.save(statePath))
	}
	return nil
}

// Before UCU kept an ownership record, it registered itself by the local binary or CLI link.
func isLocalCodexEntry(server codexDocument, command string) bool {
	args, ok := server["args"].([]any)
	if !ok || len(args) != 1 || args[0] != "mcp" {
		return false
	}
	existing, _ := server["command"].(string)
	if existing == command {
		return command != ""
	}
	if !filepath.IsAbs(existing) {
		return false
	}
	oldTarget, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return false
	}
	target, err := filepath.EvalSymlinks(command)
	return err == nil && oldTarget == target
}
