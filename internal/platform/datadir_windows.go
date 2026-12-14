package platform

import (
	"path/filepath"

	"golang.org/x/sys/windows"

	ids "ucu/internal/identity"
)

// DataDir is UCU's folder: settings, lock, socket, logs, recordings, the extension's files.
// It is in the user's folder and not under AppData, as most programs' is: what a packaged
// app starts (Codex's app and its MCP servers) cannot connect to a socket there (error
// 10022), and the files it makes there only that app sees (Windows 11 23H2, 2026-12-12). The
// system is asked for the folder: an agent chooses its servers' environment.
func DataDir() (string, error) {
	home, err := windows.KnownFolderPath(windows.FOLDERID_Profile, 0)
	return filepath.Join(home, "."+ids.Command), err
}
