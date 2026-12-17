// Package fileutil holds file helpers shared by packages that keep settings on disk.
package fileutil

import (
	"errors"
	"os"
	"path/filepath"
)

// WriteWhole writes a file whole or not at all: a write cut short leaves what was there.
func WriteWhole(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	return nil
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
