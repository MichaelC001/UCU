package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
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

func TestCodexReplacementRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	state := filepath.Join(dir, "codex-integration.json")
	const before = "model = 'demo'\n"
	putMacCodexSettings(t, path, before)
	if err := unix.Chflags(path, unix.UF_IMMUTABLE); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Chflags(path, 0) })
	if err := connectCodex(state, path, "ucu"); err == nil {
		t.Fatal("replaced a locked file")
	}
	checkMacCodexSettings(t, path, before)
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Errorf("failed connection left files: %v, %v", files, err)
	}
	if err := unix.Chflags(path, 0); err != nil {
		t.Fatal(err)
	}
	if err := connectCodex(state, path, "ucu"); err != nil {
		t.Fatal(err)
	}
	checkMacCodexSettings(t, path, before+codexEntry("ucu"))
	saved, err := readCodexState(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := restoreCodex(state, saved, true); err != nil {
		t.Fatal(err)
	}
	checkMacCodexSettings(t, path, before)
}

func TestMacCodexProfileSwitchAfterManualRemovalAndDisabledStatus(t *testing.T) {
	first := macCodexTestProfile(t)
	putMacCodexSettings(t, first, "model = 'a'\n")
	if err := Connect("codex", func() {}); err != nil {
		t.Fatalf("connect first: %v", err)
	}
	// Manually disable UCU in Codex settings: must report Disabled, not Connected.
	putMacCodexSettings(t, first, "model = 'a'\n"+codexEntry(ucuCommand())+"enabled = false\n")
	if st := codexFileStatus(first); st != codexDisabled {
		t.Fatalf("disabled entry status = %v, want codexDisabled", st)
	}
	// Manually remove UCU entry from first profile, then switch CODEX_HOME to a second profile.
	putMacCodexSettings(t, first, "model = 'a'\n")
	secondHome := t.TempDir()
	t.Setenv("CODEX_HOME", secondHome)
	second := filepath.Join(secondHome, "config.toml")
	putMacCodexSettings(t, second, "model = 'b'\n")
	if err := Connect("codex", func() {}); err != nil {
		t.Fatalf("connect second profile after manual removal from first: %v", err)
	}
	if st := codexFileStatus(second); st != codexConnectedState {
		t.Fatalf("second profile status = %v, want codexConnectedState", st)
	}
}
