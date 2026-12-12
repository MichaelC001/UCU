package engine

import (
	"fmt"
	"strings"

	"ucu/internal/platform"
)

var modifierNames = map[string]uint64{
	"cmd": platform.FlagCommand, "command": platform.FlagCommand, "super": platform.FlagCommand, "meta": platform.FlagCommand,
	"shift": platform.FlagShift,
	"ctrl":  platform.FlagControl, "control": platform.FlagControl,
	"alt": platform.FlagOption, "option": platform.FlagOption, "opt": platform.FlagOption,
	"fn": platform.FlagFn,
}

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
	if code, ok := platform.NamedKeys[strings.ToLower(key)]; ok {
		return KeyCombo{Code: code, Flags: flags | platform.KeyImpliedFlags[code]}, nil
	}
	if len([]rune(key)) != 1 {
		return KeyCombo{}, fmt.Errorf("unknown key %q in %q", key, spec)
	}
	// Letters in shortcuts mean the key, not the case: "cmd+A" is cmd+a unless shift is given.
	lookup := key
	if flags&(platform.FlagCommand|platform.FlagControl|platform.FlagOption) != 0 {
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
