package fileutil

import (
	"path/filepath"
	"strings"
)

// AppBundle returns the .app an executable sits in (X.app/Contents/MacOS/x).
func AppBundle(exe string) (string, bool) {
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	bundle := filepath.Dir(contents)
	return bundle, filepath.Base(macOS) == "MacOS" && filepath.Base(contents) == "Contents" && strings.HasSuffix(bundle, ".app")
}

// CommandLine is the program that agents, Chrome and terminals start: the same one as the
// app's.
func CommandLine(exe string) string { return exe }
