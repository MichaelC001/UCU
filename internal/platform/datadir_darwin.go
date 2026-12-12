package platform

import (
	"os"
	"path/filepath"

	"ucu/internal/identity"
)

// DataDir is UCU's folder: settings, lock, socket, logs, recordings, the extension's files.
func DataDir() (string, error) {
	base, err := os.UserConfigDir() // ~/Library/Application Support
	return filepath.Join(base, identity.BundleID), err
}
