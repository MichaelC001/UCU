package browser

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Where the extension runs, in what agents read.
const (
	browsers       = "Chrome"
	extensionsPage = "chrome://extensions"
	developerMode  = "Developer mode"
)

// register tells Chrome which program is the extension's native messaging host: a manifest
// in Chrome's own folder. Other Chromium browsers keep the same layout under theirs.
func register(home, host string) error {
	support, err := os.UserConfigDir() // ~/Library/Application Support
	if err != nil {
		return err
	}
	chrome := filepath.Join(support, "Google", "Chrome")
	if _, err := os.Stat(chrome); errors.Is(err, fs.ErrNotExist) {
		return nil // Chrome has not run on this Mac
	} else if err != nil {
		return err
	}
	return WriteHostManifest(filepath.Join(chrome, "NativeMessagingHosts"), host)
}

// BrowserPID is the browser that started this process as the extension's host.
func BrowserPID(args []string) int { return os.Getppid() }

// BundledExtension is where this build keeps the extension: UCU.app's resources.
func BundledExtension(exe string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(exe)), "Resources", "chrome-extension")
}

const browserWithoutExtension = ""
