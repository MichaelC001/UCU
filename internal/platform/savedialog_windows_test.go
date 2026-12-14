package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The full path set_value wrote into a save dialog's file name read back as written, but the
// dialog saved under the name it had shown before, in the folder it was in (2026-12-12). The
// system's dialog here says where it would save, for each element that holds the name: the
// box and the list it is part of.
func TestSaveDialogTakesWrittenName(t *testing.T) {
	const before = "ucu-before"
	shown, wanted := t.TempDir(), t.TempDir()
	pid := os.Getpid()
	for i, names := 0, 1; i < names; i++ {
		chosen := make(chan string, 1)
		go func() {
			runtime.LockOSThread()
			chosen <- askWhereToSave(shown, before)
		}()
		var dialog hwnd
		var holds []Node
		for deadline := time.Now().Add(10 * time.Second); len(holds) == 0 && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			for _, h := range enumWindows() {
				if h.pid() == pid && h.class() == dialogClass && h.visible() {
					dialog = h
				}
			}
			if dialog == 0 {
				continue
			}
			if snap, err := AXSnapshot(pid, uint32(dialog), 2000, 0, 0); err == nil {
				for _, n := range snap.Nodes {
					if v, _ := n.Value.(string); strings.HasPrefix(v, before) {
						holds = append(holds, n)
					}
				}
			}
		}
		if len(holds) == 0 {
			t.Fatal("no save dialog with the file name in it")
		}
		names = len(holds)
		want := filepath.Join(wanted, fmt.Sprintf("written %d.txt", i))
		if err := (Target{PID: pid, Window: uint32(dialog)}).AXSetValue(holds[i].ID, want); err != nil {
			t.Errorf("%s %q: %v", holds[i].Role, holds[i].Label, err)
		}
		time.Sleep(300 * time.Millisecond)
		postMessage(dialog, 0x0111, 1, 0) // WM_COMMAND, IDOK: the Save button
		select {
		case got := <-chosen:
			if !strings.EqualFold(got, want) {
				t.Errorf("%s %q took %s, but the dialog saves as %s", holds[i].Role, holds[i].Label, want, got)
			}
		case <-time.After(10 * time.Second):
			postMessage(dialog, wmClose, 0, 0)
			t.Fatalf("%s %q: the dialog did not close", holds[i].Role, holds[i].Label)
		}
	}
}

// askWhereToSave shows the system's save dialog and returns the path the user chose. It
// writes nothing.
func askWhereToSave(dir, name string) string {
	procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	path := make([]uint16, windows.MAX_LONG_PATH)
	copy(path, windows.StringToUTF16(name))
	ask := struct { // OPENFILENAMEW
		size                        uint32
		owner, instance             uintptr
		filter, customFilter        *uint16
		customFilterLen, filterFrom uint32
		file                        *uint16
		fileLen                     uint32
		title                       *uint16
		titleLen                    uint32
		dir, caption                *uint16
		flags                       uint32
		fileOffset, extensionOffset uint16
		defaultExtension            *uint16
		data, hook                  uintptr
		template                    *uint16
		reserved                    uintptr
		reserved2, flagsEx          uint32
	}{file: &path[0], fileLen: uint32(len(path)), dir: utf16Ptr(dir), flags: 0x00080008} // OFN_EXPLORER | OFN_NOCHANGEDIR
	ask.size = uint32(unsafe.Sizeof(ask))
	if r, _, _ := windows.NewLazySystemDLL("comdlg32.dll").NewProc("GetSaveFileNameW").Call(uintptr(unsafe.Pointer(&ask))); r == 0 {
		return ""
	}
	return windows.UTF16ToString(path)
}
