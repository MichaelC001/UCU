//go:build darwin

package update

/*
#include <stdio.h>
#include <errno.h>
#include <stdlib.h>
static int ucu_swap(const char *a, const char *b) { return renamex_np(a, b, RENAME_SWAP) == 0 ? 0 : errno; }
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Install puts the downloaded app in place of target (the running UCU.app) and calls start,
// which hands over to the new app and fails if it does not take over in time. The app is
// first copied beside target and checked there, then the two are exchanged in one step, so
// target is always a whole app: the old one if the copy fails, the old one again if start
// fails (and that version is not installed again on its own).
func (u *Updater) Install(target string, start func() error) error {
	v := u.Ready()
	if v == "" {
		return errors.New("no update is ready")
	}
	beside := filepath.Join(filepath.Dir(target), ".UCU-update.app")
	_ = os.RemoveAll(beside)
	defer os.RemoveAll(beside) // after the exchange, the old app
	if out, err := exec.Command("/usr/bin/ditto", u.staged(), beside).CombinedOutput(); err != nil {
		return fmt.Errorf("copying %s beside %s: %v: %s", v, target, err, strings.TrimSpace(string(out)))
	}
	if err := u.verify(beside, v); err != nil {
		return fmt.Errorf("the copy beside %s: %w", target, err)
	}
	if err := swap(beside, target); err != nil {
		return fmt.Errorf("exchanging %s for the new version: %w", target, err)
	}
	if err := start(); err != nil {
		if serr := swap(beside, target); serr != nil {
			log.Printf("update: putting the old app back failed: %v", serr)
		}
		u.drop(v)
		return fmt.Errorf("%s did not take over, the old version is back: %w", v, err)
	}
	u.mu.Lock()
	u.ready = ""
	u.mu.Unlock()
	_ = os.RemoveAll(u.staged())
	_ = os.Remove(u.failedPath())
	return nil
}

// drop forgets a version that failed to install: it is not downloaded or installed again on
// its own; a later release replaces it.
func (u *Updater) drop(v string) {
	u.mu.Lock()
	u.ready = ""
	u.mu.Unlock()
	_ = os.RemoveAll(u.staged())
	_ = os.WriteFile(u.failedPath(), []byte(v+"\n"), 0o600)
}

// swap exchanges two paths in one step (renamex_np with RENAME_SWAP, same volume).
func swap(a, b string) error {
	ca, cb := C.CString(a), C.CString(b)
	defer C.free(unsafe.Pointer(ca))
	defer C.free(unsafe.Pointer(cb))
	if errno := C.ucu_swap(ca, cb); errno != 0 {
		return syscall.Errno(errno)
	}
	return nil
}
