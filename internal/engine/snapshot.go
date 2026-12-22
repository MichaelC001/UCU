package engine

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"ucu/internal/platform"
)

// stateOpts shapes the state returned after a call.
type stateOpts struct {
	quiet   bool      // nothing is read or sent: the program that acts reads the control back (appArgs.Quiet)
	actedAt time.Time // when the action was through, where that is less than settleTime before the reading
	// What the caller is sent.
	shot       shotMode // the screenshot
	asked      bool     // the caller asked for it
	imgFormat  string   // "", "png", "jpeg", "auto"
	imgQuality int      // 1-100 JPEG quality (default 85)
	ocr        ocrMode  // text recognized on the screenshot
	annotate bool     // element boxes and ids drawn on the screenshot
	scope    int      // only this element's subtree
	overview bool     // shallow listing with descendant counts
	session  string   // whose view this is: changes are listed against what it saw last; "" lists all

	// The action the state follows, if any; begin and settleDirect fill in the rest.
	action     bool          // the call changed something: lead with what changed
	takesFocus bool          // the agent allowed this action to bring the app forward
	keepsFront bool          // a platform-specific guard is already watching the foreground
	blind      bool          // the action went to bare coordinates: only pixels can confirm it
	probe      *probe        // the window just before the action, for the verdict
	putBacks   int           // platform.PutBacks before the action
	verdict    string        // whether it did anything, when the action found out itself
	did        *bool         // what the verdict says, for a program; nil when that is not certain
	retry      time.Duration // read once more after this long if the elements show no change yet
	after      *program      // the action was this whole program
	ignored    string        // what the verdict advises when nothing visibly changed; "" for the usual
}

func (o *stateOpts) keepFileKeys(wid uint32) func() {
	if !o.takesFocus {
		if stop := platform.KeepBackgroundFileKeys(wid); stop != nil {
			o.keepsFront = true
			return stop
		}
	}
	return func() {}
}

// shotMode is when the caller is sent the screenshot.
type shotMode int

const (
	shotNever shotMode = iota
	shotAlways
	shotIfUnchanged // only when the elements cannot show what the action did
)

// ocrMode is when text is recognized on the screenshot.
type ocrMode int

const (
	ocrAuto    ocrMode = iota // when the screenshot is sent and the elements say too little
	ocrInstead                // when the elements say too little, the screenshot sent or not
	ocrOn
	ocrOff
)

// stateExtra is what the listing shows besides the elements.
type stateExtra struct {
	notes   []string
	ocr     []platform.TextBox
	windows []platform.Window

	only  map[int]bool // list only these elements: the ones an action changed
	gone  []int        // ids that disappeared, listed with them
	count bool         // how many did is enough: a program looked them up itself
	brief bool         // the agent knows this window: one header line is enough

	second bool // another window of the app was listed before this one
}

type appArgs struct {
	App               string `json:"app"`
	Window            string `json:"window"`
	Screenshot        *bool  `json:"screenshot"`
	ScreenshotFormat  string `json:"screenshot_format"`
	ScreenshotQuality int    `json:"screenshot_quality"`
	AllowFocusChange  bool   `json:"allow_focus_change"`
	Foreground        bool   `json:"foreground"`
}

// opts are the state options of a call whose listing is always a full one.
func (a appArgs) opts(action bool) stateOpts { return a.optsFor("", action) }

// optsFor are the state options of a session's call: after an action, the listing holds
// what changed since the session last looked. Unless the agent says otherwise, looking at
// a window sends its screenshot; an action sends it only when the elements show no change.
func (a appArgs) optsFor(session string, action bool) stateOpts {
	o := stateOpts{action: action, takesFocus: a.Foreground || a.AllowFocusChange, session: session,
		imgFormat: a.ScreenshotFormat, imgQuality: a.ScreenshotQuality}
	if a.Foreground {
		o.ignored = "The app may have ignored the input, which came from the real pointer and keyboard: check the screenshot, or try another way."
	}
	switch {
	case a.Screenshot != nil && *a.Screenshot:
		o.shot, o.asked = shotAlways, true
	case a.Screenshot != nil:
		o.shot = shotNever
	case action:
		o.shot = shotIfUnchanged
	default:
		o.shot = shotAlways
	}
	return o
}

const overviewDepth = 3

// state reads the window and puts it to the session: the note, whether the action did
// anything, the elements (only those that changed when the session knows the window),
// and the screenshot when it is sent.
func (e *Engine) state(t target, note string, opt stateOpts) Result {
	e.forgetClosed()
	if opt.quiet {
		e.prog.hadWindows(t, opt)
		e.prog.actedAt = time.Now()
		return Result{Text: note}
	}
	if e.prog != nil {
		return e.prog.state(t, note, opt)
	}
	o := e.observe(t, opt)
	if e.batchProbe != nil && o.snap != nil {
		e.batchProbe.put(o.t.key(), o.snap)
	}
	return e.present(o, note, opt)
}

// observation is the window as read for a state, before it is put to any session.
type observation struct {
	t          target            // with the frame read again: an action may have moved or resized it
	closed     bool              // the action closed the window acted on, and t is the one in front now
	none       bool              // it closed the app's last window
	opened     *observation      // the window the action opened in front of it
	stayed     bool              // the app is in front, where the user's was before the action
	notes      []string          // a window now in front of it, or that it is minimized
	windows    []platform.Window // the app's other windows, when looking rather than acting
	minimized  bool
	snap       *platform.Snapshot
	axErr      error
	png        []byte // the picture: to send, to compare with the one before the action, or to read text in
	captureErr error
	send       bool // the picture goes to the caller
	ocr        []platform.TextBox
}

// observe reads the window: the elements, and the picture and the text in it as far as
// the options need them. After an action the elements come first, since they decide
// whether the picture is needed; when looking, both are read side by side.
func (e *Engine) observe(t target, opt stateOpts) observation {
	if w, err := resolveWindow(t.app, strconv.Itoa(int(t.win.ID))); err == nil {
		w.PopupOf = t.win.PopupOf
		t.win = w
		t.view = NewView(w.X, w.Y, w.W, w.H)
	}
	o := observation{t: t}
	if opt.probe != nil && !opt.takesFocus && platform.PutBacks(t.app.PID) > opt.putBacks {
		o.notes = append(o.notes, "Note: a window of this app came in front of the user's for a moment, and theirs was put back.")
	}
	if !opt.action {
		o.windows = otherWindows(t)
	} else if opt.after != nil {
		had := opt.after.before[t.app.PID]
		if front, err := resolveWindow(t.app, ""); err == nil && front.ID != t.win.ID && had != nil {
			if _, ok := had[front.ID]; !ok {
				o.notes = append(o.notes, inFrontNote(front))
			}
		}
	}
	o.minimized = platform.AXWindowMinimized(t.app.PID, t.win.ID)
	if o.minimized {
		elements := "but its elements still work"
		if platform.Quiet(t.app.PID) {
			elements = "and nothing else of it can be read"
		}
		o.notes = append(o.notes, "This window is minimized: it has no picture, "+elements+". manage_window action=unminimize restores it.")
	}
	if err := platform.Reachable(t.app.PID); err != nil {
		o.notes = append(o.notes, "Note: "+err.Error()+".")
	} else if err := platform.InputReaches(t.win.ID); err != nil && !opt.action {
		o.notes = append(o.notes, "Note: "+err.Error()+".")
	}

	readTree := func() {
		depth := 0
		if opt.overview {
			depth = overviewDepth
		}
		start := time.Now()
		o.snap, o.axErr = treeOf(t.app.PID, t.win.ID, maxNodes, opt.scope, depth)
		trace("ax snapshot", start)
	}
	capture := func() {
		if o.minimized {
			return
		}
		pw, ph := t.view.PixelSize()
		start := time.Now()
		o.png, o.captureErr = platform.CaptureWindow(t.win.ID, pw, ph)
		trace("capture", start)
	}

	o.send = opt.shot == shotAlways
	instead := false
	if !opt.action && (o.send || opt.ocr == ocrOn) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			readTree()
		}()
		capture()
		<-done
	} else {
		readTree()
		if opt.retry > 0 && opt.probe != nil && !platform.Quiet(t.app.PID) {
			// The action returned before the app showed anything.
			for deadline := time.Now().Add(opt.retry); o.snap != nil && time.Now().Before(deadline) &&
				!opt.probe.treeChanged(o.snap) && sameWindows(opt.probe.windows, opt.probe.windowsNow()); readTree() {
				wait := min(opt.retry, 100*time.Millisecond)
				if !opt.actedAt.IsZero() {
					wait = min(wait, max(time.Until(opt.actedAt.Add(settleTime)), briefSettle))
				}
				time.Sleep(wait)
			}
		}
		if opt.probe != nil {
			o.followWindows(opt)
			t = o.t
		}
		if opt.shot == shotIfUnchanged && (opt.probe == nil || o.snap == nil || !opt.probe.treeChanged(o.snap)) {
			o.send = true // the elements do not tell what happened; the picture has to
		}
		instead = opt.ocr == ocrInstead && sparse(o.snap)
		if o.send || opt.ocr == ocrOn || instead || opt.probe != nil && opt.probe.png != nil {
			capture()
		}
		if opt.probe != nil && opt.probe.png != nil && platform.Quiet(t.app.PID) {
			// Its picture is all there is to go by, and WeChat behind other windows draws what
			// it got a moment late (2026-11-29): seen as ignored, a text would be sent again.
			// Its file dialog took over a second to open (2026-12-12).
			for looks := 1; looks <= 6 && o.png != nil && !opt.probe.shows(o.png, looks); looks++ {
				time.Sleep(250 * time.Millisecond)
				capture()
			}
		}
	}

	if o.png != nil && (opt.ocr == ocrOn || instead || opt.ocr != ocrOff && o.send && sparse(o.snap)) {
		start := time.Now()
		var err error
		if o.ocr, err = recognize(o.png); err != nil {
			o.notes = append(o.notes, "Note: text on the screenshot was not recognized ("+err.Error()+"), so text it shows is missing below; look at the picture, or read again.")
		} else if len(o.ocr) == 0 && opt.ocr == ocrOn {
			o.notes = append(o.notes, "No text was recognized on the screenshot.")
		}
		trace("ocr", start)
	}
	if t.win.PopupOf != 0 {
		o.notes = append(o.notes, fmt.Sprintf("Note: popup window %d belongs to main window %d; showing the host window and its open menu.", t.win.PopupOf, t.win.ID))
	} else if o.snap != nil && o.snap.HostWindow != 0 && o.snap.HostWindow != t.win.ID {
		o.notes = append(o.notes, fmt.Sprintf("Note: popup window %d belongs to main window %d.", t.win.ID, o.snap.HostWindow))
	}
	if o.snap != nil && opt.scope == 0 && !opt.overview && !platform.HasPage(o.snap.Nodes) {
		off := platform.PagesOff(t.win.ID)
		if off == "" && platform.Chromium(t.app.PID) {
			off = "Nothing of a web page is listed below: it may still be loading, or be empty. Read again, or look at the screenshot."
		}
		if off != "" {
			o.notes = append(o.notes, off)
		}
	}
	return o
}

// inFrontNote is for a window that came during the action. One that was there before may be
// the user's own.
func inFrontNote(w platform.Window) string {
	return fmt.Sprintf("Window %d %q is now in front of this app; pass window=%d to work in it.", w.ID, w.Title, w.ID)
}

// followWindows looks for what an action did to the app's windows. One it opened in front is
// read too, and so is the one in front once the window acted on has closed: an agent looked
// at either right away (22 of 250 calls in Mac runs, 2026-12-13).
func (o *observation) followWindows(opt stateOpts) {
	t, p := o.t, opt.probe
	if u := p.user; u.window == 0 && u.pid != 0 && u.pid != t.app.PID {
		for deadline := time.Now().Add(700 * time.Millisecond); ; time.Sleep(50 * time.Millisecond) {
			if o.stayed = platform.FrontmostPID() == t.app.PID; !o.stayed || time.Now().After(deadline) {
				break // it is being sent back
			}
		}
	}
	if opt.scope != 0 || p.windows == nil {
		return
	}
	quiet := platform.Quiet(t.app.PID)
	var front platform.Window
	var snap *platform.Snapshot
	var had bool
	for deadline := time.Now().Add(600 * time.Millisecond); ; time.Sleep(60 * time.Millisecond) {
		var err error
		var none noWindowError
		if front, err = resolveWindow(t.app, ""); err != nil || front.ID == t.win.ID {
			o.none = o.snap == nil && errors.As(err, &none)
			return
		}
		if _, had = p.windows[front.ID]; had || quiet {
			break
		}
		// A sheet or popover on its way shows in a window of its own first, with no elements
		// (TextEdit, macOS 27.2, 2026-12-13).
		if snap, err = treeOf(t.app.PID, front.ID, maxNodes, 0, 0); err == nil && len(snap.Nodes) > 0 || time.Now().After(deadline) {
			break
		}
	}
	open := p.windowsNow()
	if open == nil {
		return
	}
	_, still := open[t.win.ID]
	// A panel put away stays listed, without elements; a busy app only does not answer for them.
	still = still && (o.snap != nil || platform.AXWindowPresent(t.app.PID, t.win.ID))
	other := target{app: t.app, win: front, view: NewView(front.X, front.Y, front.W, front.H)}
	switch {
	case !still && !quiet:
		if snap == nil {
			var err error
			if snap, err = treeOf(t.app.PID, front.ID, maxNodes, 0, 0); err != nil {
				return
			}
		}
		o.t, o.closed, o.snap, o.axErr = other, true, snap, nil
		noteRead(other)
		o.notes = append(o.notes, fmt.Sprintf("The window worked in is closed; this is window %d %q, in front now.", front.ID, front.Title))
	case had:
	case snap != nil && len(snap.Nodes) > 0:
		o.opened = &observation{t: other, snap: snap}
		noteRead(other)
		p.listed = front.ID
		withoutSheet(o.snap, front)
	default:
		o.notes = append(o.notes, inFrontNote(front))
	}
}

// present puts an observation to the session the options name.
func (e *Engine) present(o observation, note string, opt stateOpts) Result {
	t, snap := o.t, o.snap
	extra := stateExtra{notes: o.notes, ocr: o.ocr, windows: o.windows}
	shot := shotOmitted
	if o.send && !o.minimized {
		if o.png != nil {
			shot = "screenshot"
		} else if o.captureErr != nil {
			shot = "no screenshot (" + o.captureErr.Error() + "), would be"
		}
	}
	if o.stayed {
		note = strings.Replace(note, putBack, "", 1)
		extra.notes = append(extra.notes, fmt.Sprintf("Note: %s is in front of the user's app now and has the keyboard: it, or the user, brought it there.", t.app.Name))
	}
	did := opt.did
	var b strings.Builder
	if note != "" {
		b.WriteString(note + "\n")
	}
	if o.none {
		fmt.Fprintf(&b, "Result: confirmed, window %d %q closed; the app has no other.\n", t.win.ID, t.win.Title)
		return Result{Text: b.String(), changed: told(true)}
	}
	var opened []int
	switch {
	case opt.verdict != "":
		b.WriteString(opt.verdict + "\n")
	case o.closed: // the elements before were another window's
		p := *opt.probe
		p.unread, p.drop, p.field = false, false, 0
		v, closed := p.verdict(nil, nil, "")
		opened = p.opened
		if did = told(true); closed == nil || !*closed { // it is still listed, off screen
			v = "Result: confirmed, the window closed."
		}
		b.WriteString(v + "\n")
	case opt.probe != nil:
		var v string
		v, did = opt.probe.verdict(snap, o.png, opt.ignored)
		opened = opt.probe.opened
		b.WriteString(v + "\n")
	}
	if snap != nil && opt.scope == 0 && !opt.overview && opt.session != "" {
		d, known := e.diffSince(opt.session, t.key(), snap)
		if opt.action && known {
			// The verdict above tells whether anything changed; this tells of the elements,
			// when there is no verdict or they are as before. A window without elements (an
			// app read from screenshots) has none to tell of.
			if opt.probe == nil && !d.empty() || d.empty() && len(snap.Nodes) > 0 && opt.verdict == "" {
				b.WriteString(d.summary() + "\n")
			}
			// After an action the agent already holds this window's elements: send what changed.
			switch {
			case d.empty():
				snap = &platform.Snapshot{Title: snap.Title, Elided: true}
				extra.brief = true
			default:
				extra.only, extra.gone, extra.brief = d.touched, d.gone, true
				extra.count = opt.after != nil
			}
		}
	}
	b.WriteString(stateText(t, snap, shot, extra))
	if !opt.action && e.prog == nil && !e.inBatch && snap != nil && formControls(snap.Nodes) >= 3 {
		b.WriteString("Tip: You can fill multiple fields, submit, and read back the result in one run_script call.\n")
	}
	if o.axErr != nil {
		b.WriteString("Accessibility tree unavailable: " + o.axErr.Error() + "\n")
	}
	if w := o.opened; w != nil {
		if opt.session != "" {
			e.diffSince(opt.session, w.t.key(), w.snap)
		}
		b.WriteString(stateText(w.t, w.snap, shotOmitted, stateExtra{second: true}))
	}
	r := Result{Text: b.String(), changed: did, opened: opened}
	if o.send && o.png != nil {
		png := o.png
		if opt.annotate && o.snap != nil {
			png = platform.Annotate(png, annotationBoxes(o.snap.Nodes, t.view))
		}
		r.Images = [][]byte{e.encodeOutputImage(png, opt.imgFormat, opt.imgQuality)}
	}
	return r
}

// formControls counts editable or toggleable form inputs in a window snapshot.
func formControls(nodes []platform.Node) int {
	n := 0
	for _, el := range nodes {
		if el.TextInput || el.Choice || turnsOn(el) || el.Role == "AXPopUpButton" || el.Role == "AXComboBox" {
			n++
		}
	}
	return n
}

// sparse reports a window whose accessibility tree says too little to act on.
func sparse(s *platform.Snapshot) bool {
	if s == nil {
		return true
	}
	useful := 0
	for _, n := range s.Nodes {
		if n.Label != "" || n.Value != nil {
			useful++
		}
	}
	return useful < 4
}

func otherWindows(t target) []platform.Window {
	all, err := windowsOf(t.app.PID)
	if err != nil {
		return nil
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Order < all[j].Order })
	var out []platform.Window
	for _, w := range all {
		if w.ID != t.win.ID && usableWindow(w) && w.Title != "" {
			out = append(out, w)
		}
	}
	return out
}

const (
	settleTime  = 150 * time.Millisecond
	briefSettle = 15 * time.Millisecond
	// commandTakes is how much longer a command may take to show: a save panel went over half
	// a second after Escape (macOS 27.2, 2026-12-13).
	commandTakes = 800 * time.Millisecond
)

// settle gives the app a moment to react before the state is read back.
func settle() { time.Sleep(settleTime) }

// settleInput is settle for an action sent as events. A program looks anew before its next
// step and waits there for what has not settled (program.read), so it goes on at the first
// sign of a change. In a window that draws itself the elements show none.
func (e *Engine) settleInput(opt *stateOpts) {
	if e.prog != nil && (opt.quiet || opt.probe != nil && opt.probe.nodes.tells() && opt.probe.png == nil) {
		settleDirect(opt)
	} else {
		settle()
	}
}

// settleDirect is settle for an action delivered through accessibility: that call returns
// once the app has handled it, so a short wait usually shows the result. If the elements
// show no change yet, state waits out the rest of the usual time and reads once more.
func settleDirect(opt *stateOpts) {
	opt.actedAt = time.Now()
	if opt.quiet {
		return
	}
	time.Sleep(briefSettle)
	opt.retry = settleTime - briefSettle
}
