package agents

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var desktopKey = []string{"plugins", desktopPlugin}

func TestCodexDesktopSettingsRestore(t *testing.T) {
	prefix := "model = 'something'  # preserve  \r\n"
	section := "[plugins.\"" + desktopPlugin + "\"]"
	for _, tc := range []struct {
		name, original, disabled string
		absent                   bool
	}{
		{name: "absent file", absent: true},
		{name: "empty file"},
		{name: "absent table", original: prefix},
		{name: "empty table at EOF", original: prefix + section + " # keep"},
		{name: "absent setting", original: prefix + section + " # keep\r\n# keep too\r\n"},
		{name: "originally enabled", original: prefix + section + " # keep\r\n  enabled\t= true  # this too", disabled: prefix + section + " # keep\r\n  enabled\t= false  # this too"},
		{name: "originally disabled", original: prefix + section + "\r\nenabled = false\r\n", disabled: prefix + section + "\r\nenabled = false\r\n"},
		{name: "dotted and multiline", original: "text = \"\"\"\n" + section + "\nenabled = true\n\"\"\"\n[plugins]\n'" + desktopPlugin + "'.'enabled' = true # actual setting\n"},
		{name: "inline missing value", original: "plugins = {\"" + desktopPlugin + "\" = {other = 1}} # keep"},
		{name: "inline empty", original: "plugins = {\"" + desktopPlugin + "\" = { }}"},
		{name: "inline enabled", original: "[plugins]\n'" + desktopPlugin + "' = { enabled = true, other = 1 }"},
		{name: "inline dotted enabled", original: "plugins = {\"" + desktopPlugin + "\".enabled = true}"},
		{name: "unrelated array tables", original: "[[other]]\nname = 'first'\n[[other]]\nname = 'second'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path, statePath := filepath.Join(dir, ".codex", "config.toml"), filepath.Join(dir, "state.json")
			if !tc.absent {
				if err := writeCodexSettings(path, nil, []byte(tc.original)); err != nil {
					t.Fatal(err)
				}
			}
			const command = `C:\test\ucu.exe`
			if err := connectCodex(statePath, path, command); err != nil {
				t.Fatal(err)
			}
			connected, err := os.ReadFile(path)
			if err != nil || !bytes.HasPrefix(connected, []byte(tc.original)) {
				t.Fatalf("connect changed previous settings: %q, %v", connected, err)
			}
			if err := reconcileCodex(statePath, path, false, false); err != nil {
				t.Fatal(err)
			}
			if data, _ := os.ReadFile(path); !bytes.Equal(data, connected) {
				t.Fatalf("missing desktop or opt-out changed settings: %q", data)
			}
			var disabled []byte
			for range 3 {
				if err := reconcileCodex(statePath, path, true, true); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				doc, err := readCodexDocument(data)
				if err != nil || doc.table(desktopKey)["enabled"] != false || !doc.connected() {
					t.Fatalf("desktop still enabled or UCU disconnected: %q, %v", data, err)
				}
				if tc.disabled != "" && !bytes.HasPrefix(data, []byte(tc.disabled)) {
					t.Fatalf("changed more than the desktop setting: %q", data)
				}
				if disabled != nil && !bytes.Equal(data, disabled) {
					t.Fatalf("a second reconciliation changed settings: %q", data)
				}
				disabled = data
			}
			if err := reconcileCodex(statePath, path, false, false); err != nil {
				t.Fatal(err)
			}
			if data, _ := os.ReadFile(path); !bytes.Equal(data, connected) {
				t.Fatalf("opt-out did not restore previous settings: %q, want %q", data, connected)
			}
			if err := reconcileCodex(statePath, path, true, true); err != nil {
				t.Fatal(err)
			}
			state, err := readCodexState(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := restoreCodex(statePath, state, true); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if tc.absent {
				if !os.IsNotExist(err) {
					t.Fatalf("left a new config behind: %q, %v", data, err)
				}
			} else if err != nil || string(data) != tc.original {
				t.Fatalf("want %q, got %q, %v", tc.original, data, err)
			}
			if _, err := os.Stat(statePath); !os.IsNotExist(err) {
				t.Fatalf("left a restoration record behind: %v", err)
			}
		})
	}
}

func TestCodexManualDisableKeepsOtherEdits(t *testing.T) {
	dir := t.TempDir()
	path, statePath := filepath.Join(dir, "config.toml"), filepath.Join(dir, "state.json")
	original := "[plugins.\"" + desktopPlugin + "\"]\nenabled = true # keep\n" + codexEntry("ucu")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reconcileCodex(statePath, path, true, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("enabled = false # keep")) {
		t.Fatalf("did not disable desktop use: %q, %v", data, err)
	}
	server := codexEntry("ucu")
	off := server + "enabled = false\n"
	added := "\n[other]\nvalue = 'new' # keep as edited\n"
	edited := bytes.Replace(data, []byte(server), []byte(off), 1)
	if err := os.WriteFile(path, append(edited, added...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reconcileCodex(statePath, path, true, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != strings.Replace(original, server, off, 1)+added {
		t.Fatalf("disconnect did not restore only the desktop setting: %q, %v", data, err)
	}
}

func TestCodexUninstallRemovesServerWithToolApprovals(t *testing.T) {
	for _, tc := range []struct{ name, additions string }{
		{"default approval", "default_tools_approval_mode = 'approve'\r\n"},
		{"individual tool approval", "\r\n[mcp_servers.ucu.tools.get_app_state]\r\napproval_mode = 'approve'\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path, statePath := filepath.Join(dir, "config.toml"), filepath.Join(dir, "state.json")
			before := "model = 'original' # preserve\r\n"
			if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := connectCodex(statePath, path, "ucu"); err != nil {
				t.Fatal(err)
			}
			connected, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			other := "\r\n# Other server\r\n[mcp_servers.keep]\r\nargs = ['keep'] # preserve\r\n"
			if err := os.WriteFile(path, append(connected, tc.additions+other...), 0o600); err != nil {
				t.Fatal(err)
			}
			state, err := readCodexState(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := restoreCodex(statePath, state, true); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if want := before + "\r\n" + other; err != nil || string(data) != want {
				t.Fatalf("want %q, got %q, %v", want, data, err)
			}
		})
	}
}

func TestCodexRestoreTurnsOnReformattedDesktopSetting(t *testing.T) {
	dir := t.TempDir()
	path, statePath := filepath.Join(dir, "config.toml"), filepath.Join(dir, "state.json")
	original := "[plugins.\"" + desktopPlugin + "\"]\nother = 1 # keep\n" + codexEntry("ucu")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reconcileCodex(statePath, path, true, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reformatted := bytes.Replace(data, []byte("enabled = false"), []byte("enabled=false # preserve comment"), 1)
	if bytes.Equal(data, reformatted) {
		t.Fatal("integration did not add the setting")
	}
	if err := os.WriteFile(path, reformatted, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reconcileCodex(statePath, path, false, false); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if want := []byte(strings.Replace(original, "other = 1", "enabled=true # preserve comment\nother = 1", 1)); err != nil || !bytes.Equal(data, want) {
		t.Fatalf("want %q, got %q, %v", want, data, err)
	}
}

func TestCodexRestoresAllManagedPlugins(t *testing.T) {
	dir := t.TempDir()
	path, statePath := filepath.Join(dir, "config.toml"), filepath.Join(dir, "state.json")
	plugins := []string{"computer-use@openai-bundled", "browser@openai-bundled", "unified-computer-use@openai-bundled", "chrome@openai-bundled"}
	if len(managedCodexPlugins) != len(plugins) {
		t.Fatal("expected all four competing plugins")
	}
	nativeSettings := "[mcp_servers.node_repl.env]\r\nNODE_REPL_INSTRUCTIONS_USE_CASE_BROWSER = 'before'\r\nNODE_REPL_INSTRUCTIONS_USE_CASE_CHROME = 'before'\r\n"
	before := nativeSettings + "[plugins.\"" + managedCodexPlugins[0] + "\"]\r\n enabled = true # restore\r\n" +
		"[plugins.\"" + managedCodexPlugins[1] + "\"]\r\nenabled = false # keep\r\n" +
		"[plugins.\"other@openai-bundled\"]\r\nenabled = true # unrelated\r\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := connectCodex(statePath, path, "ucu"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := reconcileCodex(statePath, path, true, true); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := readCodexDocument(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, plugin := range plugins {
			if doc.table([]string{"plugins", plugin})["enabled"] != false {
				t.Fatalf("%s was not disabled", plugin)
			}
		}
		if doc.table([]string{"plugins", "other@openai-bundled"})["enabled"] != true {
			t.Fatal("a different plugin was changed")
		}
	}
	active, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// ChatGPT desktop rewrites its own instructions and adds a disabled server on reopen.
	reopenedNative := strings.ReplaceAll(nativeSettings, "'before'", "'after'")
	disabledServer := "\r\n[mcp_servers.cua_repl]\r\nenabled = false\r\n"
	reopened := bytes.Replace(active, []byte(nativeSettings), []byte(reopenedNative), 1)
	reopened = append(reopened, disabledServer...)
	if err := os.WriteFile(path, reopened, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reconcileCodex(statePath, path, true, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, reopened) {
		t.Fatalf("reconciling rewrote the desktop app's changes: %q, %v", data, err)
	}
	want := strings.Replace(before, nativeSettings, reopenedNative, 1)
	if err := reconcileCodex(statePath, path, false, false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != want+newlines([]byte(before), codexEntry("ucu"))+disabledServer {
		t.Fatalf("opt-out did not preserve the desktop app's changes: %q, %v", data, err)
	}
	if err := reconcileCodex(statePath, path, true, true); err != nil {
		t.Fatal(err)
	}
	state, err := readCodexState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := restoreCodex(statePath, state, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != want+disabledServer {
		t.Fatalf("uninstall did not restore the plugins and preserve the desktop app's changes: %q, %v", data, err)
	}
}

func TestRetryCodexRestore(t *testing.T) {
	dir := t.TempDir()
	statePath, config := filepath.Join(dir, "state"), filepath.Join(dir, "config")
	if err := connectCodex(statePath, config, "ucu"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range [][]byte{[]byte("["), data} {
		if err = os.WriteFile(config, b, 0600); err != nil {
			t.Fatal(err)
		}
		state, err := readCodexState(statePath)
		if err != nil || state.Connection == "" {
			t.Fatalf("no recovery record: %v", err)
		}
		err = restoreCodex(statePath, state, true)
		if (i == 0) != (err != nil) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatal("connection remains")
	}
}
