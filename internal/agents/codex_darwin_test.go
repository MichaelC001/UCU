package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMacCodexApprovalLifecycle(t *testing.T) {
	const other = "model = 'test' # preserve\n\n[plugins.\"computer-use@openai-bundled\"]\nenabled = true\n"
	for _, tc := range []struct {
		name  string
		older bool
		edit  *string
	}{
		{name: "new connection"},
		{name: "upgrade and restore", older: true},
		{name: "user replaced the default", older: true, edit: new("default_tools_approval_mode = 'prompt' # user\n")},
		{name: "user deleted the default", older: true, edit: new("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := macCodexTestProfile(t)
			before := other
			if tc.older {
				before += codexEntry(ucuCommand())
			}
			putMacCodexSettings(t, path, before)
			reconcile := func() {
				t.Helper()
				if err := ReconcileCodexApproval(); err != nil {
					t.Fatal(err)
				}
			}
			connect := func() {
				t.Helper()
				if err := Connect("codex", func() {}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.older {
				reconcile()
			} else {
				reconcile()
				checkMacCodexSettings(t, path, before)
				connect()
			}
			base := other + codexEntry(ucuCommand())
			defaultLine := codexApprovalLine + "\n"
			checkMacCodexSettings(t, path, base+defaultLine)

			// The editor disables the server while preserving its settings.
			wantDefault := ""
			if tc.edit != nil {
				putMacCodexSettings(t, path, base+*tc.edit)
				reconcile()
				checkMacCodexSettings(t, path, base+*tc.edit)
				wantDefault = *tc.edit
			}
			disabled := "enabled = false\n"
			currentDefault := defaultLine
			if tc.edit != nil {
				currentDefault = *tc.edit
			}
			putMacCodexSettings(t, path, base+currentDefault+disabled)
			reconcile()
			checkMacCodexSettings(t, path, base+wantDefault+disabled)
			putMacCodexSettings(t, path, base+wantDefault)
			reconcile()
			if tc.edit == nil {
				wantDefault = defaultLine
			}
			checkMacCodexSettings(t, path, base+wantDefault)

			// Removing the registration ends the connection. An explicit reconnect is new.
			putMacCodexSettings(t, path, other)
			reconcile()
			checkMacCodexSettings(t, path, other)
			connect()
			checkMacCodexSettings(t, path, base+defaultLine)
		})
	}
}

func TestMacCodexApprovalKeepsUserEntriesAndSymlink(t *testing.T) {
	path := macCodexTestProfile(t)
	target := filepath.Join(t.TempDir(), "codex.toml")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	local := codexEntry(ucuCommand())
	custom := strings.Replace(local, "args = [\"mcp\"]", "args = [\"other\"]", 1)
	override := "\n[mcp_servers.ucu.tools.get_app_state]\napproval_mode = 'prompt' # keep\n"
	var reconcile = func() {
		t.Helper()
		if err := ReconcileCodexApproval(); err != nil {
			t.Fatal(err)
		}
	}
	putMacCodexSettings(t, target, custom)
	reconcile()
	checkMacCodexSettings(t, target, custom)

	userDefault := "default_tools_approval_mode = 'prompt' # keep\n"
	putMacCodexSettings(t, target, local+userDefault+override)
	reconcile()
	checkMacCodexSettings(t, target, local+userDefault+override)
	putMacCodexSettings(t, target, local+override)
	reconcile()
	checkMacCodexSettings(t, target, local+override)

	// A new isolated state sees a legacy UCU entry without a default.
	Dir = t.TempDir()
	reconcile()
	checkMacCodexSettings(t, target, local+codexApprovalLine+"\n"+override)
	if link, err := os.Readlink(path); err != nil || link != target {
		t.Fatalf("settings symlink changed: %q, %v", link, err)
	}
}

func macCodexTestProfile(t *testing.T) string {
	t.Helper()
	previous := Dir
	Dir = t.TempDir()
	t.Cleanup(func() { Dir = previous })
	t.Setenv("UCU_HOME", Dir)
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	return filepath.Join(home, "config.toml")
}

func putMacCodexSettings(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkMacCodexSettings(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("settings = %q (%v), want %q", got, err, want)
	}
}
