// Package fileutil holds file helpers shared by packages that keep settings on disk.
package fileutil

import (
	"os"
	"path/filepath"
	"strings"
)

// WriteWhole writes a file whole or not at all: a write cut short leaves what was there.
func WriteWhole(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Executable is the running binary, its symlinks resolved: the command line is installed as
// a link to the binary in UCU.app. A link that does not resolve leaves the path as it is.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

// AppBundle returns the .app an executable sits in (X.app/Contents/MacOS/x).
func AppBundle(exe string) (string, bool) {
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	bundle := filepath.Dir(contents)
	return bundle, filepath.Base(macOS) == "MacOS" && filepath.Base(contents) == "Contents" && strings.HasSuffix(bundle, ".app")
}
