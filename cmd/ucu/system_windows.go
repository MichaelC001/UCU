package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ucu/internal/agents"
	"ucu/internal/control"
	"ucu/internal/fileutil"
	"ucu/internal/l10n"
	"ucu/internal/platform"
)

const (
	permissionUsage = `  ucu doctor                   Show the daemon's state and version
`
	windowHolds = "settings, connecting agents"
)

// openedAsApp: UCU.exe started from the Start menu or File Explorer, not the command line,
// bin\ucu.exe, run without arguments.
func openedAsApp() bool {
	exe, err := fileutil.Executable()
	return err == nil && !strings.EqualFold(exe, fileutil.CommandLine(exe))
}

func ownPermissions() {}

// leaveProgramFolder moves this process, and what it starts, out of UCU's folder: Windows
// does not delete a folder that is some process's current one, and Chrome starts the
// extension's host in it, so uninstalling left the folder behind (2026-12-12).
func leaveProgramFolder() {
	if home, err := os.UserHomeDir(); err == nil {
		_ = os.Chdir(home)
	}
}

// removeReplaced deletes the programs the installer had to put aside because they were
// running; one that still runs stays for the next time.
func removeReplaced() {
	dirs := []string{os.TempDir()}
	if exe, err := fileutil.Executable(); err == nil {
		dir := filepath.Dir(exe)
		dirs = append(dirs, dir)
		if strings.EqualFold(filepath.Base(dir), "bin") {
			dirs = append(dirs, filepath.Dir(dir))
		}
	}
	for _, dir := range dirs {
		old, _ := filepath.Glob(filepath.Join(dir, "*.ucu-old"))
		for _, f := range old {
			_ = os.Remove(f)
		}
	}
}

func setup() error {
	fmt.Println("Windows needs no permissions for UCU.")
	return nil
}

// reveal shows a file or folder, selected, in File Explorer.
func reveal(path string) { platform.ShowInFolder(path) }

// loadSteps tells the user how to load the extension from dir.
func loadSteps(dir string) string {
	return l10n.F("The extension’s files are in %s\n1. In Chrome or Edge, open chrome://extensions or edge://extensions and turn on Developer mode: in Chrome at the top right, in Edge on the left, or in a narrow Edge window behind the menu button at the top left.\n2. From the window that just opened, drag the folder that is selected onto that page: the folder itself, not a file in it.\nIf the browser shows the folder as a web page instead, turn on Developer mode, reload the extensions page and drag again. Or click Load unpacked, paste the path above into the Folder box at the bottom and click Select Folder.", dir)
}

func runPlatformCommand(cmd string) bool {
	if cmd != "restore-codex-for-uninstall" {
		return false
	}
	exitOn(agents.UninstallCodex(control.Home()))
	return true
}

func init() { platform.StoreHelper = true }

// systemCommand runs a command of this system alone.
func systemCommand(args []string) bool {
	if len(args) != 2 || args[0] != platform.StoreCommand {
		return false
	}
	exitOn(platform.OpenStoreApp(args[1]))
	return true
}
