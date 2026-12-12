package engine

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"ucu/internal/platform"
)

// stateOpts shapes the state returned after a call.
type stateOpts struct {
	// What the caller is sent.
	shot     shotMode // the screenshot
	ocr      ocrMode  // text recognized on the screenshot
	annotate bool     // element boxes and ids drawn on the screenshot
	scope    int      // only this element's subtree
	overview bool     // shallow listing with descendant counts
	session  string   // whose view this is: changes are listed against what it saw last; "" lists all

	// The action the state follows, if any; begin and settleDirect fill in the rest.
	action     bool          // the call changed something: lead with what changed
	takesFocus bool          // the agent allowed this action to bring the app forward
	blind      bool          // the action went to bare coordinates: only pixels can confirm it
	probe      *probe        // the window just before the action, for the verdict
	putBacks   int           // platform.PutBacks before the action
	verdict    string        // whether it did anything, when the action found out itself
	retry      time.Duration // read once more after this long if the elements show no change yet
	ignored    string        // what the verdict advises when nothing visibly changed; "" for the usual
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
	ocrAuto ocrMode = iota // when the screenshot is sent and the elements say too little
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
	brief bool         // the agent knows this window: one header line is enough
}

type appArgs struct {
	App              string `json:"app"`
	Window           string `json:"window"`
	Screenshot       *bool  `json:"screenshot"`
	AllowFocusChange bool   `json:"allow_focus_change"`
	Foreground       bool   `json:"foreground"`
}

// opts are the state options of a call whose listing is always a full one.
func (a appArgs) opts(action bool) stateOpts { return a.optsFor("", action) }

// optsFor are the state options of a session's call: after an action, the listing holds
// what changed since the session last looked. Unless the agent says otherwise, looking at
// a window sends its screenshot; an action sends it only when the elements show no change.
func (a appArgs) optsFor(session string, action bool) stateOpts {
	o := stateOpts{action: action, takesFocus: a.Foreground || a.AllowFocusChange, session: session}
	if a.Foreground {
		o.ignored = "The app may have ignored the input, which came from the real pointer and keyboard: check the screenshot, or try another way."
	}
	switch {
	case a.Screenshot != nil && *a.Screenshot:
		o.shot = shotAlways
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
	return e.present(e.observe(t, opt), note, opt)
}

// observation is the window as read for a state, before it is put to any session.
type observation struct {
	t          target            // with the frame read again: an action may have moved or resized it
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
		t.win = w
		t.view = NewView(w.X, w.Y, w.W, w.H)
	}
	o := observation{t: t}
	if opt.probe != nil && !opt.takesFocus && platform.PutBacks(t.app.PID) > opt.putBacks {
		o.notes = append(o.notes, "Note: a window of this app came in front of the user's for a moment, and theirs was put back.")
	}
	if opt.action {
		// A dialog or new window the action opened now fronts the app.
		if front, err := resolveWindow(t.app, ""); err == nil && front.ID != t.win.ID {
			o.notes = append(o.notes, fmt.Sprintf("Window %d %q is now in front of this app; pass window=%d to work in it.", front.ID, front.Title, front.ID))
		}
	} else {
		o.windows = otherWindows(t)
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
		o.snap, o.axErr = platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, opt.scope, depth)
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
		if opt.retry > 0 && opt.probe != nil && o.snap != nil && !opt.probe.treeChanged(o.snap) {
			// The action returned before the app showed anything: wait the rest once.
			time.Sleep(opt.retry)
			readTree()
		}
		if opt.shot == shotIfUnchanged && (opt.probe == nil || o.snap == nil || !opt.probe.treeChanged(o.snap)) {
			o.send = true // the elements do not tell what happened; the picture has to
		}
		if o.send || opt.ocr == ocrOn || opt.probe != nil && opt.probe.png != nil {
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

	if o.png != nil && (opt.ocr == ocrOn || opt.ocr == ocrAuto && o.send && sparse(o.snap)) {
		start := time.Now()
		var err error
		if o.ocr, err = recognize(o.png); err != nil {
			o.notes = append(o.notes, "Note: text on the screenshot was not recognized ("+err.Error()+"), so text it shows is missing below; look at the picture, or read again.")
		} else if len(o.ocr) == 0 && opt.ocr == ocrOn {
			o.notes = append(o.notes, "No text was recognized on the screenshot.")
		}
		trace("ocr", start)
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
	var b strings.Builder
	if note != "" {
		b.WriteString(note + "\n")
	}
	if opt.verdict != "" {
		b.WriteString(opt.verdict + "\n")
	} else if opt.probe != nil {
		b.WriteString(opt.probe.verdict(snap, o.png, opt.ignored) + "\n")
	}
	if snap != nil && opt.scope == 0 && !opt.overview && opt.session != "" {
		d, known := e.diffSince(opt.session, t.key(), snap.Nodes)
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
			case d.brief(len(snap.Nodes)):
				extra.only, extra.gone, extra.brief = d.touched, d.gone, true
			}
		}
	}
	b.WriteString(stateText(t, snap, shot, extra))
	if o.axErr != nil {
		b.WriteString("Accessibility tree unavailable: " + o.axErr.Error() + "\n")
	}
	r := Result{Text: b.String()}
	if o.send && o.png != nil {
		png := o.png
		if opt.annotate && o.snap != nil {
			png = platform.Annotate(png, annotationBoxes(o.snap.Nodes, t.view))
		}
		r.Images = [][]byte{png}
	}
	return r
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
	all, err := platform.Windows(t.app.PID)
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
	briefSettle = 40 * time.Millisecond
)

// settle gives the app a moment to react before the state is read back.
func settle() { time.Sleep(settleTime) }

// settleDirect is settle for an action delivered through accessibility: that call returns
// once the app has handled it, so a short wait usually shows the result. If the elements
// show no change yet, state waits out the rest of the usual time and reads once more.
func settleDirect(opt *stateOpts) {
	time.Sleep(briefSettle)
	opt.retry = settleTime - briefSettle
}
