package platform

import "ucu/internal/l10n"

// Names of the system and its parts, in what agents and users read. On Windows "cmd"
// names the Windows key, so shortcuts are written with ctrl.
const (
	SystemName  = "Windows"
	StatusArea  = "notification area" // where UCU's icon is
	AppID       = "program name"      // chrome.exe
	AppIDUnique = false               // unrelated programs share file names
	FileManager = "File Explorer"
	ShortcutKey = "ctrl"
	AltKey      = "alt"
	TypedInto   = "web pages"      // where a value written directly may go unnoticed
	PauseKeys   = "Ctrl+Alt+Win+P" // the pause shortcut made of keys, as the settings show it

	// QuietLimits are what an app on the engine's QuietApps does not get. Windows moves and
	// minimizes a window without accessibility, as its taskbar does.
	QuietLimits = "Menus and accessibility actions"

	// LaunchAsksRunning: starting a running app has it show its window. Windows starts the
	// program a second time instead.
	LaunchAsksRunning = false

	// OpensPaths: open_app also takes a folder or file, which its app opens.
	OpensPaths = true

	// NotListed says why an app is not among the running ones: those with a window, here.
	NotListed = "has no window open, or is not running"

	// OpensToo adds to what open_app takes.
	OpensToo = " A folder's path opens it in File Explorer, a document's in its app."

	// ItemRole is the role of a list's items where that is none of its own: UI Automation's
	// list items, such as File Explorer's files.
	ItemRole = "AXCell"

	// WritesWhole: a field outside a page takes a whole text at once and tells its app.
	// Ctrl+A is not known to every one.
	WritesWhole = true

	// InViewOnly: a list tells of its rows in view alone.
	InViewOnly = true

	// ProgramNote adds to the description of run_script.
	ProgramNote = ` Only rows in view are listed: a.scroll("down", 1, list) shows more. Write paths with /: open("C:/work").`

	// ScreenUnit is what places on the screen are counted in.
	ScreenUnit = "pixels"

	// DesktopTool describes get_desktop_state to agents.
	DesktopTool = "Screenshot of a whole display plus the desktop's controls: the taskbar's buttons and the notification area's icons. " +
		"Use their ids with click app=\"desktop\" (needs allow_focus_change=true, since they open flyouts or switch apps)."

	// DragFileNote explains how to send files into chat/mail apps in the background by
	// placing them on the clipboard and pasting with Ctrl+V (verified in round 72).
	DragFileNote = ` To send a file into chat or mail apps in the background without waiting for the user to pause, putting it on the clipboard in your shell (powershell -NoProfile -Command "Set-Clipboard -Path 'C:\path\to\file'") and pasting with ctrl+v in the target app often works (this replaces the user's clipboard); use cross-window drag where the target only takes drag and drop.`
)

// ScreenApproval tells the user what allowing the entire screen means.
func ScreenApproval() string {
	return l10n.T("If you allow it, it can view the entire screen and click the taskbar.")
}

// DoneHere tells a user who answers from another device that the step cannot be done there.
func DoneHere() string { return l10n.T("This step has to be done on the PC.") }
