package engine

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"ucu/internal/platform"
	"ucu/internal/script"
)

// What a program can ask for, each done with the tools an agent has.

// Tools a program cannot use: those that run other calls or hold one up for the user's
// hands.
func programTool(name string) error {
	switch {
	case name == scriptTool || name == "batch" || name == "ask_user":
		return fmt.Errorf("%s cannot be used in a program; call it by itself", name)
	}
	return nil
}

func (p *program) do(r script.Request) (any, error) {
	a, err := decodeArgs(r.Args)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.Op, err)
	}
	if op, ok := strings.CutPrefix(r.Op, "web."); ok {
		return p.onPage(op, a)
	}
	switch r.Op {
	case "sleep":
		p.sleep(time.Duration(a.MS * float64(time.Millisecond)))
		return nil, nil
	case "help":
		return programHelp(a.About), nil
	case "tool":
		return p.tool(a)
	case "open":
		if _, err := p.call("open_app", map[string]any{"app": a.App}, "open "+a.App); err != nil {
			return nil, err
		}
		// The path of a folder or file is no app's name: its window is what the program works in.
		if ext := strings.ToLower(filepath.Ext(a.App)); filepath.IsAbs(a.App) && ext != ".app" && ext != ".exe" && p.seen != nil {
			return map[string]string{"app": strconv.Itoa(p.last.app.PID), "window": strconv.Itoa(int(p.last.win.ID))}, nil
		}
		return nil, nil
	case "elements":
		nodes, err := p.look(a, a.Target, "", 0, func(l *lookArgs) { l.All = true })
		if err != nil {
			return nil, err
		}
		out := make([]element, len(nodes))
		for i, n := range nodes {
			out[i] = p.element(n)
		}
		return out, nil
	case "exists":
		nodes, err := p.look(a, a.Target, "", 0, func(l *lookArgs) { l.All = true })
		return len(nodes) > 0, err
	case "find":
		if a.Target == nil || a.Target.point() {
			return nil, errors.New("pass what to look for: \"its name\" or {role, name, value, nth}")
		}
		wait := 3000.0
		if a.Timeout != nil {
			wait = min(max(*a.Timeout, 0), 60000)
		}
		nodes, err := p.look(a, a.Target, "", wait, func(l *lookArgs) { l.Gone, l.Any = a.Gone, a.Any })
		if err != nil || a.Gone {
			return err == nil, err
		}
		if len(nodes) > 1 {
			return nil, nil
		}
		return p.element(nodes[0]), nil
	case "act":
		return p.act(a)
	case "fill":
		v, err := p.fill(a)
		p.filledIn = err == nil
		return v, err
	case "select":
		return p.choose(a)
	case "check":
		return p.check(a)
	case "drag":
		return p.drag(a)
	case "windows":
		return p.windows(a)
	case "ocr":
		return p.ocr(a)
	case "screenshot":
		_, err := p.call("get_app_state", a.with(map[string]any{"screenshot": true, "ocr": false}), "")
		return nil, err
	}
	return nil, fmt.Errorf("unknown request %q", r.Op)
}

// tool is any other tool call, with its own arguments and its whole text.
func (p *program) tool(a programArgs) (any, error) {
	what := a.Tool
	if spec := toolsByName[a.Tool]; spec.Annotations["readOnlyHint"] == true {
		what = ""
	}
	prev := p.inTool
	p.inTool = true
	defer func() { p.inTool = prev }()
	c, err := p.call(a.Tool, a.Args, what)
	c.Text = strings.TrimSpace(c.full)
	return c, err
}

// look finds elements; see lookArgs.
func (p *program) look(a programArgs, target *aim, want string, wait float64, more func(*lookArgs)) ([]platform.Node, error) {
	l := lookArgs{Aim: target, Want: want, Timeout: wait}
	if more != nil {
		more(&l)
	}
	_, err := p.call("look", map[string]any{"app": a.App, "window": a.Window, "aim": l.Aim, "want": l.Want, "timeout": l.Timeout, "gone": l.Gone, "any": l.Any, "all": l.All}, "")
	return p.found, err
}

// one is the element an action is for. The program may set how long to wait for it.
func (p *program) one(a programArgs, target *aim, want string) (platform.Node, error) {
	if target == nil || target.point() {
		return platform.Node{}, errors.New("this needs an element: \"its name\", {role, name, value, nth}, or one of elements()")
	}
	wait := 3000.0
	if t, ok := a.Args["timeout"].(float64); ok {
		wait = min(max(t, 0), 60000)
	}
	nodes, err := p.look(a, target, want, wait, nil)
	if err != nil {
		return platform.Node{}, err
	}
	return nodes[0], nil
}

// actTools are the tools an app's functions come to (api.js), by
// the name each has there.
var actTools = map[string]string{"click": "click", "type_text": "type", "press_key": "press", "scroll": "scroll", "hover": "hover",
	"perform_action": "action", "invoke_menu": "menu", "manage_window": "manage"}

// act is one tool call on the element or point a program aims at, or on neither.
func (p *program) act(a programArgs) (any, error) {
	if actTools[a.Tool] == "" {
		return nil, fmt.Errorf("%s is not one of an app's functions", a.Tool)
	}
	extra := map[string]any{}
	on := ""
	switch {
	case a.Target.point() && a.Tool == "type_text":
		return nil, errors.New("type takes an element, not a point, so nothing was typed: click([x, y]) first, then type(text) without a target")
	case a.Target.point():
		extra["x"], extra["y"] = *a.Target.X, *a.Target.Y
		on = " at " + fmt.Sprintf("%.0f,%.0f", *a.Target.X, *a.Target.Y)
	case a.Target != nil:
		want := "act"
		if a.Tool == "type_text" {
			want = "write"
		}
		n, err := p.one(a, a.Target, want)
		if err != nil {
			return nil, err
		}
		extra["element"] = n.ID
		on = " " + named(n)
		if a.Tool == "type_text" && secret(&n) {
			return p.call(a.Tool, a.with(extra), "type a password into"+on)
		}
	}
	what := a.Tool
	typed := ""
	if s, ok := a.Args["text"].(string); ok { // not what: it may be a password
		what += fmt.Sprintf(" %d characters", len([]rune(s)))
		typed = plainLines(s)
	}
	for _, k := range []string{"path", "action", "direction"} {
		if s, ok := a.Args[k].(string); ok {
			what += fmt.Sprintf(" %q", clip(s, 40))
		}
	}
	c, err := p.call(a.Tool, a.with(extra), what+on)
	if h := programHelps[actTools[a.Tool]]; err != nil && h != "" && strings.HasPrefix(err.Error(), invalidArguments) {
		return nil, fmt.Errorf("%w. Write it so: %s", err, h)
	}
	if id, ok := extra["element"].(int); ok && err == nil && typed != "" && p.rows[id] != nil {
		// A page shows it a moment late.
		for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline) && p.mayRead(p.last.app) == nil; time.Sleep(50 * time.Millisecond) {
			now, err := seeNode(*p.last, id)
			if err != nil {
				break
			}
			if strings.Contains(rawText(now.Value), strings.TrimRight(typed, "\n")) {
				p.wrote(*now)
				break
			}
		}
	}
	return c, err
}

// fill has a field hold just this text, or another control this value, and reads it back.
func (p *program) fill(a programArgs) (any, error) {
	n, err := p.one(a, a.Target, "write")
	if err != nil {
		return nil, err
	}
	if n.Role == "AXPopUpButton" || n.Choice || ownList(&n) {
		return p.choose(a)
	}
	if turnsOn(n) {
		return nil, fmt.Errorf("%s is on or off: check sets it", brief(n))
	}
	want := plainLines(a.Value)
	what := fmt.Sprintf("fill %s with %d characters", named(n), len([]rune(want)))
	if !n.TextInput {
		if holdsNow(n, want) {
			return nil, nil
		}
		if _, err := p.call("set_value", a.with(map[string]any{"element": n.ID, "value": want}), what); err != nil {
			return nil, err
		}
		return p.holds(n, want)
	}
	hidden := secret(&n)
	if hidden {
		what = "fill " + named(n) + " with a password"
	}
	if !hidden && holdsNow(n, want) {
		p.filled = &axField{*p.last, &n} // keys pressed next are meant for it all the same
		return nil, nil
	}
	if writesWhole && !n.Web && !hidden {
		// Where this does nothing it is typed, as elsewhere.
		if _, err := p.partQuiet("set_value", a.with(map[string]any{"element": n.ID, "value": want}), what); err == nil {
			if v, err := p.holdsWithin(400*time.Millisecond, n, want); err == nil {
				p.done = append(p.done, doneStep{line: p.line, what: what, seen: true})
				p.filled = &axField{*p.last, &n}
				return v, nil
			}
		} else if p.stop != "" || strings.Contains(err.Error(), platform.ErrNoAnswer.Error()) {
			return nil, err
		}
	}
	if hidden && platform.AXTakesWhole(p.last.app.PID, p.last.win.ID, n.ID) {
		// Given the focus for typing, such a field brought its window to the front for 33 ms
		// (Windows Forms, 2026-12-13).
		_, err := p.call("set_value", a.with(map[string]any{"element": n.ID, "value": want}), what)
		if err == nil {
			p.filled = &axField{*p.last, &n}
		}
		return nil, err
	}
	if was := asShown(n.Value); was != "" || hidden || want == "" { // also when it does not tell what it holds
		// What the field holds is selected for the text to take its place.
		if _, err := p.partQuiet("click", a.with(map[string]any{"element": n.ID}), what); err != nil {
			return nil, err
		}
		// A click under an open panel does nothing, and a page may give the focus back to
		// another field: the keys would clear that one.
		p.settled()
		field := axField{p.e.bindInput(*p.last), &n}
		where, err := field.focus()
		if err == nil && where == untold && !n.Web && !hidden {
			if _, err := p.call("set_value", a.with(map[string]any{"element": n.ID, "value": want}), what); err != nil {
				return nil, err
			}
			return p.holds(n, want)
		}
		if err == nil && where == untold {
			err = errors.New("the app does not say that it has the keyboard focus")
		}
		if err != nil {
			return nil, fmt.Errorf("%s was left as it is: %w", brief(n), err)
		}
		keys := sk + "+a"
		if want == "" {
			keys += " Delete"
		}
		selected := false
		if want != "" && hidden {
			selected, err = field.t.inputFor(&n).AXSelectAll(n.ID)
			if err != nil {
				return nil, err
			}
		}
		if !selected {
			p.keyField = &field
			_, err := p.partQuiet("press_key", a.with(map[string]any{"key": keys}), what)
			p.keyField = nil
			if err != nil {
				return nil, err
			}
			p.settled() // the text is to take the place of what this selects
		}
	}
	if want != "" {
		callType := p.call
		if !hidden {
			callType = p.callQuiet
		}
		if _, err := callType("type_text", a.with(map[string]any{"element": n.ID, "text": want}), what); err != nil {
			return nil, err
		}
	} else {
		p.done = append(p.done, doneStep{line: p.line, what: what, seen: true})
	}
	if hidden {
		return nil, nil
	}
	if !n.Web {
		if v, err := p.holdsWithin(400*time.Millisecond, n, want); err == nil {
			return v, nil
		}
		// The fields of a save panel in the background do not select all (macOS 27.2).
		if _, err := p.call("set_value", a.with(map[string]any{"element": n.ID, "value": want}), ""); err != nil {
			return nil, err
		}
	}
	return p.holds(n, want)
}

// holds reads an element back until it holds the value: a page in the background takes its
// time.
func (p *program) holds(n platform.Node, want string) (any, error) {
	return p.holdsWithin(1500*time.Millisecond, n, want)
}

func (p *program) holdsWithin(wait time.Duration, n platform.Node, want string) (any, error) {
	for deadline := time.Now().Add(wait); ; time.Sleep(60 * time.Millisecond) {
		if err := p.mayRead(p.last.app); err != nil {
			return nil, err
		}
		now, err := seeNode(*p.last, n.ID)
		if err == nil && now.Value != nil && tookValue(n, rawText(now.Value), want) {
			p.proven = true
			p.wrote(*now)
			return listedValue(*now), nil
		}
		if time.Now().After(deadline) {
			if err != nil || now.Value == nil {
				return nil, fmt.Errorf("could not confirm the value of %s after writing", brief(n))
			}
			return nil, fmt.Errorf("%s was set to %q and now holds %q", brief(n), clip(want, 60), clip(asShown(now.Value), 60))
		}
	}
}

// numberRoles hold a number, whatever way they write it: 3 reads as 3.0.
var numberRoles = map[string]bool{"AXSlider": true, "AXIncrementor": true, "AXLevelIndicator": true}

// rawText is a value as it is, but for line breaks and the spaces a page keeps from breaking.
func rawText(value any) string {
	if value == nil {
		return ""
	}
	return strings.ReplaceAll(plainLines(fmt.Sprint(value)), "\u00a0", " ")
}

func sameNumber(a, b string) bool {
	x, errX := strconv.ParseFloat(a, 64)
	y, errY := strconv.ParseFloat(b, 64)
	return errX == nil && errY == nil && math.Abs(x-y) < 1e-6
}

// holdsNow is whether nothing needs to be written: the very text is there.
func holdsNow(n platform.Node, want string) bool {
	if n.Value == nil {
		return false
	}
	shown := rawText(n.Value)
	return shown == want || numberRoles[n.Role] && sameNumber(shown, want)
}

// tookValue is whether a control shows what was just written to it. A field may write a
// number its own way, with more digits after the point or spaces between them, as long as
// the digits written stand first: 00123 is not 123, nor the other way round.
func tookValue(n platform.Node, shown, want string) bool {
	want = rawText(want)
	if holdsNow(platform.Node{Role: n.Role, Value: shown}, want) {
		return true
	}
	if !n.TextInput {
		return strings.EqualFold(strings.TrimSpace(shown), strings.TrimSpace(want))
	}
	if n.Rich { // an editor reads without its empty lines
		return strings.Join(strings.Fields(shown), " ") == strings.Join(strings.Fields(want), " ")
	}
	digits := strings.ReplaceAll(shown, " ", "")
	if _, err := strconv.ParseFloat(want, 64); err == nil && strings.Trim(want, "0123456789.-") == "" {
		return digits == want || strings.HasPrefix(digits, want) && sameNumber(digits, want)
	}
	return strings.TrimRight(shown, "\n") == strings.TrimRight(want, "\n")
}

// choose sets a drop-down list by the name of the option.
func (p *program) choose(a programArgs) (any, error) {
	n, err := p.one(a, a.Target, "choose")
	if err != nil {
		return nil, err
	}
	if n.Role == "AXMenuButton" {
		return nil, fmt.Errorf("%s opens a menu of commands: click it with {allow_focus_change: true}, then click {role: \"menuitem\", name}", brief(n))
	}
	if writesWhole && !n.Web {
		return p.chooseItem(a, n)
	}
	if holdsNow(n, a.Value) {
		return nil, nil
	}
	what := fmt.Sprintf("select %q in %s", clip(a.Value, 40), named(n))
	if _, err := p.callQuiet("set_value", a.with(map[string]any{"element": n.ID, "value": a.Value}), what); err != nil {
		return nil, err
	}
	return p.holds(n, a.Value)
}

// chooseItem is choose for the lists of Windows' own toolkits, which tell what they have
// chosen each in its own way.
func (p *program) chooseItem(a programArgs, n platform.Node) (any, error) {
	want := strings.TrimSpace(a.Value)
	if now, known := chosenItem(p.last.app.PID, p.last.win.ID, n.ID); known && strings.EqualFold(strings.TrimSpace(now), want) {
		return nil, nil
	}
	what := fmt.Sprintf("select %q in %s", clip(a.Value, 40), named(n))
	prevChoose := p.chooseOption
	p.chooseOption = true
	_, err := p.callQuiet("set_value", a.with(map[string]any{"element": n.ID, "value": want}), what)
	p.chooseOption = prevChoose
	if err != nil {
		return nil, err
	}
	now, err := waitChosen(p.e.bindInput(*p.last), &n, want)
	if errors.Is(err, errChoiceUntold) {
		return nil, fmt.Errorf("%q was chosen in %s, but %w before going on (ocr or screenshot shows it)", clip(want, 40), named(n), err)
	}
	if err != nil {
		return nil, err
	}
	p.proven = true
	if read, err := seeNode(*p.last, n.ID); err == nil {
		p.wrote(*read)
	}
	return now, nil
}

// check has a check box or switch on or off, and sees that it is.
func (p *program) check(a programArgs) (any, error) {
	n, err := p.one(a, a.Target, "check")
	if err != nil {
		return nil, err
	}
	if !turnsOn(n) {
		return nil, fmt.Errorf("%s is not a checkbox or switch", brief(n))
	}
	want := map[bool]string{true: "on", false: "off"}[a.On]
	is, _ := checked(n)
	rows := p.rows
	limit := 1
	for clicks := 0; ; {
		if is == want {
			return nil, nil
		}
		if is != "" {
			if clicks == 0 && is == "mixed" {
				limit = 2
			}
			if clicks >= limit {
				return nil, fmt.Errorf("%s is now %s, not %s", brief(n), is, want)
			}
			if _, err := p.callQuiet("click", a.with(map[string]any{"element": n.ID}), fmt.Sprintf("click %s, to have it %s", brief(n), want)); err != nil {
				return nil, err
			}
			clicks++
		}
		was := is
		for deadline := time.Now().Add(1500 * time.Millisecond); ; time.Sleep(60 * time.Millisecond) {
			if err := p.mayRead(p.last.app); err != nil {
				return nil, err
			}
			if err := p.e.ended(); err != nil {
				return nil, err
			}
			if now, err := seeNode(*p.last, n.ID); err == nil && now.Role == n.Role {
				if v, known := checked(*now); known && v != was {
					if err := p.sameBox(n, *now, rows, v == want); err != nil {
						return nil, err
					}
					is = v
					break
				}
			}
			if time.Now().After(deadline) {
				return nil, fmt.Errorf("could not confirm whether %s is %s", brief(n), want)
			}
		}
	}
}

// sameBox tells when a check box read back after a click stands for something else by then: a
// list that sorts itself anew uses its elements again, and the second click of a box that was on
// in part went to another group (review of 2026-12-14). Before another click all the row says has
// to be as it was. Where none is to come, a row may have changed some of its texts with the box,
// as may a box by itself its name; one of the texts no other row had tells it then.
func (p *program) sameBox(was, now platform.Node, rows map[int]*rowText, done bool) error {
	row := rows[was.ID]
	changed := fmt.Errorf("%s was clicked, and its place shows something else now, so whether it changed is not known: look for it once more", brief(was))
	if row == nil {
		if now.Label != was.Label && !done {
			return changed
		}
		return nil
	}
	snap, err := seeNodes(*p.last)
	if err != nil {
		return fmt.Errorf("%s was clicked, and its row could not be read after it: %w", brief(was), err)
	}
	shown := rowsOf(snap.Nodes)
	after := shown[was.ID]
	if after == nil || now.Label != was.Label {
		return changed
	}
	if !done {
		for _, r := range shown {
			if slices.Equal(r.texts, row.texts) && r.row != was.ID && r.row != after.row { // either may be it
				return changed
			}
		}
	}
	if slices.Equal(after.texts, row.texts) || done && slices.ContainsFunc(after.texts, func(s string) bool { return s != "" && onlyIn(rows, row, s) }) {
		return nil
	}
	return changed
}

// onlyIn is whether a text stood in this row and in no other.
func onlyIn(rows map[int]*rowText, row *rowText, text string) bool {
	if !slices.Contains(row.texts, text) {
		return false
	}
	for _, r := range rows {
		if r.row != row.row && slices.Contains(r.texts, text) {
			return false
		}
	}
	return true
}

func (p *program) drag(a programArgs) (any, error) {
	extra := map[string]any{}
	names := []string{}
	dst := a
	if s, ok := a.Args["to_app"].(string); ok && strings.TrimSpace(s) != "" {
		dst.App, dst.Window = s, ""
	}
	if s, ok := a.Args["to_window"].(string); ok && strings.TrimSpace(s) != "" {
		dst.Window = s
	}
	for _, end := range []struct {
		key string
		in  programArgs
		aim *aim
	}{{"from", a, a.Target}, {"to", dst, a.To}} {
		if end.aim.point() {
			extra[end.key+"_x"], extra[end.key+"_y"] = *end.aim.X, *end.aim.Y
			names = append(names, end.aim.String())
			continue
		}
		if end.key == "to" && isDesktop(end.in.App) {
			if end.aim != nil && end.aim.ID != 0 {
				extra["to_element"] = end.aim.ID
				names = append(names, fmt.Sprintf("[%d]", end.aim.ID))
				continue
			}
			return nil, errors.New("to: pass [x, y] or a desktop element id for desktop")
		}
		n, err := p.one(end.in, end.aim, "act")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", end.key, err)
		}
		extra[end.key+"_element"] = n.ID
		names = append(names, brief(n))
	}
	return p.call("drag", a.with(extra), "drag "+strings.Join(names, " to "))
}

type programWindow struct {
	ID     uint32 `json:"id"`
	Title  string `json:"title"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	W      int    `json:"w"`
	H      int    `json:"h"`
	Screen bool   `json:"onscreen"`
}

// windows are the app's, front to back, in points of the screen as manage takes them.
func (p *program) windows(a programArgs) (any, error) {
	p.listed = nil
	if _, err := p.call("list_windows", map[string]any{"app": a.App}, ""); err != nil {
		return nil, err
	}
	out := []programWindow{}
	for _, w := range p.listed { // of the app the call was approved for: the name may mean another by now
		out = append(out, programWindow{w.ID, w.Title, int(w.X), int(w.Y), int(w.W), int(w.H), w.Onscreen})
	}
	return out, nil
}

type programText struct {
	Text string `json:"text"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

// ocr is the text in the window's picture, each with its middle to click.
func (p *program) ocr(a programArgs) (any, error) {
	if _, err := p.call("get_app_state", a.with(map[string]any{"screenshot": false, "ocr": true}), ""); err != nil {
		return nil, err
	}
	out := []programText{}
	if p.seen != nil {
		if p.seen.captureErr != nil {
			return nil, p.seen.captureErr
		}
		for _, b := range p.seen.ocr {
			out = append(out, programText{b.Text, b.X + b.W/2, b.Y + b.H/2, b.W, b.H})
		}
	}
	return out, nil
}
