package engine

import (
	"fmt"
	"strings"
)

// Modifier flag bits of CGEventFlags.
const (
	flagShift   uint64 = 0x00020000
	flagControl uint64 = 0x00040000
	flagOption  uint64 = 0x00080000
	flagCommand uint64 = 0x00100000
	flagFn      uint64 = 0x00800000
)

var modifierNames = map[string]uint64{
	"cmd": flagCommand, "command": flagCommand, "super": flagCommand, "meta": flagCommand,
	"shift": flagShift,
	"ctrl":  flagControl, "control": flagControl,
	"alt": flagOption, "option": flagOption, "opt": flagOption,
	"fn": flagFn,
}

// Virtual key codes of keys that do not type a character (layout independent).
var namedKeys = map[string]int{
	"return": 36, "enter": 36, "tab": 48, "space": 49, "delete": 51, "backspace": 51,
	"escape": 53, "esc": 53, "forwarddelete": 117, "home": 115, "end": 119,
	"pageup": 116, "pagedown": 121, "left": 123, "right": 124, "down": 125, "up": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100,
	"f9": 101, "f10": 109, "f11": 103, "f12": 111, "keypadenter": 76,
}

// Arrow keys carry the numeric-pad and function flags on real keyboards.
var keyImpliedFlags = map[int]uint64{123: 0x00a00000, 124: 0x00a00000, 125: 0x00a00000, 126: 0x00a00000}

// KeyCombo is a resolved key press.
type KeyCombo struct {
	Code  int
	Flags uint64
}

// ParseKey resolves specs such as "Return", "cmd+a", "ctrl+shift+tab" or "cmd+=".
// Characters are looked up in the current layout via keymap, so shortcuts keep their
// meaning on non-US layouts.
func ParseKey(spec string, keymap map[string]KeyStroke) (KeyCombo, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return KeyCombo{}, fmt.Errorf("empty key")
	}
	parts := splitKeySpec(spec)
	var flags uint64
	for _, m := range parts[:len(parts)-1] {
		f, ok := modifierNames[strings.ToLower(strings.TrimSpace(m))]
		if !ok {
			return KeyCombo{}, fmt.Errorf("unknown modifier %q in %q (use cmd, shift, ctrl, option, fn)", m, spec)
		}
		flags |= f
	}
	key := parts[len(parts)-1]
	if code, ok := namedKeys[strings.ToLower(key)]; ok {
		return KeyCombo{Code: code, Flags: flags | keyImpliedFlags[code]}, nil
	}
	if len([]rune(key)) != 1 {
		return KeyCombo{}, fmt.Errorf("unknown key %q in %q", key, spec)
	}
	// Letters in shortcuts mean the key, not the case: "cmd+A" is cmd+a unless shift is given.
	lookup := key
	if flags&(flagCommand|flagControl|flagOption) != 0 {
		lookup = strings.ToLower(key)
	}
	ks, ok := keymap[lookup]
	if !ok {
		return KeyCombo{}, fmt.Errorf("the current keyboard layout cannot type %q", key)
	}
	return KeyCombo{Code: ks.Code, Flags: flags | ks.Flags}, nil
}

// splitKeySpec splits on "+" while letting "+" itself be the key ("cmd++", "+").
func splitKeySpec(spec string) []string {
	if spec == "+" {
		return []string{"+"}
	}
	if strings.HasSuffix(spec, "++") {
		head := strings.TrimSuffix(spec, "++")
		return append(strings.Split(head, "+"), "+")
	}
	return strings.Split(spec, "+")
}
