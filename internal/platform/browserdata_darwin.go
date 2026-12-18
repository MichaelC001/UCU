//go:build darwin

package platform

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// BrowserDataDir is the folder of the browser process pid's profiles: the one it was started
// with, or its own under Application Support. "" for a browser not known here.
func BrowserDataDir(pid int) string {
	if dir := userDataDir(processArgs(pid)); dir != "" {
		return dir
	}
	app, ok := AppByPID(pid)
	if !ok {
		return ""
	}
	own := map[string]string{
		"com.google.chrome":             "Google/Chrome",
		"com.google.chrome.beta":        "Google/Chrome Beta",
		"com.google.chrome.dev":         "Google/Chrome Dev",
		"com.google.chrome.canary":      "Google/Chrome Canary",
		"com.google.chrome.for.testing": "Google/Chrome for Testing",
		"com.microsoft.edgemac":         "Microsoft Edge",
	}[strings.ToLower(app.BundleID)]
	if own == "" {
		return ""
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library/Application Support", own)
}

// processArgs is what a process of this user was started with: argc, the executable's path,
// padding, then the arguments (kern.procargs2).
func processArgs(pid int) []string {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(buf) < 4 {
		return nil
	}
	argc := int(binary.LittleEndian.Uint32(buf))
	rest := buf[4:]
	parts := strings.Split(string(rest), "\x00")
	var args []string
	for _, p := range parts[1:] { // the executable's path, then blanks before argv
		if p == "" && len(args) == 0 {
			continue
		}
		args = append(args, p)
		if len(args) == argc {
			break
		}
	}
	return args
}
