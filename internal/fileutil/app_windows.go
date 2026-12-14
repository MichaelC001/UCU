package fileutil

import (
	"os"
	"path/filepath"
	"strings"
)

// The same program is built twice: UCU.exe has no console, so opening it shows only UCU's
// window; bin\ucu.exe is a console program, which a terminal waits for and shows the output
// of. What both read (the extension, the translations) sits beside UCU.exe.
const (
	windowProgram  = "UCU.exe"
	consoleProgram = `bin\ucu.exe`
)

// AppBundle returns the folder UCU is in, when both programs are there.
func AppBundle(exe string) (string, bool) {
	dir := filepath.Dir(exe)
	if strings.EqualFold(filepath.Base(dir), "bin") {
		dir = filepath.Dir(dir)
	}
	for _, p := range []string{windowProgram, consoleProgram} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			return dir, false
		}
	}
	return dir, true
}

// CommandLine is the program that agents, Chrome and terminals start.
func CommandLine(exe string) string {
	if dir, ok := AppBundle(exe); ok {
		return filepath.Join(dir, consoleProgram)
	}
	return exe
}

// WindowProgram is the program that shows UCU's interface and runs its daemon.
func WindowProgram(exe string) string {
	if dir, ok := AppBundle(exe); ok {
		return filepath.Join(dir, windowProgram)
	}
	return exe
}
