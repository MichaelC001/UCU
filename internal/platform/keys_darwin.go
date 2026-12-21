//go:build darwin

package platform

// Virtual key codes of keys that do not type a character (layout independent).
var NamedKeys = map[string]int{
	"return": 36, "enter": 36, "tab": 48, "space": 49, "delete": 51, "backspace": 51,
	"escape": 53, "esc": 53, "forwarddelete": 117, "home": 115, "end": 119,
	"pageup": 116, "pagedown": 121, "left": 123, "right": 124, "down": 125, "up": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100,
	"f9": 101, "f10": 109, "f11": 103, "f12": 111, "keypadenter": 76,
}

// The keys UCU presses itself.
const (
	KeyReturn      = 36
	KeyTab         = 48
	KeySpace       = 49
	KeyDelete      = 51
	KeyEscape      = 53
	KeyKeypadEnter = 76
)

// NeedsDocumentDirtyMark is true on macOS: writing to a native NSDocument text view via
// accessibility bypasses NSTextInputClient and leaves isDocumentEdited false, so autosave
// does not persist the change until a net-zero key edit runs.
const NeedsDocumentDirtyMark = true

// NeedsSingleLineEditCommit is true on macOS: setting AXValue directly on a native
// single-line text field updates the view without driving SwiftUI or Cocoa bindings.
const NeedsSingleLineEditCommit = true

// FocusReadsWindow is false: the app is asked which element has the focus.
const FocusReadsWindow = false

// ShortcutFlag is the modifier of menu shortcuts (Command-A, Command-V).
const ShortcutFlag = FlagCommand

// KeyImpliedFlags: arrow keys carry the numeric-pad and function flags on real keyboards.
var KeyImpliedFlags = map[int]uint64{123: 0x00a00000, 124: 0x00a00000, 125: 0x00a00000, 126: 0x00a00000}

// TextByKeys reports whether typed text goes best as key events, which pages and SwiftUI
// bindings see as real typing: unless an input method is enabled, which would compose them.
func TextByKeys() bool { return !InputMethodEnabled() }

// PagesDropStrings: a Chromium page takes an event with two or more characters for what an
// input method commits, and drops that while its window is not the key window of its app
// (WidgetBase::ImeCommitText): more of a password typed after what was there did not arrive,
// three times of four (Chrome 154, 2026-12-12). Single characters are keys, and do.
const PagesDropStrings = true

// EditorsReadAsFields: a Chromium page's editor that has a role of its own (contenteditable
// with role="textbox", as mail and chat sites write them) reads like a <textarea> in every
// attribute. A value written to it changes what it shows and the page hears nothing of it,
// five kinds of five, "confirmed" (Chrome 154, 2026-12-12). Keys reach both.
const EditorsReadAsFields = true
