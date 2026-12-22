package engine

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"time"

	"ucu/internal/platform"
)

// Finding elements by their text, so an agent can search instead of reading a whole
// window, wait for something to appear, and aim actions at "the OK button".

// match is an element whose label or value fits the query, best first.
type match struct {
	node  platform.Node
	score float64
}

// labelAndValue is what a query is compared with: label, then value.
func labelAndValue(n platform.Node) (string, string) {
	return n.Label, listedValue(n)
}

// findMatches ranks the elements that fit text (case-insensitive) and role: an exact
// label first, then a label containing it, then a value containing it; elements one can
// act on and visible ones break ties. role matches the names state listings use.
func findMatches(nodes []platform.Node, text, role string) []match {
	q := strings.ToLower(strings.TrimSpace(text))
	role = strings.ToLower(strings.TrimSpace(role))
	var out []match
	for _, n := range nodes {
		if role != "" && roleName(n) != role && strings.ToLower(n.Role) != role && strings.ToLower(n.Role) != "ax"+role {
			continue
		}
		label, value := labelAndValue(n)
		l, v := strings.ToLower(label), strings.ToLower(value)
		var s float64
		switch {
		case q == "":
			s = 1 // role only
		case l == q:
			s = 4
		case v == q:
			s = 3.5
		case strings.Contains(l, q):
			s = 3
		case strings.Contains(v, q):
			s = 2
		default:
			continue
		}
		if len(n.Actions) > 0 || n.TextInput {
			s += 0.5
		}
		if n.W <= 0 || n.H <= 0 {
			s -= 1
		}
		if n.Disabled {
			s -= 0.25
		}
		out = append(out, match{n, s})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	return out
}

// textBox is text found by recognition on the screenshot, in screenshot pixels.
type textBox = platform.TextBox

func findText(boxes []textBox, text string) []textBox {
	q := strings.ToLower(strings.TrimSpace(text))
	var out []textBox
	for _, b := range boxes {
		if q != "" && strings.Contains(strings.ToLower(b.Text), q) {
			out = append(out, b)
		}
	}
	return out
}

type findArgs struct {
	appArgs
	Text  string  `json:"text"`
	Role  string  `json:"role"`
	Limit flexInt `json:"limit"`
	OCR   *bool   `json:"ocr"`
}

// find lists the elements matching a text and/or role, without the rest of the window.
// When none match, text recognition on the screenshot is tried (unless ocr=false); an app
// read from screenshots only has nothing else to look in.
func (e *Engine) find(session string, a findArgs) Result {
	if strings.TrimSpace(a.Text) == "" && strings.TrimSpace(a.Role) == "" {
		return errorResult("pass text, role, or both")
	}
	t, err := resolveReadTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	limit := int(a.Limit)
	if limit <= 0 {
		limit = 10
	}
	quiet := platform.Quiet(t.app.PID)
	if quiet && strings.TrimSpace(a.Text) == "" {
		return errorResult("%s is read from screenshots only, which show no roles; pass text", t.app.Name)
	}
	var found []match
	if !quiet {
		snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
		if err != nil {
			return errorResult("%v", err)
		}
		found = findMatches(snap.Nodes, a.Text, a.Role)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s, window %d %q — %s\n", t.app.Name, t.win.ID, t.win.Title, describeQuery(a.Text, a.Role))
	for i, m := range found {
		if i == limit {
			fmt.Fprintf(&b, "… %d more; narrow the text or pass role\n", len(found)-limit)
			break
		}
		m.node.Depth = 0
		b.WriteString(formatNode(m.node, t.view) + "\n")
	}
	var unread error
	if len(found) == 0 && a.Text != "" && (quiet || a.OCR == nil || *a.OCR) {
		var boxes []textBox
		boxes, unread = e.ocrWindow(t)
		for i, box := range findText(boxes, a.Text) {
			if i == limit {
				break
			}
			fmt.Fprintf(&b, "text %q @%d,%d (recognized on the screenshot; no element: use x,y)\n", box.Text, box.X+box.W/2, box.Y+box.H/2)
			found = append(found, match{})
		}
	}
	if unread != nil {
		fmt.Fprintf(&b, "No element matches, and text in the window's picture could not be read (%v), so it may be there all the same.\n", unread)
	} else if len(found) == 0 {
		b.WriteString("No match. Check the spelling, try a shorter fragment, scroll if it may be further down a list, or read the window with get_app_state.\n")
	}
	return Result{Text: b.String()}
}

func describeQuery(text, role string) string {
	switch {
	case text != "" && role != "":
		return fmt.Sprintf("%s elements matching %q:", role, text)
	case text != "":
		return fmt.Sprintf("elements matching %q:", text)
	}
	return role + " elements:"
}

// ocrWindow recognizes text on a fresh screenshot of the window.
func (e *Engine) ocrWindow(t target) ([]textBox, error) {
	pw, ph := t.view.PixelSize()
	png, err := platform.CaptureWindow(t.win.ID, pw, ph)
	if err != nil {
		return nil, err
	}
	return recognize(png)
}

// recognize reads the text on a picture, once more when that fails: taken for no text, a
// failure tells an agent the window is empty, or that what it waits for is gone.
func recognize(png []byte) ([]textBox, error) {
	boxes, err := platform.OCR(png)
	if err != nil {
		boxes, err = platform.OCR(png)
	}
	return boxes, err
}

// locateText resolves the element an action names by its text (target, optional role):
// the best match.
func locateText(t target, text, role string) (*platform.Node, error) {
	return locate(t, text, role, false)
}

// locateField is locateText for text to be typed: a field that takes it comes before what
// does not. "终端 1，终端" named a terminal's tab button and its input alike, and the text
// went to the tab (Grok Build in Chrome, 2026-12-19).
func locateField(t target, text string) (*platform.Node, error) {
	return locate(t, text, "", true)
}

func fieldsFirst(found []match) {
	takes := func(m match) bool { return m.node.TextInput && m.node.W > 0 }
	sort.SliceStable(found, func(i, j int) bool { return takes(found[i]) && !takes(found[j]) })
}

func locate(t target, text, role string, field bool) (*platform.Node, error) {
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return nil, err
	}
	found := findMatches(snap.Nodes, text, role)
	if field {
		fieldsFirst(found)
	}
	if len(found) == 0 || found[0].node.W <= 0 {
		return nil, fmt.Errorf("no element matching %q in %s; scroll if it may be further down a list, use find, or get_app_state with ocr=true for text that is not an element", text, t.app.Name)
	}
	n := found[0].node
	return &n, nil
}

type waitArgs struct {
	appArgs
	Text    string  `json:"text"`
	Role    string  `json:"role"`
	Gone    bool    `json:"gone"`
	Timeout float64 `json:"timeout"`
	OCR     bool    `json:"ocr"`
}

// waitFor polls the window until an element matching text/role appears (or, with gone,
// disappears), so agents do not have to read the window again and again. A window that
// cannot be read tells neither way; one that closed, or whose app quit, holds nothing.
// Polling never asks an app for a window, as acting on it would.
func (e *Engine) waitFor(session string, a waitArgs) Result {
	if strings.TrimSpace(a.Text) == "" && strings.TrimSpace(a.Role) == "" {
		return errorResult("pass text, role, or both")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 10
	}
	timeout = min(timeout, 60)
	start := time.Now()
	var deadline time.Time
	if runtime.GOOS == "windows" && a.Gone {
		deadline = start.Add(time.Duration(timeout * float64(time.Second)))
	}
	var seen target // the window last read
	for {
		if err := e.ended(); err != nil { // paused, the app shut off or the screen locked while it waits
			return errorResult("%v", err)
		}
		present, desc, closed := false, "", false
		t, err := readTargetNoReopen(a.App, a.Window)
		switch {
		case err == nil:
			quiet := platform.Quiet(t.app.PID)
			if quiet && strings.TrimSpace(a.Text) == "" {
				return errorResult("%s is read from screenshots only, which show no roles; wait for text", t.app.Name)
			}
			seen = t
			present, desc, err = e.lookFor(t, a, quiet, deadline)
		case seen.win.ID != 0:
			open, lerr := listedWindows(seen.app.PID)
			closed = lerr == nil && !open[seen.win.ID]
		}
		waited := time.Since(start).Seconds()
		if (err == nil || closed) && present != a.Gone {
			note := fmt.Sprintf("Appeared after %.1f s: %s", waited, desc)
			if a.Gone {
				note = fmt.Sprintf("Gone after %.1f s.", waited)
			}
			if closed || a.Screenshot == nil || !*a.Screenshot { // the match is usually all an agent needs
				return Result{Text: note}
			}
			return e.state(t, note, a.optsFor(session, false))
		}
		if waited >= timeout {
			if err != nil && !closed {
				return errorResult("%s could not be checked for %.0f s: %v", describeQuery(a.Text, a.Role), timeout, err)
			}
			what := "did not appear"
			if a.Gone {
				what = "is still there"
			}
			return errorResult("%s %s after %.0f s; read the window with get_app_state to see what it shows", describeQuery(a.Text, a.Role), what, timeout)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// Windows requests the entire UI Automation tree even for a short listing.
// A running system call cannot be interrupted. Only its reader may outlive the wait.
func waitSnapshot(t target, deadline time.Time) (*platform.Snapshot, error) {
	if deadline.IsZero() {
		return platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	}
	if left := time.Until(deadline); left > 0 {
		var snap *platform.Snapshot
		var err error
		done := make(chan struct{})
		go func() {
			snap, err = seeNodes(t)
			close(done)
		}()
		select {
		case <-done:
			return snap, err
		case <-time.After(left):
		}
	}
	return nil, fmt.Errorf("the window did not finish loading; disappearance cannot be confirmed")
}

// lookFor reads the window once for waitFor: whether a match is there, and how it shows.
// An app read from screenshots only (quiet) is looked at with text recognition, which
// otherwise runs when asked for. An error is a window that could not be read.
func (e *Engine) lookFor(t target, a waitArgs, quiet bool, deadline time.Time) (bool, string, error) {
	if !quiet {
		snap, err := waitSnapshot(t, deadline)
		if err != nil {
			return false, "", err
		}
		found := findMatches(snap.Nodes, a.Text, a.Role)
		if snap.Truncated && a.Gone && len(found) == 0 && deadline.IsZero() {
			snap, err = seeNodes(t)
			if err != nil {
				return false, "", err
			}
			found = findMatches(snap.Nodes, a.Text, a.Role)
		}
		if len(found) > 0 && found[0].node.W > 0 {
			n := found[0].node
			n.Depth = 0
			return true, formatNode(n, t.view), nil
		}
		if snap.Truncated && a.Gone {
			return false, "", fmt.Errorf("the listing is incomplete; disappearance cannot be confirmed")
		}
	}
	if strings.TrimSpace(a.Text) == "" || !a.OCR && !quiet {
		return false, "", nil
	}
	boxes, err := e.ocrWindow(t)
	if err != nil {
		return false, "", err
	}
	if found := findText(boxes, a.Text); len(found) > 0 {
		b := found[0]
		return true, fmt.Sprintf("text %q @%d,%d (recognized on the screenshot)", b.Text, b.X+b.W/2, b.Y+b.H/2), nil
	}
	return false, "", nil
}

// elementFor resolves the element an action names: by id, or by its text (target).
func elementFor(t target, id flexInt, text, role string) (*platform.Node, error) {
	if id != 0 {
		return platform.AXInfo(t.app.PID, t.win.ID, int(id))
	}
	if strings.TrimSpace(text) != "" {
		return locateText(t, text, role)
	}
	return nil, nil
}
