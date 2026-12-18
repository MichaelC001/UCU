package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ucu/internal/platform"
)

// What a program sees of an app; variables for tests.
var (
	seeTarget = func(app, window string, first bool) (target, error) {
		if first {
			return resolveTarget(app, window)
		}
		return targetNoReopen(app, window)
	}
	seeNodes = func(t target) (*platform.Snapshot, error) {
		return platform.AXSnapshot(t.app.PID, t.win.ID, programNodes, 0, 0)
	}
	seeNode = func(t target, id int) (*platform.Node, error) {
		return platform.AXInfo(t.app.PID, t.win.ID, id)
	}
)

// What an observation sees; variables for tests.
var (
	windowsOf = platform.Windows
	treeOf    = platform.AXSnapshot
	appRuns   = func(pid int) bool { _, ok := platform.AppByPID(pid); return ok }
)

// windowsBefore is windowsOf for what comes ahead of an action, where the same question is asked
// several times in a row and takes 6 ms each (macOS 27.2, 2026-12-14). After one it would miss
// a window that has just closed: Escape in a save panel was not seen to close anything.
// An action about to go out ends what is kept (forgetWindows).
var windowsBefore, forgetWindows = keptBriefly(func(pid int) ([]platform.Window, error) { return windowsOf(pid) })

// keptBriefly answers the same question asked again within 20 ms.
func keptBriefly(list func(int) ([]platform.Window, error)) (ask func(int) ([]platform.Window, error), forget func()) {
	var mu sync.Mutex
	var pid int
	var at time.Time
	var kept []platform.Window
	ask = func(of int) ([]platform.Window, error) {
		mu.Lock()
		defer mu.Unlock()
		if of == pid && time.Since(at) < 20*time.Millisecond {
			return slices.Clone(kept), nil
		}
		wins, err := list(of)
		if err == nil {
			pid, at, kept = of, time.Now(), slices.Clone(wins)
		}
		return wins, err
	}
	forget = func() {
		mu.Lock()
		defer mu.Unlock()
		at = time.Time{}
	}
	return ask, forget
}

// How a program names the element it acts on (see aim in internal/script/api.js), and the
// look for it: anew each time, waiting for it to come, and never guessing among several.

// wording is a name or value a program asks for: the exact text, or a regular expression.
type wording struct {
	Is string `json:"is"`
	Re string `json:"re"`
	I  bool   `json:"i"`

	re *regexp.Regexp
}

func (w *wording) compile() (err error) {
	if w == nil || w.Re == "" {
		return nil
	}
	expr := w.Re
	if w.I {
		expr = "(?i)" + expr
	}
	w.re, err = regexp.Compile(expr)
	return err
}

// fits compares as a person reads: case, outer spaces and line breaks aside. Text that has more
// to it does not fit: "已保存 0/3 项" is not "已保存", and neither is a name a listing has cut
// off, which two elements may share (near says what to do then).
func (w *wording) fits(full string) bool {
	if w == nil {
		return true
	}
	if w.re != nil {
		return w.re.MatchString(full)
	}
	return plainWords(w.Is) == plainWords(full)
}

func (w *wording) String() string {
	if w.Re != "" {
		return "/" + w.Re + "/"
	}
	return fmt.Sprintf("%q", w.Is)
}

func plainWords(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// aim is the target of a program's action: a point of the screenshot, an element it was
// given before (ID, with the role and name it had then), or what to look for.
type aim struct {
	X         *float64 `json:"x"`
	Y         *float64 `json:"y"`
	ID        int      `json:"id"`
	Ref       int64    `json:"ref"` // what its row showed then (program_record.go)
	Role      string   `json:"role"`
	Name      *wording `json:"name"`
	Value     *wording `json:"value"`
	Text      string   `json:"text"`      // the exact name or value
	TextMatch *wording `json:"textMatch"` // or an expression either fits
	Nth       *int     `json:"nth"`       // which of several, from 0

	native bool // Role is the system's name for it, e.g. AXTextField, which covers search fields
}

func (a *aim) point() bool { return a != nil && a.X != nil && a.Y != nil }

func (a *aim) String() string {
	if a == nil {
		return "anything"
	}
	if a.point() {
		return fmt.Sprintf("the point %.0f,%.0f", *a.X, *a.Y)
	}
	s := strings.TrimSpace(a.Role)
	if s == "" {
		s = "element"
	}
	if a.ID != 0 {
		s = fmt.Sprintf("%d %s", a.ID, s)
	}
	switch {
	case a.Name != nil:
		s += " " + a.Name.String()
	case a.TextMatch != nil:
		s += " " + a.TextMatch.String()
	case a.Text != "":
		s += fmt.Sprintf(" %q", a.Text)
	}
	if a.Value != nil {
		s += " with the value " + a.Value.String()
	}
	if a.Nth != nil {
		s += fmt.Sprintf(" (nth %d)", *a.Nth)
	}
	return s
}

func (a *aim) fits(n platform.Node) bool {
	if a == nil {
		return true
	}
	if a.ID != 0 && a.ID != n.ID {
		return false
	}
	if r := strings.ToLower(strings.TrimSpace(a.Role)); r != "" && roleName(n) != r &&
		!(r == "row" && itemRole != "" && n.Role == itemRole) &&
		!(r == "switch" && n.Web && n.Role == "AXCheckBox") {
		if own := strings.ToLower(n.Role); !a.native || own != r && own != "ax"+r {
			return false
		}
	}
	name, value := shownName(n), strings.TrimSpace(listedValue(n))
	switch {
	case a.Text != "":
		w := wording{Is: a.Text}
		return w.fits(name) || w.fits(value)
	case a.TextMatch != nil && !a.TextMatch.fits(name) && !a.TextMatch.fits(value):
		return false
	}
	return a.Name.fits(name) && a.Value.fits(value)
}

// fitsRow is fits for a row of several cells that is shown in one line: it goes by its first
// cell too, as by a file's name. Of other elements a part of the name is not enough: "Save"
// pressed "Save · Save a copy" (review of 2026-12-14).
func (a *aim) fitsRow(n platform.Node, cells []string) bool {
	if a == nil || a.ID != 0 || len(cells) < 2 || n.Role != "AXRow" && (itemRole == "" || n.Role != itemRole) {
		return false
	}
	n.Label, n.Value = cells[0], nil
	return a.fits(n)
}

// shownName is an element's name as the listing shows it: a text without one is its value.
func shownName(n platform.Node) string {
	if n.Label == "" && n.Role == "AXStaticText" {
		return asShown(n.Value)
	}
	return n.Label
}

// wanted says what an action needs of its element, which tells a field from its caption.
var wanted = map[string]func(platform.Node) bool{
	"act": func(n platform.Node) bool { return !passiveRoles[n.Role] || len(n.Actions) > 0 },
	"write": func(n platform.Node) bool {
		return n.TextInput || n.Choice || n.Role == "AXPopUpButton" || n.Role == "AXComboBox" || n.Role == "AXSlider" || n.Role == "AXIncrementor" || n.Role == "AXDateTimeArea"
	},
	"choose": func(n platform.Node) bool {
		return n.Choice || menuRoles[n.Role] || n.Role == "AXComboBox"
	},
	"check": turnsOn,
}

type lookArgs struct {
	appArgs
	Aim     *aim    `json:"aim"`
	Want    string  `json:"want"`    // a key of wanted; elements that do not fit count only when none does
	Timeout float64 `json:"timeout"` // milliseconds to wait for it
	Gone    bool    `json:"gone"`    // wait until there is none
	Any     bool    `json:"any"`     // several will do: it is only waited for
	All     bool    `json:"all"`     // every match there is now, without waiting
	Read    bool    `json:"read"`    // the program goes by what a page shows: its last action is waited for (webSettled)

	rows  map[int]*rowText // of the window, where a row fits along with its parts
	cells map[int][]string // of its rows
}

// programTools are the calls only a program makes, through Call like the others: what they
// find goes to the program.
var programTools = map[string]ToolSpec{
	"look": {Name: "find", run: bind((*Engine).look), waits: true},
}

// look finds the one element a program aims at.
func (e *Engine) look(session string, a lookArgs) Result {
	if a.Aim != nil {
		for _, w := range []*wording{a.Aim.Name, a.Aim.Value, a.Aim.TextMatch} {
			if err := w.compile(); err != nil {
				return errorResult("%v", err)
			}
		}
	}
	if a.Aim != nil && a.Aim.ID != 0 && !a.Gone { // one that is gone does not come back
		a.Timeout = min(a.Timeout, 300)
	}
	deadline := time.Now().Add(time.Duration(a.Timeout) * time.Millisecond)
	e.prog.seeks = a.Want != "" && !a.All && !a.Gone
	var since time.Time
	var same []platform.Node
	var last *target // as it was read
	for first := true; ; first = false {
		t, err := seeTarget(a.App, a.Window, first)
		var nodes []platform.Node
		if err == nil {
			if err := e.prog.mayRead(t.app); err != nil {
				return errorResult("%v", err)
			}
			if platform.Quiet(t.app.PID) {
				return errorResult("%s is read from its picture only: use ocr() or screenshot(), and click [x, y]", t.app.Name)
			}
			nodes, err = e.prog.read(t, a)
		}
		if err == nil && e.prog.seeks {
			for _, r := range e.prog.relied {
				if err := r.stands(nodes); err != nil {
					return errorResult("%v", err)
				}
			}
		}
		if err == nil && a.Gone && len(nodes) == 0 {
			err = errors.New("the window shows no elements now") // as one does whose app is busy
		}
		if err != nil && a.Gone && windowGone(a, last) {
			nodes, err, e.prog.cut = nil, nil, false
		}
		if err != nil || last == nil || last.key() != t.key() {
			same = nil
		}
		if err == nil {
			last = &t
			if itemRole != "" {
				a.rows = e.prog.rows
			}
			a.cells = e.prog.cells
			found, why := choose(nodes, a)
			if len(found) == 1 {
				if err := e.prog.sameRow(a.Aim, found[0]); err != nil {
					if !a.All && !a.Gone {
						return errorResult("%v", err)
					}
					found = nil
				}
			}
			if len(found) == 0 && e.prog.cut {
				why += fmt.Sprintf(" (among its first %d elements; scroll to it, or name a window with less)", programNodes)
			} else if len(found) == 0 && inViewOnly && !a.All && !a.Gone && a.Aim != nil && a.Aim.ID == 0 {
				why += ". Only what is in view is listed: scroll to it, if it is further down"
			}
			if len(found) == 0 && !a.Gone {
				actual := containsText(a.Aim, nodes)
				if actual != "" && a.All {
					e.prog.tell("nothing reads exactly %s; the window shows %q. A regex fits a text that has more to it", a.Aim, clip(actual, 120))
				}
				// A text waited for longer than usual ends the wait when it is there with more to
				// it and nothing moves. A program that waits past 10 s knows that it will be slow.
				if actual == "" || a.All || a.Want != "" || a.Timeout <= 3000 || a.Timeout > 10000 || same == nil || !stableElements(same, nodes) {
					same, since = slices.Clone(nodes), time.Now()
				} else if time.Since(since) >= 3*time.Second {
					return errorResult("nothing reads exactly %s. The window shows %q: if that is it, wait for a regex", a.Aim, clip(actual, 120))
				}
			}
			if len(found) == 0 && e.prog.cut && (a.Gone || a.All && a.Aim != nil) {
				err = errors.New("incomplete listing: absence could not be confirmed")
			} else if a.All || len(found) > 0 && (why == "" || a.Any) && !a.Gone || a.Gone && len(found) == 0 {
				e.prog.found = found
				return Result{Text: fmt.Sprintf("%d of %d elements", len(found), len(nodes))}
			}
			if len(found) > 1 && !a.Gone { // waiting does not make it clear which
				return errorResult("%s", why)
			}
			if err == nil {
				err = errors.New(why)
			}
			if a.Gone && len(found) > 0 {
				err = fmt.Errorf("%s is still there", a.Aim)
			}
		}
		if why := e.prog.over(); why != "" {
			return errorResult("%s", why)
		}
		if !time.Now().Before(deadline) {
			if a.Timeout > 0 {
				return errorResult("%v (waited %.1f s)", err, a.Timeout/1000)
			}
			return errorResult("%v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// containsText is a text of the window that has more to it than the one a program asks for. It
// is only told: a partial name never selects an element.
func containsText(a *aim, nodes []platform.Node) string {
	if a == nil || a.ID != 0 {
		return ""
	}
	holds := func(text, part string) bool {
		part = plainWords(part)
		return len([]rune(part)) > 1 && strings.Contains(plainWords(text), part)
	}
	for _, n := range nodes {
		if secret(&n) {
			continue
		}
		name, value := shownName(n), listedValue(n)
		for _, v := range []string{name, value} {
			if holds(v, a.Text) {
				return v
			}
		}
		if a.Name != nil && holds(name, a.Name.Is) {
			return name
		}
		if a.Value != nil && holds(value, a.Value.Is) {
			return value
		}
	}
	return ""
}

// windowGone is whether the window something is waited to go from is closed for certain, or its
// app has ended. An app that is busy cannot be read either: "Saving" was taken for gone at
// that, and what came next could have cut it short.
func windowGone(a lookArgs, last *target) bool {
	pid, window := 0, uint32(0)
	if last != nil {
		pid, window = last.app.PID, last.win.ID
	} else {
		pid, _ = strconv.Atoi(a.App)
		id, _ := strconv.ParseUint(a.Window, 10, 32)
		window = uint32(id)
		if pid == 0 {
			app, err := resolveApp(a.App)
			if err != nil {
				return false
			}
			pid = app.PID
		}
	}
	if !appRuns(pid) {
		return true
	}
	all, err := windowsOf(pid)
	return err == nil && window != 0 && !slices.ContainsFunc(all, func(w platform.Window) bool { return w.ID == window })
}

func stableElements(a, b []platform.Node) bool {
	return slices.EqualFunc(a, b, func(x, y platform.Node) bool { return x.ID == y.ID && x.Depth == y.Depth && sigOf(x) == sigOf(y) })
}

// Limits for what is read after an action, from when that was done.
const (
	answerTime = 400 * time.Millisecond // a window that shows nothing of it yet may take so long to
	restTime   = 700 * time.Millisecond // and so long to come to rest, from the first look
)

// read is the window's elements for the program, named as the listing names them. What it
// decides by, as opposed to the element it acts on next, is read once that has come to rest.
func (p *program) read(t target, a lookArgs) ([]platform.Node, error) {
	fresh := time.Since(p.actedAt) < settleTime
	p.early = fresh && p.proven && p.seeks
	pending := !p.seeks && !p.actedAt.IsZero() && p.stableAt.Before(p.actedAt)
	quick := pending && p.filledIn && !a.Gone && a.Aim != nil
	if pending && !quick {
		p.settled()
	}
	read := func() (*platform.Snapshot, error) {
		if p.e != nil {
			if err := p.e.ended(); err != nil {
				return nil, err
			}
			if err := p.mayRead(t.app); err != nil {
				return nil, err
			}
		}
		return seeNodes(t)
	}
	snap, err := read()
	if err != nil {
		return nil, err
	}
	if quick {
		if r := reliedOn(snap, a, p.line); r != nil {
			p.relied = append(slices.DeleteFunc(p.relied, func(o relied) bool { return o.n.ID == r.n.ID }), *r)
			pending = false
		} else {
			p.settled()
			if snap, err = read(); err != nil {
				return nil, err
			}
		}
	}
	if p.seeks && fresh && !p.early && (p.after == nil || !p.after.diff(listingFrom(snap)).empty()) {
		// The last action is still changing things: a row found now may be gone in a moment.
		p.settled()
		if snap, err = read(); err != nil {
			return nil, err
		}
	}
	if pending {
		if snap, err = p.rested(snap, read, a); err != nil {
			return nil, err
		}
		p.stableAt = time.Now()
	}
	p.last, p.readNow, p.readAt = &t, listingOf(snap.Nodes), time.Now()
	text := map[int]string{}
	for _, n := range snap.Nodes {
		text[n.ID] = nodeText(n)
	}
	nodes := asListed(snap.Nodes)
	p.rows = rowsOf(snap.Nodes)
	p.cells, p.cut = map[int][]string{}, snap.Truncated
	for _, n := range nodes {
		for _, id := range append([]int{n.ID}, n.Folded...) {
			if len(n.Folded) > 0 && text[id] != "" {
				p.cells[n.ID] = append(p.cells[n.ID], text[id])
			}
		}
	}
	if itemRole != "" {
		p.items = itemCells(snap.Nodes)
		maps.Copy(p.cells, p.items)
	}
	return nodes, nil
}

// relied is a control a program read right after it had filled a field. What that leads to may
// still come, as a search does to its list, so a list is waited for (rested). A drop-down list
// or a button seldom changes at that, and 0.25 s for each made a form of five rows take 6.4 s
// instead of 5.1 (2026-12-14): its answer is given at once, and the window read for the next
// action tells whether it still holds.
type relied struct {
	n    platform.Node
	line int
}

var settledControls = map[string]bool{"AXPopUpButton": true, "AXButton": true, "AXMenuButton": true, "AXSlider": true, "AXIncrementor": true}

// reliedOn is the one such control a program asks for, or nil.
func reliedOn(snap *platform.Snapshot, a lookArgs, line int) *relied {
	a.All, a.rows = true, nil
	found, _ := choose(asListed(snap.Nodes), a)
	if len(found) != 1 || found[0].Web || !settledControls[found[0].Role] && !turnsOn(found[0]) || rowsOf(snap.Nodes)[found[0].ID] != nil {
		return nil
	}
	return &relied{found[0], line}
}

// stands tells, as the next action is about to be done, when what the program went by changed.
func (r relied) stands(nodes []platform.Node) error {
	for _, n := range nodes {
		if n.ID == r.n.ID {
			if n.Label == r.n.Label && n.Disabled == r.n.Disabled && asShown(n.Value) == asShown(r.n.Value) && n.Selected == r.n.Selected {
				return nil
			}
			return fmt.Errorf("%s was read at line %d and is %s now, which the field filled before may have led to: read it again before going on", brief(r.n), r.line, brief(n))
		}
	}
	return fmt.Errorf("%s was read at line %d and is gone now: read the window again before going on", brief(r.n), r.line)
}

// asListed are the elements of a window as the listing shows them.
func asListed(all []platform.Node) []platform.Node {
	var main, menu []platform.Node
	for _, n := range all {
		if n.Menu {
			menu = append(menu, n)
		} else {
			main = append(main, n)
		}
	}
	return append(hideWrappers(compactNodes(main)), hideWrappers(liftDepth(menu))...)
}

// rested is the window once what the last action led to is there and stays. A list that a
// search has yet to change looked at rest after 150 ms, and the old rows were taken for the
// answer (review of 2026-12-14): so a window that shows nothing but the action itself gets
// answerTime. A clock or a progress bar never stays: then what is looked for has to.
func (p *program) rested(snap *platform.Snapshot, read func() (*platform.Snapshot, error), a lookArgs) (*platform.Snapshot, error) {
	base := p.after
	if _, cut := base[unread]; cut || base == nil {
		base = listingFrom(snap)
	}
	moved := p.moved
	same := a
	same.All = true
	wanted := func(s *platform.Snapshot) []platform.Node {
		found, _ := choose(asListed(s.Nodes), same)
		return found
	}
	var found []platform.Node
	var since time.Time // when what is looked for was first seen as it is
	for began := time.Now(); ; {
		moved = moved || base.diff(listingFrom(snap)).certain() > 0
		was := snap
		time.Sleep(40 * time.Millisecond)
		var err error
		if snap, err = read(); err != nil {
			return nil, err
		}
		waited := time.Since(p.actedAt)
		if was.Truncated == snap.Truncated && stableElements(was.Nodes, snap.Nodes) && (moved || waited >= answerTime) {
			return snap, nil
		}
		if waited < answerTime {
			continue
		}
		now := wanted(snap)
		if since.IsZero() || !stableElements(found, now) {
			found, since = now, time.Now()
		} else if a.Aim != nil && time.Since(since) >= 200*time.Millisecond {
			return snap, nil
		}
		if time.Since(began) >= restTime {
			if a.Aim != nil && !a.Any && !slices.EqualFunc(found, wanted(was), func(x, y platform.Node) bool { return x.ID == y.ID }) {
				return nil, fmt.Errorf("the window keeps changing, so whether %s is there is not certain yet: wait for it (waitFor, waitGone)", a.Aim)
			}
			p.tell("the window kept changing while it was read")
			return snap, nil
		}
	}
}

// choose picks the elements that fit. With one (or any number, for all) why is "";
// otherwise it says what is wrong, in words the agent can correct its program by.
func choose(nodes []platform.Node, a lookArgs) (found []platform.Node, why string) {
	for _, n := range nodes {
		if (a.Aim.fits(n) || a.Aim.fitsRow(n, a.cells[n.ID])) && (a.All || n.W > 0 && n.H > 0 || n.Menu) {
			found = append(found, n)
		}
	}
	if len(found) == 0 && a.Aim != nil && a.Aim.Role != "" && !a.Aim.native {
		as := *a.Aim
		as.native = true
		a.Aim = &as
		if found, why = choose(nodes, a); len(found) > 0 {
			return found, why
		}
		as.native = false
		found = nil
	}
	if a.All {
		if a.Aim != nil && a.Aim.Nth != nil {
			i := *a.Aim.Nth
			if i < 0 || i >= len(found) {
				return nil, ""
			}
			return found[i : i+1], ""
		}
		return found, ""
	}
	if a.rows != nil && a.Want != "write" && a.Want != "check" && a.Want != "choose" {
		found = withoutParts(found, a.rows)
	}
	if fits := wanted[a.Want]; fits != nil && len(found) > 1 {
		var better []platform.Node
		for _, n := range found {
			if fits(n) {
				better = append(better, n)
			}
		}
		if len(better) > 0 {
			found = better
		}
	}
	if a.Aim != nil && a.Aim.Nth != nil {
		if i := *a.Aim.Nth; i >= 0 && i < len(found) {
			found = found[i : i+1]
		} else {
			return nil, outOfRange(a.Aim, len(found))
		}
	}
	switch {
	case len(found) == 0:
		return nil, fmt.Sprintf("no %s is there%s", a.Aim, near(nodes, a))
	case len(found) > 1:
		return found, fmt.Sprintf("%d elements fit %s: %s. role, value or nth says which, or pass one of elements()", len(found), a.Aim, briefly(found))
	case a.Want != "" && found[0].Disabled:
		return found, fmt.Sprintf("%s is disabled", brief(found[0]))
	}
	return found, ""
}

// outOfRange answers an nth past the last. A model that counted from 1 read "nth 4: 4 fit" as
// one missing from the window, and went on one row too low (Codex, 2026-12-14).
func outOfRange(a *aim, n int) string {
	if n == 0 {
		return fmt.Sprintf("no %s is there", a)
	}
	return fmt.Sprintf("there is no %s: %d fit, which are nth 0 to %d", a, n, n-1)
}

// near names what the program may have meant instead.
func near(nodes []platform.Node, a lookArgs) string {
	if a.Aim == nil || a.Aim.ID != 0 {
		return " any more: the app drew it anew, so say which by role, name or nth instead of passing the one you had"
	}
	word := plainWords(a.Aim.Text)
	if a.Aim.Name != nil && a.Aim.Name.re == nil {
		word = plainWords(a.Aim.Name.Is)
	}
	cutOff := strings.HasSuffix(word, "…")
	word = strings.TrimRight(word, "….")
	var like, same []platform.Node
	byRole := aim{Role: a.Aim.Role}
	for _, n := range nodes {
		name := plainWords(shownName(n) + " " + listedValue(n))
		if word != "" && name != "" && (strings.Contains(name, word) || len([]rune(shownName(n))) > 1 && strings.Contains(word, plainWords(shownName(n)))) {
			like = append(like, n)
		} else if a.Aim.Role != "" && byRole.fits(n) {
			same = append(same, n)
		}
	}
	if like = append(like, same...); len(like) == 0 {
		return ". It may be out of view (scroll), still to come (waitFor), in another window (a.windows()) or only in the picture (a.ocr())"
	}
	if cutOff {
		return ". There is: " + briefly(like) + ". A name that ends in … here is longer: use a regex of how it begins"
	}
	return ". There is: " + briefly(like)
}

func briefly(nodes []platform.Node) string {
	var out []string
	for i, n := range nodes {
		if i == 8 {
			out = append(out, fmt.Sprintf("%d more", len(nodes)-i))
			break
		}
		out = append(out, brief(n))
	}
	return strings.Join(out, ", ")
}

// brief names an element in a message: 24 button "Add".
func brief(n platform.Node) string {
	s := fmt.Sprintf("%d %s", n.ID, roleName(n))
	if name := shownName(n); name != "" {
		s += fmt.Sprintf(" %q", clip(name, 40))
	}
	if v := strings.TrimSpace(listedValue(n)); v != "" && v != shownName(n) && !secret(&n) {
		s += fmt.Sprintf(" = %q", clip(v, 40))
	}
	return s
}

// named is brief without the value, which the step is about to change.
func named(n platform.Node) string {
	n.Value = nil
	return brief(n)
}

// checked is whether a check box, radio button or switch is "on", "off" or, for some of what
// it stands for, "mixed"; ok is false for others.
func checked(n platform.Node) (is string, ok bool) {
	if !turnsOn(n) {
		return "", false
	}
	switch v := listedValue(n); {
	case v == "mixed":
		return v, true
	case v == "on" || n.Role == "AXRadioButton" && v == "" && n.Selected:
		return "on", true
	case v == "off":
		return v, true
	}
	return "", false // it does not tell
}

// element is an element as a program gets it. x and y are its middle in screenshot pixels.
type element struct {
	ID       int      `json:"id"`
	Ref      int64    `json:"ref,omitempty"`
	Role     string   `json:"role"`
	Name     string   `json:"name"`
	Value    any      `json:"value,omitempty"`
	Checked  *bool    `json:"checked,omitempty"`
	Selected bool     `json:"selected,omitempty"`
	Focused  bool     `json:"focused,omitempty"`
	Enabled  bool     `json:"enabled"`
	X        int      `json:"x"`
	Y        int      `json:"y"`
	W        int      `json:"w"`
	H        int      `json:"h"`
	Depth    int      `json:"depth"`
	Menu     bool     `json:"menu,omitempty"`
	Row      bool     `json:"row,omitempty"` // of a list or table
	Cells    []string `json:"cells,omitempty"`
	Actions  []string `json:"actions,omitempty"`
}

func (p *program) element(n platform.Node) element {
	v := p.last.view
	el := element{ID: n.ID, Ref: p.refOf(n.ID), Role: roleName(n), Name: shownName(n), Selected: n.Selected, Focused: n.Focused,
		Enabled: !n.Disabled, W: int(n.W * v.Scale), H: int(n.H * v.Scale), Depth: n.Depth, Menu: n.Menu, Cells: p.cells[n.ID]}
	el.X, el.Y = v.ToPixel(n.X+n.W/2, n.Y+n.H/2)
	if v := listedValue(n); v != "" || n.Value != nil && !turnsOn(n) {
		el.Value = v
	}
	el.Row = el.Role == "row"
	if itemRole != "" {
		_, el.Row = p.items[n.ID]
	}
	if is, ok := checked(n); ok && is != "mixed" {
		on := is == "on"
		el.Checked = &on
	}
	for _, a := range n.Actions {
		if a = strings.TrimPrefix(a, "AX"); !quietActions[a] {
			el.Actions = append(el.Actions, a)
		}
	}
	return el
}

// programArgs are the arguments of a program's request.
type programArgs struct {
	App     string         `json:"app"`
	Window  string         `json:"window"`
	Tool    string         `json:"tool"`
	Target  *aim           `json:"target"`
	To      *aim           `json:"to"`
	Args    map[string]any `json:"args"`
	Value   string         `json:"value"`
	On      bool           `json:"on"`
	MS      float64        `json:"ms"`
	Timeout *float64       `json:"timeout"`
	Gone    bool           `json:"gone"`
	Any     bool           `json:"any"`
	About   string         `json:"about"`
	Tab     flexInt        `json:"tab"` // of a page (program_web.go)
}

func (a programArgs) with(extra map[string]any) map[string]any {
	out := map[string]any{"app": a.App}
	if a.Window != "" {
		out["window"] = a.Window
	}
	for k, v := range a.Args {
		if k != "timeout" {
			out[k] = v
		}
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func decodeArgs(raw json.RawMessage) (a programArgs, err error) {
	err = json.Unmarshal(raw, &a)
	if a.Args == nil {
		a.Args = map[string]any{}
	}
	return a, err
}
