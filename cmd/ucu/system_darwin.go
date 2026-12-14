package main

import (
	"fmt"
	"os"
	"os/exec"

	"ucu/internal/daemon"
	"ucu/internal/fileutil"
	"ucu/internal/l10n"
)

const (
	permissionUsage = `  ucu doctor                   Check Accessibility, Screen Recording and Input Monitoring
  ucu setup                    Ask macOS for the permissions the daemon is missing
`
	windowHolds = "permissions, settings, connecting agents"
)

// openedAsApp: UCU.app started from Finder, the Dock or Spotlight, not the CLI run
// without arguments.
func openedAsApp() bool {
	exe, err := fileutil.Executable()
	if err != nil {
		return false
	}
	if _, inApp := fileutil.AppBundle(exe); !inApp {
		return false
	}
	// LaunchServices starts an app as a child of launchd. The CLI, typed in a terminal or run
	// by an agent with its output piped, has the shell or the agent as its parent.
	return os.Getppid() == 1
}

// ownPermissions reports this process's grants, which can differ from the daemon's.
func ownPermissions() {
	fmt.Println("This process (inherits the grants of the app that started it):")
	fmt.Print(indent(daemon.Doctor()))
}

// leaveProgramFolder: macOS deletes a folder a process is in.
func leaveProgramFolder() {}

// removeReplaced: an update leaves no old program behind on macOS.
func removeReplaced() {}

// setup has the daemon ask for its own permissions: with UCU.app that is where they belong.
func setup() error {
	var c daemon.Client
	defer c.Close()
	if _, err := c.Do(daemon.Request{Op: "setup"}); err != nil {
		return err
	}
	fmt.Println("macOS asks for each missing permission; grant them, then run ucu doctor.")
	return nil
}

// reveal shows a file or folder, selected, in Finder.
func reveal(path string) { _ = exec.Command("/usr/bin/open", "-R", path).Run() }

// loadSteps tells the user how to load the extension from dir.
func loadSteps(dir string) string {
	return l10n.F("The extension’s files are in %s\n1. In Chrome, open chrome://extensions and turn on Developer mode at the top right.\n2. Click Load unpacked and choose the folder above (in the chooser, Cmd+Shift+G lets you paste the path).", dir)
}

func runPlatformCommand(string) bool { return false }

// systemCommand runs a command of this system alone; there is none.
func systemCommand([]string) bool { return false }
