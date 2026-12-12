package platform

/*
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
)

// SetQuietApps names the apps (bundle ids; their helpers too) that UCU never reaches
// through accessibility. Call once at startup.
func SetQuietApps(ids []string) {
	b, _ := json.Marshal(ids)
	c, free := cstr(string(b))
	defer free()
	C.ucu_set_quiet_apps(c)
}

// Quiet reports whether a process belongs to an app UCU never reaches through
// accessibility: every AX function here then returns without asking it anything.
func Quiet(pid int) bool { return C.ucu_ax_quiet(C.int(pid)) != 0 }

// ErrQuiet is what accessibility functions return for such an app.
var ErrQuiet = errors.New("UCU does not use accessibility with this app (it watches for automation): " +
	"read it from the screenshot and act with x,y, type_text and press_key")
