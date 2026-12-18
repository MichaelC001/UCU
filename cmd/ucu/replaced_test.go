package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveReplacedOnlyTouchesInstallerFilesInVerifiedInstallDir(t *testing.T) {
	touch := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	exists := func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}

	// Standalone copy in a generic tools/bin folder must not clean its folder or parent.
	standaloneRoot := filepath.Join(t.TempDir(), "tools")
	standaloneExe := filepath.Join(standaloneRoot, "bin", "ucu.exe")
	standaloneBinFile := filepath.Join(standaloneRoot, "bin", "ucu-replaced-1.ucu-old")
	standaloneParentFile := filepath.Join(standaloneRoot, "other.ucu-old")
	standaloneParentPrefixed := filepath.Join(standaloneRoot, "ucu-replaced-1.ucu-old")
	touch(standaloneExe)
	touch(standaloneBinFile)
	touch(standaloneParentFile)
	touch(standaloneParentPrefixed)

	tempDir := t.TempDir()
	tempInstallerFile := filepath.Join(tempDir, "ucu-replaced-1.ucu-old")
	tempUnrelated := filepath.Join(tempDir, "keep.ucu-old")
	touch(tempInstallerFile)
	touch(tempUnrelated)

	removeReplacedFiles(standaloneExe, tempDir)
	for _, keep := range []string{standaloneBinFile, standaloneParentFile, standaloneParentPrefixed, tempUnrelated} {
		if !exists(keep) {
			t.Errorf("standalone cleanup deleted unrelated file %s", keep)
		}
	}
	if exists(tempInstallerFile) {
		t.Errorf("expected installer temp file %s to be deleted", tempInstallerFile)
	}

	// Verified UCU install directory removes only installer-prefixed files.
	instRoot := filepath.Join(t.TempDir(), "UCU")
	instExe := filepath.Join(instRoot, "bin", "ucu.exe")
	touch(instExe)
	touch(filepath.Join(instRoot, "UCU.exe"))
	touch(filepath.Join(instRoot, "Uninstall.exe"))
	instOld := filepath.Join(instRoot, "ucu-replaced-2.ucu-old")
	instUnrelated := filepath.Join(instRoot, "custom.ucu-old")
	touch(instOld)
	touch(instUnrelated)

	removeReplacedFiles(instExe, t.TempDir())
	if exists(instOld) {
		t.Errorf("expected installer file %s in verified install dir to be deleted", instOld)
	}
	if !exists(instUnrelated) {
		t.Errorf("verified install dir cleanup deleted unrelated file %s", instUnrelated)
	}
}
