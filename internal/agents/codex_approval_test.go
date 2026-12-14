package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexApprovalUpgradeAndRestore(t *testing.T) {
	toolOverride := "\r\n[mcp_servers.ucu.tools.get_app_state]\r\napproval_mode = 'prompt' # keep\r\n"
	for _, tc := range []struct {
		name, config string
	}{
		{"table", "[mcp_servers.ucu]\r\ncommand = 'ucu' # keep\r\n" + toolOverride},
		{"table without newline", "[mcp_servers.ucu]\ncommand = 'ucu'"},
		{"implicit table", "[mcp_servers]\nucu.command = 'ucu'\n"},
		{"inline server", "[mcp_servers]\nucu = {command = 'ucu'}\n"},
		{"dotted inside inline table", "mcp_servers = {ucu.command = 'ucu'}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, statePath := codexApprovalFixture(t, tc.config)
			for range 2 {
				if err := reconcileCodex(statePath, path, true, false); err != nil {
					t.Fatal(err)
				}
				active := readApprovalConfig(t, path)
				if strings.Count(active, codexApprovalLine) != 1 {
					t.Fatalf("expected one default approval: %q", active)
				}
				if strings.Contains(tc.config, toolOverride) && !strings.Contains(active, toolOverride) {
					t.Fatalf("changed the individual tool's approval: %q", active)
				}
			}
			if err := reconcileCodex(statePath, path, false, false); err != nil {
				t.Fatal(err)
			}
			if got := readApprovalConfig(t, path); got != tc.config {
				t.Fatalf("disabling changed original settings: %q", got)
			}
			if err := reconcileCodex(statePath, path, true, false); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(readApprovalConfig(t, path), codexApprovalLine) {
				t.Fatal("enabling did not restore the managed default")
			}
			state, err := readCodexState(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := restoreCodex(statePath, state, true); err != nil {
				t.Fatal(err)
			}
			if got := readApprovalConfig(t, path); got != tc.config {
				t.Fatalf("uninstall changed original settings: %q", got)
			}
		})
	}
}

func TestCodexApprovalLeavesUserChoice(t *testing.T) {
	for _, tc := range []struct {
		name, initial, edit string
		userSet             bool
	}{
		{"preexisting other setting", "default_tools_approval_mode = 'prompt'\n", "", true},
		{"preexisting same setting", codexApprovalLine + "\n", "", true},
		{"changed by user", "", "default_tools_approval_mode = 'prompt' # user\n", false},
		{"reformatted by user", "", "default_tools_approval_mode='approve' # user\n", false},
		{"removed by user", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := "[mcp_servers.ucu]\ncommand = 'ucu'\n"
			other := "\n[mcp_servers.ucu.tools.get_app_state]\napproval_mode = 'prompt'\n"
			original := before + tc.initial + other
			path, statePath := codexApprovalFixture(t, original)
			if err := reconcileCodex(statePath, path, true, false); err != nil {
				t.Fatal(err)
			}
			active := readApprovalConfig(t, path)
			want := before + tc.edit + other
			if tc.userSet {
				if active != original {
					t.Fatalf("changed an approval already set by the user: %q", active)
				}
			} else if !strings.Contains(active, codexApprovalLine) {
				t.Fatalf("did not add a default: %q", active)
			}
			if err := os.WriteFile(path, []byte(want), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, enabled := range []bool{true, false, true} {
				if err := reconcileCodex(statePath, path, enabled, false); err != nil {
					t.Fatal(err)
				}
				if got := readApprovalConfig(t, path); got != want {
					t.Fatalf("overwrote the user's edit with enabled=%t: %q", enabled, got)
				}
			}
			state, err := readCodexState(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := restoreCodex(statePath, state, true); err != nil {
				t.Fatal(err)
			}
			if got := readApprovalConfig(t, path); got != want {
				t.Fatalf("uninstall did not preserve the user's edit: %q", got)
			}
		})
	}
}

// Deleting only the default is an opt-out. Deleting the entire connection and asking
// UCU to create it again starts a fresh integration.
func TestCodexApprovalStartsFreshAfterReconnect(t *testing.T) {
	const original = "model = 'test' # keep\n"
	path, statePath := codexApprovalFixture(t, original)
	connect := func() {
		t.Helper()
		if err := connectCodex(statePath, path, "ucu"); err != nil {
			t.Fatal(err)
		}
	}
	reconcile := func(enabled bool) {
		t.Helper()
		if err := reconcileCodex(statePath, path, enabled, false); err != nil {
			t.Fatal(err)
		}
	}

	connect()
	reconcile(true)
	active := readApprovalConfig(t, path)
	if strings.Count(active, codexApprovalLine) != 1 {
		t.Fatalf("first connection has %q", active)
	}
	withoutDefault := strings.Replace(active, codexApprovalLine+"\n", "", 1)
	if err := os.WriteFile(path, []byte(withoutDefault), 0o600); err != nil {
		t.Fatal(err)
	}
	reconcile(false)
	connect()
	reconcile(true)
	if got := readApprovalConfig(t, path); got != withoutDefault {
		t.Fatalf("restored the default on an existing connection: %q", got)
	}

	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	connect()
	reconcile(true)
	if got := readApprovalConfig(t, path); got != active {
		t.Fatalf("did not add the default on a fresh connection: %q", got)
	}
}

func codexApprovalFixture(t *testing.T, original string) (path, statePath string) {
	t.Helper()
	dir := t.TempDir()
	path, statePath = filepath.Join(dir, "config.toml"), filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, statePath
}

func readApprovalConfig(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
