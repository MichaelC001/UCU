package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Guards the two 0.4.2 audit findings in packaging/windows/installer.nsi:
// 1. Upgrading from 0.4.1 must stop the running daemon using the newly staged bin\ucu.exe
//    (the installed 0.4.1 binary ignores ucu.lock and exits 0 even if the daemon stays stuck).
// 2. Every Rename during the in-place swap must jump directly to swap_rollback via IfErrors
//    (chaining ${IfNot} ${Errors} clears NSIS's error flag on the first check, letting earlier
//    rename failures fall through to the success cleanup path).
func TestWindowsInstallerStopAndSwapRollback(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "installer.nsi"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	installStart := strings.Index(src, "\nSection\n")
	uninstallStart := strings.Index(src, "\nSection \"Uninstall\"\n")
	if installStart < 0 || uninstallStart < 0 || uninstallStart <= installStart {
		t.Fatal("could not locate install and uninstall sections in installer.nsi")
	}
	install := src[installStart:uninstallStart]

	t.Run("stops daemon using newly staged ucu.exe", func(t *testing.T) {
		want := `!insertmacro StopDaemon "$INSTDIR\.new\bin\ucu.exe"`
		if !strings.Contains(install, want) {
			t.Fatalf("install section does not stop daemon with staged binary (%s)", want)
		}
	})

	t.Run("every swap Rename jumps directly to swap_rollback on error", func(t *testing.T) {
		swapStart := strings.Index(install, `RMDir /r "$INSTDIR\.old-ext"`)
		rollbackStart := strings.Index(install, "\nswap_rollback:\n")
		if swapStart < 0 || rollbackStart < 0 || rollbackStart <= swapStart {
			t.Fatalf("missing swap_rollback label in install section (swapStart=%d rollbackStart=%d)", swapStart, rollbackStart)
		}
		swapBlock := install[swapStart:rollbackStart]
		if strings.Contains(swapBlock, "${IfNot} ${Errors}") {
			t.Fatal("swap block chains ${IfNot} ${Errors}, which clears NSIS's error flag after the first check")
		}
		lines := strings.Split(swapBlock, "\n")
		renames := 0
		for i, line := range lines {
			trimmed := strings.TrimSpace(line)
			if !strings.HasPrefix(trimmed, "Rename ") {
				continue
			}
			renames++
			next := ""
			if i+1 < len(lines) {
				next = strings.TrimSpace(lines[i+1])
			}
			if next != "IfErrors swap_rollback" {
				t.Fatalf("line %q is followed by %q, want %q", trimmed, next, "IfErrors swap_rollback")
			}
		}
		if renames < 6 {
			t.Fatalf("expected at least 6 Rename steps (2 backups + 4 placements), found %d", renames)
		}
	})
}
