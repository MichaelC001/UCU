package engine

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ucu/internal/platform"
)

// set_value in the controls of a page that take no written value: drop-down lists and the
// date and time fields. Chromium 144 and WebKit (macOS 27.2, also Chrome on Windows 11)
// accept the write and change nothing (2026-12-12); typing works, and the page gets the same
// events as from a person. A list takes the name of an option, a date each of its parts.

// pickKeys types into controls that hold no text, having given each the focus without a
// press, which would open a list or a calendar.
type pickKeys struct{ t target }

func (k *pickKeys) focus(n *platform.Node) error {
	k.t.field = n
	if err := k.t.inputFor(n).AXFocus(n.ID); err != nil {
		return err
	}
	for deadline := time.Now().Add(500 * time.Millisecond); ; time.Sleep(30 * time.Millisecond) {
		if now, err := platform.AXInfo(k.t.app.PID, k.t.win.ID, n.ID); err == nil && now.Focused {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not take the keyboard focus, so nothing was typed", describe(n, k.t, 0, 0))
		}
	}
}

// text sends one character per key event: a list goes by the first of each.
func (k pickKeys) text(s string) error {
	for _, r := range s {
		to, err := k.t.keyRoute(-1, true)
		if err != nil {
			return err
		}
		unicodeEvent(to, string(r))
		time.Sleep(12 * time.Millisecond)
	}
	return nil
}

func (k pickKeys) press(name string) error {
	c, err := ParseKey(name, nil)
	if err != nil {
		return err
	}
	to, err := k.t.keyRoute(c.Code, false)
	if err != nil {
		return err
	}
	pressCombo(to, c)
	time.Sleep(20 * time.Millisecond)
	return nil
}

// shows waits for a control's value to be one that ok accepts, and returns the last seen. A
// page in the background may take its time: WebKit showed a year 1 s after its last digit.
func (k pickKeys) shows(n *platform.Node, ok func(string) bool) (string, bool) {
	for deadline := time.Now().Add(1500 * time.Millisecond); ; time.Sleep(40 * time.Millisecond) {
		v := shownValue(k.t, n)
		if ok(v) {
			return v, true
		}
		if time.Now().After(deadline) {
			return v, false
		}
	}
}

func shownValue(t target, n *platform.Node) string {
	now, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID)
	if err != nil {
		return ""
	}
	return asShown(now.Value)
}

func asShown(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

// typeAheadReset is how long after the last key a list starts a new name (1 s in both
// browsers).
const typeAheadReset = 1100 * time.Millisecond

// choose picks the option of a page's drop-down list by its name.
func (k pickKeys) choose(n *platform.Node, want string) error {
	want = strings.TrimSpace(want)
	if want == "" {
		return errors.New("value is the name of the option to choose, as the list shows it")
	}
	is := func(name string) func(string) bool {
		return func(v string) bool { return strings.EqualFold(v, name) }
	}
	was := shownValue(k.t, n)
	if is(want)(was) {
		return nil
	}
	if err := k.focus(n); err != nil {
		return err
	}
	// Typed again, a name goes on from the option it found, past a longer one that begins
	// the same.
	if err := k.text(want); err != nil {
		return err
	}
	now, chosen := k.shows(n, is(want))
	if chosen {
		return nil
	}
	// Seconds have passed, and the keys go to whatever has the browser's focus by now.
	again := func(name string) error {
		time.Sleep(typeAheadReset)
		if platform.BesideUser(k.t.win.ID) {
			return fmt.Errorf("the list shows %q: %w", now, errBeside)
		}
		if err := k.focus(n); err != nil {
			return err
		}
		if err := k.text(name); err != nil {
			return err
		}
		now, chosen = k.shows(n, is(name))
		return nil
	}
	// A third time when the first did nothing: within a second of the last keys to the list,
	// as when it was set just before, a name goes on from those.
	for before, try := was, 1; !chosen && (try == 1 || try == 2 && now != before); try++ {
		before = now
		if err := again(want); err != nil {
			return err
		}
	}
	if chosen {
		return nil
	}
	if now != was && was != "" {
		if err := again(was); err != nil {
			return err
		}
	}
	return fmt.Errorf("the list took no option named %q; it shows %q. Pass the name as the list shows it: click the list to see them", want, now)
}

// datePart is one spinner of a date or time field and the value it is to have.
type datePart struct {
	node platform.Node
	want int
	none bool // to be emptied
}

var (
	dateText = regexp.MustCompile(`^(\d{4,6})[-/.](\d{1,2})(?:[-/.](\d{1,2}))?(?:[T ]+(\S.*))?$`)
	timeText = regexp.MustCompile(`^(\d{1,2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?$`)
)

// dateForm is how a value for a date or time field is written.
const dateForm = `"2027-01-16", "09:30", "2027-01-16T09:30" or "2027-01"`

// when is a date, a time or both, -1 for what a value does not name.
type when struct{ year, month, day, hour, minute, second, milli int }

func parseWhen(s string) (when, bool) {
	w := when{-1, -1, -1, -1, -1, -1, -1}
	num := func(s string) int {
		if s == "" {
			return -1
		}
		n, _ := strconv.Atoi(s)
		return n
	}
	clock := strings.TrimSpace(s)
	if m := dateText.FindStringSubmatch(clock); m != nil {
		w.year, w.month, w.day, clock = num(m[1]), num(m[2]), num(m[3]), strings.TrimSpace(m[4])
		if d := max(w.day, 1); w.month < 1 || w.month > 12 || time.Date(w.year, time.Month(w.month), d, 0, 0, 0, 0, time.UTC).Day() != d {
			return w, false
		}
		if clock == "" {
			return w, true
		}
	}
	m := timeText.FindStringSubmatch(clock)
	if m == nil {
		return w, false
	}
	w.hour, w.minute, w.second = num(m[1]), num(m[2]), num(m[3])
	if m[4] != "" {
		w.milli = num((m[4] + "00")[:3])
	}
	return w, w.hour < 24 && w.minute < 60 && w.second < 60
}

// partRanges are for WebKit, which gives the parts of a date no range but plain names
// (macOS 27.2, 2026-12-12).
var partRanges = []struct {
	names    string
	min, max float64
}{
	{"year 年", 1, 275760}, {"month 月", 1, 12}, {"day 日", 1, 31},
	{"hour 小时 时", 0, 23}, {"minute minutes 分 分钟", 0, 59}, {"second seconds 秒 秒钟", 0, 59},
}

func withRange(n platform.Node) platform.Node {
	if n.Min > -1e9 && n.Max < 1e9 && n.Max > n.Min {
		return n
	}
	for _, r := range partRanges {
		if slices.Contains(strings.Fields(r.names), strings.ToLower(n.Label)) {
			n.Min, n.Max = r.min, r.max
		}
	}
	return n
}

// dateParts tells which part of a date or time each spinner of a field is, by its range and
// its place: their names are in the browser's language and their order in its region's.
func dateParts(spinners []platform.Node, w when) ([]datePart, error) {
	var parts []datePart
	add := func(n platform.Node, want int) {
		if want < 0 {
			want = 0
		}
		parts = append(parts, datePart{node: n, want: want})
	}
	used := map[int]bool{}
	take := func(fits func(n platform.Node) bool) *platform.Node {
		for i := range spinners {
			if n := &spinners[i]; !used[n.ID] && fits(*n) {
				used[n.ID] = true
				return n
			}
		}
		return nil
	}
	top := func(min, max float64) func(platform.Node) bool {
		return func(n platform.Node) bool { return n.Min >= min && n.Max <= max }
	}
	missing := func(what string) error {
		return fmt.Errorf("this field has no %s that can be told from its other parts", what)
	}
	if w.year >= 0 {
		n := take(func(n platform.Node) bool { return n.Max > 999 })
		if n == nil {
			return nil, missing("year")
		}
		add(*n, w.year)
		// A month fits into a day's range, so it is looked for first. In a field that allows
		// a few days of one month only, both may have a month's range.
		var small []platform.Node
		for _, n := range spinners {
			if !used[n.ID] && n.Min >= 1 && n.Max <= 31 {
				small = append(small, n)
			}
		}
		if w.day >= 0 && len(small) >= 2 && small[0].Max <= 12 && small[1].Max <= 12 {
			return nil, missing("month")
		}
		if n = take(top(1, 12)); n == nil {
			return nil, missing("month")
		}
		add(*n, w.month)
		if w.day >= 0 {
			if n = take(top(1, 31)); n == nil {
				return nil, missing("day")
			}
			add(*n, w.day)
		}
	}
	if w.hour >= 0 {
		var half *platform.Node // morning or afternoon: 1 or 2
		var rest []platform.Node
		for i, n := range spinners {
			if used[n.ID] {
				continue
			}
			if half == nil && n.Min == 1 && n.Max == 2 {
				half = &spinners[i]
				continue
			}
			rest = append(rest, n)
		}
		if len(rest) < 2 {
			return nil, missing("hour and minute")
		}
		hour := w.hour
		if half != nil || rest[0].Max <= 12 {
			if half == nil {
				return nil, missing("half of the day")
			}
			used[half.ID] = true
			add(*half, 1+hour/12)
			hour %= 12
			if hour == 0 && rest[0].Min > 0 {
				hour = 12
			}
		} else if hour == 0 && rest[0].Max == 24 {
			hour = 24
		}
		for i, want := range []int{hour, w.minute, w.second, w.milli} {
			if i < len(rest) {
				used[rest[i].ID] = true
				add(rest[i], want)
			} else if want > 0 {
				return nil, missing("second")
			}
		}
	}
	if len(used) < len(spinners) {
		return nil, fmt.Errorf("this field has %d parts, and the value names %d", len(spinners), len(used))
	}
	return parts, nil
}

// dateSpinners are the parts of the date or time field n is, nil when it is none.
func dateSpinners(t target, n *platform.Node) []platform.Node {
	if !n.Web || n.Role == "AXIncrementor" || n.Role == "AXWebArea" {
		return nil
	}
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, n.ID, 0)
	if err != nil {
		return nil
	}
	var found []platform.Node
	for _, m := range snap.Nodes {
		if m.ID != n.ID && m.Role == "AXIncrementor" {
			found = append(found, withRange(m))
		}
	}
	if len(found) < 2 {
		return nil
	}
	return found
}

// date fills in a date or time field part by part.
func (k pickKeys) date(n *platform.Node, spinners []platform.Node, value string) error {
	var parts []datePart
	if strings.TrimSpace(value) == "" {
		for _, s := range spinners {
			parts = append(parts, datePart{node: s, none: true})
		}
	} else {
		w, ok := parseWhen(value)
		if !ok {
			return fmt.Errorf("a date or time field takes a value such as %s, a day or time there is", dateForm)
		}
		var err error
		if parts, err = dateParts(spinners, w); err != nil {
			return fmt.Errorf("%w; fill in its parts one by one with set_value on each", err)
		}
	}
	for _, p := range parts {
		if err := k.part(p); err != nil {
			return err
		}
	}
	return nil
}

// part gives one spinner its number. The digits go on from those typed while it had the
// focus, so one that has it is emptied first.
func (k pickKeys) part(p datePart) error {
	n := &p.node
	is := func(v string) bool {
		got, err := strconv.ParseFloat(v, 64)
		return p.none && (v == "" || got == 0) || err == nil && !p.none && int(got) == p.want
	}
	now := platform.AXFocused(k.t.app.PID, k.t.win.ID)
	typedInto := now != nil && now.ID == n.ID
	if v := shownValue(k.t, n); is(v) && (p.none || p.want != 0) {
		return nil
	}
	if err := k.focus(n); err != nil {
		return err
	}
	switch {
	case p.none:
		if err := k.press("BackSpace"); err != nil {
			return err
		}
	case n.Min == 1 && n.Max == 2: // the half of the day, named in the browser's language
		if err := k.press("BackSpace"); err != nil {
			return err
		}
		if err := k.press(map[int]string{1: "Up", 2: "Down"}[p.want]); err != nil {
			return err
		}
	default:
		if typedInto {
			if err := k.press("BackSpace"); err != nil {
				return err
			}
		}
		if err := k.text(strconv.Itoa(p.want)); err != nil {
			return err
		}
	}
	if v, ok := k.shows(n, is); !ok {
		return fmt.Errorf("%s shows %q after %d was typed; the parts before it are filled in", describe(n, k.t, 0, 0), v, p.want)
	}
	return nil
}

// pick sets a control of a page that takes no written value; handled is false when n is
// not one.
func (k pickKeys) pick(n *platform.Node, value string) (how func() error, handled bool) {
	if n.Choice {
		return func() error { return k.choose(n, value) }, true
	}
	if spinners := dateSpinners(k.t, n); spinners != nil {
		return func() error { return k.date(n, spinners, value) }, true
	}
	if n.Role == "AXIncrementor" && n.Web { // a box for a number takes the write, a part of a date does not
		if want, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			return func() error {
				if k.t.inputFor(n).AXSetValue(n.ID, value) == nil {
					if _, ok := k.shows(n, func(v string) bool { return v == strconv.Itoa(want) }); ok {
						return nil
					}
				}
				return k.part(datePart{node: *n, want: want})
			}, true
		}
	}
	return nil, false
}

// ownList is whether the element is a drop-down list of Windows' own toolkits, which take no
// value: Calculator's list of units said it does not support one (2026-12-13).
func ownList(n *platform.Node) bool {
	return writesWhole && !n.Web && (n.Role == "AXPopUpButton" || n.Role == "AXComboBox" && !n.TextInput)
}

// chooseOwn chooses an option of such a list, and sees that it is chosen where the list tells.
func chooseOwn(t target, n *platform.Node, option string) error {
	if err := t.inputFor(n).AXChoose(n.ID, option); err != nil {
		return err
	}
	_, err := waitChosen(t, n, option)
	return err
}

// errChoiceUntold is for a list that took the option and does not tell what it has chosen.
var errChoiceUntold = errors.New("the list does not tell what it has chosen, so look whether it did")

var chosenItem = platform.AXChosen

func waitChosen(t target, n *platform.Node, option string) (string, error) {
	for deadline := time.Now().Add(1500 * time.Millisecond); ; time.Sleep(60 * time.Millisecond) {
		if t.ended != nil {
			if err := t.ended(); err != nil {
				return "", err
			}
		}
		now, ok := chosenItem(t.app.PID, t.win.ID, n.ID)
		if ok && strings.EqualFold(strings.TrimSpace(now), strings.TrimSpace(option)) {
			return now, nil
		}
		if time.Now().After(deadline) {
			if !ok {
				return "", errChoiceUntold
			}
			return "", fmt.Errorf("the list shows %q, expected %q", clip(now, 60), clip(option, 60))
		}
	}
}

// setByKeys carries out what pick found.
func (e *Engine) setByKeys(session string, t target, n *platform.Node, a setValueArgs, pick func() error) Result {
	beside, err := e.takeFront(t, &a.appArgs, focusNeed{what: "Choosing a value here", web: "browser_type"})
	if err != nil {
		return errorResult("%v", err)
	}
	opt, partial := a.optsFor(session, true), ""
	e.begin(t, 0, 0, false, &opt)
	e.moveCursor(session, n.X+n.W/2, n.Y+n.H/2, t.win.ID)
	if a.Foreground {
		err = e.inForeground(t, nil, pick)
	} else {
		err = pick()
	}
	if errors.Is(err, errChoiceUntold) {
		partial = fmt.Sprintf("%q was chosen in %s, but %v", clip(a.Value, 40), describe(n, t, 0, 0), err)
		opt.verdict, err = fmt.Sprintf("Result: not confirmed: %v.", err), nil
	}
	if err != nil {
		e.cursorFail(session)
		return errorResult("%v", err)
	}
	if !opt.quiet {
		settle()
	}
	r := e.state(t, fmt.Sprintf("Set the value of %s.%s", describe(n, t, 0, 0), beside), opt)
	r.partial = partial
	return r
}

// byHand says how to set a control of a page that kept its value.
func byHand(n *platform.Node) string {
	if n.Role == "AXSlider" {
		return "Click the place on it that stands for the value, then press_key Left or Right to the exact one; or drag its handle."
	}
	return "It may take it as from a person: click it, then click or type what it offers."
}
