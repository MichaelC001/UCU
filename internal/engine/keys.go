package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ucu/internal/journal"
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

// moves is whether a key of a sequence may take the focus on: one with a name (Tab, an arrow,
// Escape) or a shortcut.
func moves(k KeyCombo) bool {
	for _, code := range platform.NamedKeys {
		if code == k.Code {
			return true
		}
	}
	return k.Flags&^platform.FlagShift != 0
}

// keyOf is the key a character is typed with, as far as that matters to pressGuard.
func keyOf(r rune) KeyCombo {
	switch r {
	case '\n', '\r':
		return KeyCombo{Code: platform.KeyReturn}
	case '\t':
		return KeyCombo{Code: platform.KeyTab}
	case ' ':
		return KeyCombo{Code: platform.KeySpace}
	}
	return KeyCombo{Code: -1}
}

// What sends keys to an app; variables for tests.
var (
	keyEvent     = platform.KeyEvent
	unicodeEvent = platform.UnicodeEvent
	keymapNow    = platform.Keymap
)

// pressCombo presses and releases: nothing stops a call between the two.
func pressCombo(to int, k KeyCombo) {
	keyEvent(to, k.Code, k.Flags, true)
	time.Sleep(12 * time.Millisecond)
	keyEvent(to, k.Code, k.Flags, false)
}

// pressCombos presses one after another. short tells that the keys already pressed left no
// window for the rest, which fails the call only for what goes on from it (Result.Partial).
func pressCombos(t target, combos []KeyCombo) (short string, err error) {
	for i, k := range combos {
		if err := checkUserTakeover(t); err != nil {
			return "", fmt.Errorf("%w; %d of the %d keys were pressed, the rest was not", err, i, len(combos))
		}
		to, err := t.keyRoute(k.Code, false)
		if why := (blocked{}); i > 0 && errors.As(err, &why) {
			return fmt.Sprintf("Only the first %d of the %d keys were pressed: %v", i, len(combos), err), nil
		}
		if err != nil {
			return "", fmt.Errorf("%w; %d of the %d keys were pressed, the rest was not", err, i, len(combos))
		}
		pressCombo(to, k)
		time.Sleep(30 * time.Millisecond)
		t.presses.after(k, moves(k))
	}
	return "", nil
}

// notNamed are the app's windows but the one a call names and the one its field is in.
func notNamed(t target, n *platform.Node) map[uint32]bool {
	wins, _ := windowsBefore(t.app.PID)
	out := map[uint32]bool{}
	for _, w := range wins {
		if w.ID != t.win.ID && w.ID != t.windowOf(n) {
			out[w.ID] = true
		}
	}
	return out
}

type keyArgs struct {
	appArgs
	Key string `json:"key"`
}

func (e *Engine) pressKey(session string, a keyArgs) (result Result) {
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	keymap := platform.Keymap()
	var combos []KeyCombo
	specs := strings.Fields(a.Key)
	for i, spec := range specs {
		k, err := ParseKey(spec, keymap)
		if err != nil {
			r := errorResult("key %d of %d cannot be pressed, so none was: %v", i+1, len(specs), err)
			r.secure = true // a recording is not to keep it either
			return r
		}
		combos = append(combos, k)
	}
	if len(combos) == 0 {
		return errorResult("key is empty")
	}
	if err := t.yield(nil); err != nil {
		return errorResult("%v", err)
	}
	if err := aimKeys(t, a.appArgs); err != nil {
		return errorResult("%v", err)
	}
	if err := landKeys(t, a.appArgs); err != nil {
		return errorResult("%v", err)
	}
	focused := platform.AXFocused(t.app.PID, t.win.ID)
	t.presses = e.guardPresses(session, t, focused)
	t.presses.all = keymap["a"].Code
	defer func() { result.secure = t.presses.secure || secret(focused) }()
	if err := t.presses.prepare(combos[0].Code); err != nil { // before the app comes forward for it
		return errorResult("%v", err)
	}
	if !a.Foreground && strings.TrimSpace(a.Window) != "" {
		t.others = notNamed(t, focused)
	}
	in := focused
	if in == nil && platform.Chromium(t.app.PID) { // Return may still send the page's form
		in = pageOf(t)
	}
	if err := e.confirmPayment(session, t, in); err != nil {
		return errorResult("%v", err)
	}
	beside, err := e.takeFront(t, &a.appArgs, focusNeed{what: "A key here"})
	if err != nil {
		return errorResult("%v", err)
	}
	opt := a.optsFor(session, true)
	opt.blind = focused == nil // nothing but the picture tells where the keys went
	defer opt.keepFileKeys(t.win.ID)()
	e.begin(t, 0, 0, false, &opt)
	if opt.probe != nil && focused == nil {
		opt.probe.lost = slices.ContainsFunc(combos, func(k KeyCombo) bool { return types(k.Code) && k.Flags&^platform.FlagShift == 0 })
	}
	typed, short := typedInto(t, focused, combos), ""
	if n := focused; n != nil && n.W > 0 {
		e.moveCursor(session, n.X+n.W/2, n.Y+n.H/2, t.win.ID)
	}
	if a.Foreground {
		if err := e.inForeground(t, nil, func() error {
			for i, k := range combos {
				err := t.beforeKey(k.Code, true)
				if err != nil {
					return fmt.Errorf("%w; %d of the %d keys were pressed, the rest was not", err, i, len(combos))
				}
				platform.HIDKey(k.Code, k.Flags, focused != nil && focused.TextInput)
				time.Sleep(30 * time.Millisecond)
				t.presses.after(k, moves(k))
			}
			return nil
		}); err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
	} else if id := foreignCancel(t, combos); id != 0 {
		if err := t.inputFor(nil).AXPerform(id, "AXPress"); err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
		settleDirect(&opt)
		return e.state(t, "Pressed Escape: this panel takes no keys from the background, so its Cancel button was pressed.", opt)
	} else {
		keyForKeys(t)
		for _, k := range combos {
			if k.Flags&platform.FlagCommand != 0 { // a menu command: carried out in the app's key window only
				platform.KeyWindow(t.app.PID, t.win.ID)
				break
			}
		}
		// A key may have closed the window, or opened a dialog over it.
		if short, err = pressCombos(t, combos); err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
		if short != "" {
			beside += " " + short + "."
		}
	}
	e.settleInput(&opt)
	// Selecting all and copying change nothing the elements show: a program that filled in a save
	// panel waited the 0.8 s for each (2026-12-14).
	still := []platform.KeyStroke{{Code: keymap["a"].Code, Flags: platform.ShortcutFlag}, {Code: keymap["c"].Code, Flags: platform.ShortcutFlag}}
	if slices.ContainsFunc(combos, func(k KeyCombo) bool {
		if slices.Contains(still, platform.KeyStroke{Code: k.Code, Flags: k.Flags}) {
			return false
		}
		return k.Flags&platform.FlagCommand != 0 || k.Code == platform.KeyReturn || k.Code == platform.KeyKeypadEnter || k.Code == platform.KeyEscape
	}) {
		opt.retry = commandTakes
	}
	if typed != nil && !opt.quiet && !typed() {
		opt.unread()
		opt.verdict = "Result: not confirmed: the text of the field the keys were for is as before. See where they went before going on."
		opt.did = told(false)
	}
	if focused == nil {
		focused = t.presses.first
	}
	r := e.state(t, fmt.Sprintf("Pressed %s.%s%s", journal.Keys(a.Key), keysWent(t, focused), beside), opt)
	r.Partial = short
	return r
}

// keysWent says which element had the focus as the first key was sent. Keys that went into
// another tab's text were reported as pressed, without a change and without a word of where
// they had gone (Notepad on Windows 11, 2026-12-13).
func keysWent(t target, focused *platform.Node) string {
	switch {
	case platform.Quiet(t.app.PID):
		return ""
	case focused == nil || focused.Role == "AXWindow":
		return " The app does not tell which element has the focus, so make sure below that the keys went where they should."
	}
	return " The focus was in " + describe(focused, t, 0, 0) + "."
}

// typedInto, for keys that all type a character into a readable text field (native or web),
// tells later whether the field's text has changed; nil when that cannot be judged.
func typedInto(t target, n *platform.Node, combos []KeyCombo) func() bool {
	if n == nil || !n.TextInput || n.Rich || secret(n) || relays(n) {
		return nil
	}
	chars := map[platform.KeyStroke]bool{}
	for _, k := range keymapNow() {
		chars[k] = true
	}
	for _, k := range combos { // a shortcut may leave the field, or take back what was typed
		if !chars[platform.KeyStroke{Code: k.Code, Flags: k.Flags}] || k.Flags&^platform.FlagShift != 0 {
			return nil
		}
	}
	was, ok := readField(t, n)
	if !ok {
		return nil
	}
	return func() bool {
		for deadline := time.Now().Add(600 * time.Millisecond); time.Now().Before(deadline); time.Sleep(60 * time.Millisecond) {
			if now, err := fieldNow(t, n); err != nil {
				return true // the key closed it
			} else if v, _ := now.Value.(string); v != was {
				return true
			}
		}
		return false
	}
}

// pagesOf returns every web area exposed in a window's accessibility tree.
func pagesOf(t target) []*platform.Node {
	snap, err := treeOf(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return nil
	}
	var out []*platform.Node
	for i := range snap.Nodes {
		if snap.Nodes[i].Role == "AXWebArea" {
			out = append(out, &snap.Nodes[i])
		}
	}
	return out
}

// pageOf is the web page a window shows, or nil.
func pageOf(t target) *platform.Node {
	if pages := pagesOf(t); len(pages) > 0 {
		return pages[0]
	}
	return nil
}

// foreignCancel is, for Escape alone in a panel another process draws in the window
// (System Settings' open panel, which takes no keys from the background), the panel's
// Cancel button; else 0.
func foreignCancel(t target, combos []KeyCombo) int {
	if len(combos) != 1 || combos[0].Code != platform.KeyEscape || combos[0].Flags != 0 {
		return 0
	}
	return platform.AXForeignCancel(t.app.PID, t.win.ID)
}
