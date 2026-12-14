package platform

import (
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
)

// Apps UCU never reaches through accessibility (docs/apps.md, "会察觉电脑操作的应用"). A
// program hears of a reader: UI Automation sends its windows WM_GETOBJECT, which makes Qt
// turn its accessibility on, and a call shielded from coming forward sends WM_ENABLE. Such
// an app gets neither, nor the message PrintWindow sends; it is seen in the pictures DWM
// composes and gets posted mouse and key messages, as every app does.

var quietApps atomic.Pointer[[]string]

// SetQuietApps names the apps, on Windows by their program files (weixin.exe). Call once at
// startup.
func SetQuietApps(ids []string) {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = strings.ToLower(id)
	}
	quietApps.Store(&names)
}

// Quiet reports whether a process belongs to such an app: every AX function here then
// returns without asking it anything.
func Quiet(pid int) bool {
	names := quietApps.Load()
	if names == nil || len(*names) == 0 || pid <= 0 {
		return false
	}
	return slices.Contains(*names, strings.ToLower(filepath.Base(processPath(pid))))
}
