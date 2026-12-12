package platform

// Reachable reports why UCU cannot operate a process, or nil: on macOS the permissions the
// user gave cover every app.
func Reachable(pid int) error { return nil }

// AdminHoldsInput is about Windows' administrator prompt; macOS asks in dialogs UCU reads
// (sysdialog.go).
func AdminHoldsInput() error { return nil }

// LockedOut is what calls answer while ScreenLocked.
func LockedOut() string {
	return "the screen is locked; ucu cannot see or operate apps until the user unlocks it"
}
