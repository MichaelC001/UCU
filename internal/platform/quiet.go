//go:build darwin

package platform

/*
#include "bridge.h"
*/
import "C"

import "encoding/json"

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
