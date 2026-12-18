package main

import (
	"os"
	"path/filepath"
	"strings"
)

const replacedFilePattern = "ucu-replaced-*.ucu-old"

// installedUCUDir returns the UCU Windows installation root when exe is inside a genuine
// installed UCU layout (containing UCU.exe, bin\ucu.exe and Uninstall.exe), or "".
func installedUCUDir(exe string) string {
	if exe == "" {
		return ""
	}
	dir := filepath.Dir(exe)
	root := dir
	if strings.EqualFold(filepath.Base(dir), "bin") {
		root = filepath.Dir(dir)
	}
	for _, rel := range []string{"UCU.exe", filepath.Join("bin", "ucu.exe"), "Uninstall.exe"} {
		info, err := os.Stat(filepath.Join(root, rel))
		if err != nil || info.IsDir() {
			return ""
		}
	}
	return root
}

// removeReplacedFiles deletes only installer-created backup binaries left in the verified
// UCU installation folder or temp directory. Standalone copies outside an installed layout
// never touch files in their directory or parent directory.
func removeReplacedFiles(exe, tempDir string) {
	if inst := installedUCUDir(exe); inst != "" {
		removeMatching(inst, replacedFilePattern)
	}
	if tempDir != "" {
		removeMatching(tempDir, replacedFilePattern)
		// Legacy NSIS GetTempFileName backups from earlier 0.3.x installers.
		removeMatching(tempDir, "ns*.tmp.ucu-old")
	}
}

func removeMatching(dir, pattern string) {
	matches, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, f := range matches {
		_ = os.Remove(f)
	}
}
