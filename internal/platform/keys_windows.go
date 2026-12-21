package platform

import (
	"sync"
	"unicode/utf16"
)

// Virtual-key codes of keys that do not type a character.
var NamedKeys = map[string]int{
	"return": 0x0D, "enter": 0x0D, "tab": 0x09, "space": 0x20, "delete": 0x08, "backspace": 0x08,
	"escape": 0x1B, "esc": 0x1B, "forwarddelete": 0x2E, "home": 0x24, "end": 0x23,
	"pageup": 0x21, "pagedown": 0x22, "left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"f1": 0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73, "f5": 0x74, "f6": 0x75, "f7": 0x76, "f8": 0x77,
	"f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B, "keypadenter": 0x0D, "insert": 0x2D,
}

// The keys UCU presses itself.
const (
	KeyReturn      = 0x0D
	KeyTab         = 0x09
	KeySpace       = 0x20
	KeyDelete      = 0x08
	KeyEscape      = 0x1B
	KeyKeypadEnter = 0x0D
)

// NeedsDocumentDirtyMark is false on Windows.
const NeedsDocumentDirtyMark = false

// NeedsSingleLineEditCommit is false on Windows.
const NeedsSingleLineEditCommit = false

// ShortcutFlag is the modifier of menu shortcuts (Ctrl+A, Ctrl+V).
const ShortcutFlag = FlagControl

// KeyImpliedFlags: no key carries flags of its own on Windows.
var KeyImpliedFlags = map[int]uint64{}

// TextByKeys is false: characters posted as key events reach classic Win32 controls only,
// so text goes through accessibility first.
func TextByKeys() bool { return false }

// PagesDropStrings is false: text is posted here one character at a time anyway.
const PagesDropStrings = false

// EditorsReadAsFields is false: UI Automation tells an editor from a field.
const EditorsReadAsFields = false

// FocusReadsWindow: AXFocused reads all the window's elements, which takes a tenth of a second
// in File Explorer.
const FocusReadsWindow = true

// extendedKeys are sent with the extended-key bit, as the keyboard does.
var extendedKeys = map[int]bool{0x21: true, 0x22: true, 0x23: true, 0x24: true, 0x25: true,
	0x26: true, 0x27: true, 0x28: true, 0x2D: true, 0x2E: true}

var (
	keymapOnce sync.Once
	keymap     map[string]KeyStroke
	keyChars   map[KeyStroke]rune // what a key with Shift or not types
)

// Keymap returns the characters the keyboard layout can type, with their keys.
func Keymap() map[string]KeyStroke {
	keymapOnce.Do(func() {
		layout, _, _ := procGetKeyboardLayout.Call(0)
		keymap, keyChars = map[string]KeyStroke{}, map[KeyStroke]rune{}
		for r := rune(0x20); r < 0x7F; r++ {
			v, _, _ := procVkKeyScanExW.Call(uintptr(utf16.Encode([]rune{r})[0]), layout)
			if int16(v) == -1 {
				continue
			}
			ks := KeyStroke{Code: int(v & 0xFF)}
			if v&0x100 != 0 {
				ks.Flags |= FlagShift
			}
			if v&0x600 != 0 { // Ctrl or Alt: AltGr characters are not typed as keys
				continue
			}
			keymap[string(r)] = ks
			if _, ok := keyChars[ks]; !ok {
				keyChars[ks] = r
			}
		}
	})
	return keymap
}

// InputMethodEnabled reports whether an input method (Pinyin, Kana) could compose letters.
// Text never goes as letter keys on Windows (see TextByKeys), so it never matters.
func InputMethodEnabled() bool { return false }
