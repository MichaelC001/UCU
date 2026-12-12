package daemon

import (
	"fmt"

	"ucu/internal/platform"
)

// Doctor reports the permissions of the calling process.
func Doctor() string {
	mark := func(ok bool) string {
		if ok {
			return "granted"
		}
		return "MISSING"
	}
	return fmt.Sprintf("Accessibility: %s\nScreen Recording: %s\nInput Monitoring (pause shortcut): %s\nBackground pointer routing (SkyLight): %s\n",
		mark(platform.AccessibilityTrusted(false)), mark(platform.ScreenRecordingGranted(false)),
		mark(platform.InputMonitoringGranted()), mark(platform.SkyLightAvailable()))
}

// setup asks macOS for each permission the daemon lacks; the system shows its prompts.
// Only on the user's request (ucu setup).
func setup() {
	if !platform.AccessibilityTrusted(false) {
		platform.AccessibilityTrusted(true)
	}
	if !platform.ScreenRecordingGranted(false) {
		platform.ScreenRecordingGranted(true)
	}
	if !platform.InputMonitoringGranted() {
		platform.RequestInputMonitoring()
	}
}
