package platform

import "ucu/internal/l10n"

// Names of the system and its parts, in what agents and users read.
const (
	SystemName  = "macOS"
	StatusArea  = "menu bar" // where UCU's icon is
	AppID       = "bundle id"
	AppIDUnique = true // it names one app
	FileManager = "Finder"
	ShortcutKey = "cmd" // the modifier of menu shortcuts, as key combinations name it
	AltKey      = "option"
	TypedInto   = "web pages and SwiftUI" // where a value written directly may go unnoticed
	PauseKeys   = "⌃⌥⌘P"                  // the pause shortcut made of keys, as the settings show it

	// QuietLimits are what an app on the engine's QuietApps does not get.
	QuietLimits = "Menus, window management and accessibility actions"

	// LaunchAsksRunning: starting a running app has it show its window.
	LaunchAsksRunning = true

	// OpensPaths: open_app also takes a folder or file, which its app opens.
	OpensPaths = false

	// NotListed says why an app is not among the running ones.
	NotListed = "is not running"

	// OpensToo adds to what open_app takes.
	OpensToo = ""

	// ItemRole is the role of a list's items where that is none of its own.
	ItemRole = ""

	// WritesWhole: a field outside a page takes a whole text at once and tells its app.
	WritesWhole = false

	// InViewOnly: a list tells of its rows in view alone.
	InViewOnly = false

	// ProgramNote adds to the description of run_script.
	ProgramNote = ""

	// ScreenUnit is what places on the screen are counted in.
	ScreenUnit = "points"

	// DesktopTool describes get_desktop_state to agents.
	DesktopTool = "Screenshot of a whole display plus the desktop's controls: menu bar status items, Dock items and the front app's menu titles. " +
		"Use their ids with click app=\"desktop\" (needs allow_focus_change=true, since they open menus or switch apps)."

	// DragFileNote explains how to send files into chat/mail apps in the background by
	// pasting via the clipboard (verified on macOS, 2026-12-18).
	DragFileNote = ` To send a file into chat or mail apps in the background without waiting for the user to pause, putting it on the clipboard in your shell (osascript -e 'set the clipboard to (POSIX file "/path/to/file")') and pasting with cmd+v in the target app often works (this replaces the user's clipboard); use cross-window drag where the target only takes drag and drop.`
)

// ScreenApproval tells the user what allowing the entire screen means.
func ScreenApproval() string {
	return l10n.T("If you allow it, it can view the entire screen and click the menu bar and Dock.")
}

// DoneHere tells a user who answers from another device that the step cannot be done there.
func DoneHere() string { return l10n.T("This step has to be done on the Mac.") }
