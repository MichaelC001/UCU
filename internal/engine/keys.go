package engine

import (
	"errors"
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
// meaning on non-US layouts. The error repeats nothing of spec: an agent had passed a whole
// password as one key (review of 2026-12-14).
func ParseKey(spec string, keymap map[string]KeyStroke) (KeyCombo, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return KeyCombo{}, errors.New("it is empty")
	}
	parts := splitKeySpec(spec)
	var flags uint64
	for _, m := range parts[:len(parts)-1] {
		f, ok := modifierNames[strings.ToLower(strings.TrimSpace(m))]
		if !ok {
			return KeyCombo{}, errors.New("what stands before the + is no modifier (cmd, shift, ctrl, option, fn)")
		}
		flags |= f
	}
	key := parts[len(parts)-1]
	if code, ok := platform.NamedKeys[strings.ToLower(key)]; ok {
		return KeyCombo{Code: code, Flags: flags | platform.KeyImpliedFlags[code]}, nil
	}
	if len([]rune(key)) != 1 {
		return KeyCombo{}, errors.New("no key has that name. Keys are single characters and names such as Return, Tab, Escape, Delete, Left or F5, with a space between them; type_text types text")
	}
	// Letters in shortcuts mean the key, not the case: "cmd+A" is cmd+a unless shift is given.
	lookup := key
	if flags&(platform.FlagCommand|platform.FlagControl|platform.FlagOption) != 0 {
		lookup = strings.ToLower(key)
	}
	ks, ok := keymap[lookup]
	if !ok {
		return KeyCombo{}, errors.New("the current keyboard layout has no key for that character; type_text types it")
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
