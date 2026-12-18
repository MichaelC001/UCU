package control

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"log"
	"regexp"
	"slices"
	"sort"
	"time"

	"ucu/internal/platform"
)

// Password dialogs of System Settings ("输入密码安装软件更新") show no elements, so they are
// read from their picture and answered with real input.

var (
	// Asks for the user's password ("输入你的密码以继续", "使用触控 ID 或输入密码以允许此操作"),
	// not one to be made ("输入不少于4个字符的密码", in the New User sheet).
	hostedPassword    = regexp.MustCompile(`输入(你的|您的|管理员的名称和)?密码|[Ee]nter (your |an? administrator(’|')s )?(name and )?password`)
	hostedPlaceholder = regexp.MustCompile(`^(密码|[Pp]assword)$`)
)

// A hosted dialog is read again this often: it may not be drawn yet when it appears, and
// it changes (a Touch ID one shows its password field after "Use Password").
const hostedRecheck = 3 * time.Second

// A dialog once read stays one while it does not read as one for this long: a read can
// fail now and then, and a dialog shakes off a wrong password. Gone takes longer.
const (
	hostedGrace = 2500 * time.Millisecond
	hostedGone  = 1500 * time.Millisecond // after a password, it no longer reads as a dialog this long
)

type hostedRead struct {
	dialog platform.SysDialog // the last reading as a password dialog
	shown  bool               // it read as one, and has not been lost for longer than hostedGrace
	at     time.Time          // when it was last read
	lost   time.Time          // since when it has not read as one; zero while it does
}

// hostedState is what a fresh look at a hosted dialog found.
type hostedState int

const (
	hostedShown  hostedState = iota // it reads as a password dialog
	hostedUnread                    // its window is there but does not read as one (hidden, blank, unreadable)
	hostedAbsent                    // its window is gone
)

// readHosted fills in a hosted dialog's text and buttons from its picture, read again now
// and then, and at once when it changed size. Windows that do not ask for a password are
// left alone.
func (c *Controller) readHosted(d platform.SysDialog) (platform.SysDialog, bool) {
	c.mu.Lock()
	r := c.hosted[d.Window]
	if r == nil {
		r = &hostedRead{}
		c.hosted[d.Window] = r
	}
	resized := r.shown && (r.dialog.W != d.W || r.dialog.H != d.H)
	if !resized && r.lost.IsZero() && time.Since(r.at) < hostedRecheck {
		out, ok := moved(r.dialog, d), r.shown
		c.mu.Unlock()
		return out, ok
	}
	r.at = time.Now()
	c.mu.Unlock()
	parsed, ok := parseHostedFn(d)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case ok:
		r.dialog, r.shown, r.lost = parsed, true, time.Time{}
		return parsed, true
	case !r.shown:
		return d, false
	case r.lost.IsZero():
		r.lost = time.Now()
	}
	if time.Since(r.lost) < hostedGrace {
		return moved(r.dialog, d), true
	}
	r.shown, r.lost = false, time.Time{}
	return d, false
}

// moved is a reading of a dialog at where its window is now.
func moved(read, now platform.SysDialog) platform.SysDialog {
	dx, dy := now.X-read.X, now.Y-read.Y
	read.X, read.Y = now.X, now.Y
	if read.Secure {
		read.FieldX, read.FieldY = read.FieldX+dx, read.FieldY+dy
	}
	read.Buttons = slices.Clone(read.Buttons)
	for i := range read.Buttons {
		read.Buttons[i].X += dx
		read.Buttons[i].Y += dy
	}
	return read
}

// rereadHosted looks at a hosted dialog as it is now, wherever it is now.
func (c *Controller) rereadHosted(d platform.SysDialog) (platform.SysDialog, hostedState) {
	now, there := findDialog(d)
	if !there || !now.Hosted {
		return d, hostedAbsent
	}
	parsed, ok := parseHostedFn(now)
	if !ok {
		return now, hostedUnread
	}
	c.mu.Lock()
	if r := c.hosted[d.Window]; r != nil {
		r.dialog, r.shown, r.at, r.lost = parsed, true, time.Now(), time.Time{}
	}
	c.mu.Unlock()
	return parsed, hostedShown
}

const hostedScale = 2 // a hosted dialog is read from a picture at twice its size in points

func parseHosted(d platform.SysDialog) (platform.SysDialog, bool) {
	pic, err := platform.CaptureWindow(d.Window, int(d.W)*hostedScale, int(d.H)*hostedScale)
	if err != nil {
		log.Printf("reading a dialog: %v", err)
		return d, false
	}
	if blank(pic) { // hidden and cleared, as after it took a password
		return d, false
	}
	boxes, err := platform.OCR(pic)
	if err != nil {
		log.Printf("reading a dialog: %v", err)
		return d, false
	}
	// A one-character label ("好") can be missed at this size: read the button strip
	// again, enlarged, when nothing there goes ahead. A Touch ID face has nothing that does.
	bottom := hostedBottom(d, boxes)
	if !slices.ContainsFunc(boxes, func(b platform.TextBox) bool { return goesAhead(b, bottom) || passwordLabel.MatchString(b.Text) }) {
		if strip := readStrip(pic, bottom); len(strip) > 0 {
			boxes = append(slices.DeleteFunc(boxes, func(b platform.TextBox) bool { return b.Y+b.H/2 > bottom }), strip...)
		}
	}
	return layoutHosted(d, boxes)
}

// hostedBottom is where the buttons begin in the picture: its bottom quarter, or higher
// when a Cancel or "Use Password" sits above it, as in a Touch ID face (macOS 27 stacks
// its buttons, and in that short dialog "使用密码…" was just above the quarter).
func hostedBottom(d platform.SysDialog, boxes []platform.TextBox) int {
	bottom := int(d.H * hostedScale * 3 / 4)
	for _, b := range boxes {
		if cancelLabel.MatchString(b.Text) || passwordLabel.MatchString(b.Text) {
			bottom = min(bottom, b.Y-4)
		}
	}
	return bottom
}

func goesAhead(b platform.TextBox, bottom int) bool {
	return b.Y+b.H/2 > bottom && !cancelLabel.MatchString(b.Text) && !passwordLabel.MatchString(b.Text)
}

// layoutHosted makes a dialog of the text read from its picture: the buttons, the password
// field and the text above them. Windows that do not ask for a password are left alone.
func layoutHosted(d platform.SysDialog, boxes []platform.TextBox) (platform.SysDialog, bool) {
	const scale = hostedScale
	bottom := hostedBottom(d, boxes)
	sort.SliceStable(boxes, func(i, j int) bool { return boxes[i].Y < boxes[j].Y })
	asks := false
	for _, b := range boxes {
		asks = asks || hostedPassword.MatchString(b.Text)
	}
	if !asks {
		return d, false
	}
	center := func(b platform.TextBox) (float64, float64) {
		return float64(b.X + b.W/2), float64(b.Y + b.H/2)
	}
	point := func(px, py float64) (float64, float64) { return d.X + px/scale, d.Y + py/scale }
	d.Texts, d.Buttons, d.Secure, d.FieldX, d.FieldY = nil, nil, false, 0, 0
	buttonTop, goAhead := 0.0, false
	isButton := map[int]bool{}
	for i, b := range boxes {
		cx, cy := center(b)
		if int(cy) > bottom {
			x, y := point(cx, cy)
			d.Buttons = append(d.Buttons, platform.SysButton{Title: b.Text, Enabled: true, X: x, Y: y})
			isButton[i] = true
			if buttonTop == 0 || cy < buttonTop {
				buttonTop = cy
			}
			goAhead = goAhead || goesAhead(b, bottom)
		}
	}
	if buttonTop == 0 {
		return d, false
	}
	// With a button that goes ahead the dialog has a field, one row above the buttons; its
	// placeholder is gone once it has text, as after a refused password. A Touch ID face has
	// only Cancel and "Use Password", and no field until the latter.
	textsAbove := buttonTop - 20
	if goAhead {
		const rowAboveButtons, rowAboveField = 96, 76
		fieldX, fieldY := d.W*scale/2, buttonTop-rowAboveButtons
		for _, b := range boxes {
			if hostedPlaceholder.MatchString(b.Text) {
				_, fieldY = center(b)
			}
		}
		d.FieldX, d.FieldY = point(fieldX, fieldY)
		d.Secure = true
		textsAbove = fieldY - rowAboveField - 20 // above the user name
	}
	var lines []platform.TextBox
	for i, b := range boxes {
		if _, cy := center(b); !isButton[i] && cy < textsAbove {
			lines = append(lines, b)
		}
	}
	d.Texts = joinWrapped(lines)
	if submitButton(d) == "" {
		return d, false
	}
	sort.SliceStable(d.Buttons, func(i, j int) bool { return d.Buttons[i].X < d.Buttons[j].X })
	return d, true
}

// joinWrapped puts back together the sentences the dialog wrapped onto several lines: a
// line wraps only when full, so one nearly as wide as the widest and not ending a sentence
// goes on in the next. A short heading ("软件更新") stays on its own.
func joinWrapped(lines []platform.TextBox) []string {
	widest := 0
	for _, l := range lines {
		widest = max(widest, l.W)
	}
	var out []string
	open := false
	for _, l := range lines {
		if open {
			last := out[len(out)-1]
			if latinEnd.MatchString(last) && latinStart.MatchString(l.Text) {
				last += " "
			}
			out[len(out)-1] = last + l.Text
		} else {
			out = append(out, l.Text)
		}
		open = l.W*4 >= widest*3 && !sentenceEnd.MatchString(l.Text)
	}
	return out
}

var (
	sentenceEnd = regexp.MustCompile(`[。？！.?!：:]\s*$`)
	latinEnd    = regexp.MustCompile(`[A-Za-z0-9,]$`)
	latinStart  = regexp.MustCompile(`^[A-Za-z0-9]`)
)

// readStrip reads the part of a picture below y, enlarged three times, and gives the boxes
// in the picture's own pixels.
func readStrip(pic []byte, y int) []platform.TextBox {
	img, err := png.Decode(bytes.NewReader(pic))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	if y >= b.Max.Y {
		return nil
	}
	const k = 3
	big := image.NewRGBA(image.Rect(0, 0, b.Dx()*k, (b.Max.Y-y)*k))
	for py := 0; py < big.Bounds().Dy(); py++ {
		for px := 0; px < big.Bounds().Dx(); px++ {
			big.Set(px, py, img.At(b.Min.X+px/k, y+py/k))
		}
	}
	var buf bytes.Buffer
	if png.Encode(&buf, big) != nil {
		return nil
	}
	boxes, err := platform.OCR(buf.Bytes())
	if err != nil {
		return nil
	}
	for i := range boxes {
		boxes[i].X, boxes[i].W = boxes[i].X/k, boxes[i].W/k
		boxes[i].Y, boxes[i].H = y+boxes[i].Y/k, boxes[i].H/k
	}
	return boxes
}

func hostedButton(d platform.SysDialog, title string) (platform.SysButton, bool) {
	for _, b := range d.Buttons {
		if b.Title == title {
			return b, true
		}
	}
	return platform.SysButton{}, false
}

// ErrDialogMoved reports that a hosted dialog moved or resized before real input began,
// so the caller may re-read its coordinates and try again without having sent anything.
var ErrDialogMoved = errors.New("dialog moved before input")

func (c *Controller) pressHosted(d platform.SysDialog, title string) bool {
	if c.hooks.RealInput == nil {
		return false
	}
	for tries := 0; tries < 2; tries++ {
		b, ok := hostedButton(d, title)
		if !ok {
			return false
		}
		err := c.hooks.RealInput(d, [][2]float64{{b.X, b.Y}}, "", nil)
		if err == nil {
			return true
		}
		log.Printf("pressing a dialog: %v", err)
		if !errors.Is(err, ErrDialogMoved) {
			return false
		}
		now, st := rereadHostedDialog(c, d)
		if st != hostedShown {
			return false
		}
		d = now
	}
	return false
}

// fillHosted types the password and presses the button, into the dialog as it is now and
// only while it is still there: a password goes nowhere else.
func (c *Controller) fillHosted(d platform.SysDialog, press, password, requesterPath string, requesterPID int, strict bool) (fillOutcome, bool) {
	for tries := 0; tries < 2; tries++ {
		now, st := rereadHostedDialog(c, d)
		if st != hostedShown {
			return fillUnknown, false
		}
		d = now
		if passwordLabel.MatchString(press) && now.Secure { // a Touch ID face left alone turns into a password one
			press = submitButton(now)
		}
		if passwordLabel.MatchString(press) { // a Touch ID face: its password field comes after this button
			if !c.pressHosted(d, press) {
				return fillUnknown, false
			}
			press = ""
			for deadline := time.Now().Add(4 * time.Second); press == "" && time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
				if now, st := rereadHostedDialog(c, d); st == hostedShown && now.Secure {
					d, press = now, submitButton(now)
				}
			}
			if press == "" || passwordLabel.MatchString(press) {
				return fillUnknown, false
			}
		}
		b, ok := hostedButton(d, press)
		if !ok || c.hooks.RealInput == nil {
			return fillUnknown, false
		}
		var touched func() bool
		var watchOK, authOK, ambiguous bool
		var finishAuth func(bool) authOutcome
		var stopInput, closeAuth func()
		cleanup := func() {
			if closeAuth != nil {
				closeAuth()
			}
			if stopInput != nil {
				stopInput()
			}
		}
		beforeSend := func() {
			ambiguous = c.ambiguousSystemDialog(d, requesterPID)
			touched, watchOK, stopInput = watchDialogInput(d.PID, d.Window)
			finishAuth, authOK, closeAuth = watchDialogAuth(d.Owner, requesterPath, requesterPID)
		}
		err := c.hooks.RealInput(d, [][2]float64{{d.FieldX, d.FieldY}, {b.X, b.Y}}, password, beforeSend)
		if err == nil {
			if touched == nil {
				beforeSend()
			}
			res := c.hostedOutcome(d, requesterPID, strict, touched, watchOK, finishAuth, authOK, ambiguous)
			cleanup()
			return res, true
		}
		cleanup()
		log.Printf("filling a dialog: %v", err)
		if !errors.Is(err, ErrDialogMoved) {
			return fillUnknown, false
		}
	}
	return fillUnknown, false
}

// Test hooks for hosted dialog reading and outcome timing.
var (
	parseHostedFn        = parseHosted
	hostedOutcomeWait    = 8 * time.Second
	hostedOutcomeMaxWait = 10 * time.Second
	hostedOutcomeStep    = 500 * time.Millisecond
	hostedGoneWait       = hostedGone
	rereadHostedDialog   = func(c *Controller, d platform.SysDialog) (platform.SysDialog, hostedState) { return c.rereadHosted(d) }
)

// hostedOutcome waits to see whether a dialog took the password. System Settings keeps the
// window of one that did, hidden and blank, so gone is its window no longer reading as a
// dialog for a while: a dialog shaking off a wrong password, or one bad read, is not gone.
// Because a hosted dialog exposes no verifiable acceptance signal, disappearance never
// returns fillAccepted (only fillRejected on attributed denial, fillCancelled on user
// cancellation, or fillUnknown), and timeout without attributed denial returns fillUnknown
// so passwords are never saved unconfirmed and legacy auto-fill rules are never deleted.
func (c *Controller) hostedOutcome(d platform.SysDialog, requesterPID int, strict bool, touched func() bool, watchOK bool, finishAuth func(bool) authOutcome, authOK, ambiguous bool) fillOutcome {
	var lost time.Time
	for start := time.Now(); time.Since(start) < hostedOutcomeWait || (!lost.IsZero() && time.Since(start) < hostedOutcomeMaxWait); time.Sleep(hostedOutcomeStep) {
		_, st := rereadHostedDialog(c, d)
		switch {
		case st == hostedAbsent:
			if !ambiguous {
				ambiguous = c.ambiguousSystemDialog(d, requesterPID)
			}
			return verifyDialogGone(d, strict, touched(), watchOK, authOK, ambiguous, finishAuth(strict))
		case st == hostedShown:
			lost = time.Time{}
		case lost.IsZero():
			lost = time.Now()
		case time.Since(lost) >= hostedGoneWait:
			if !ambiguous {
				ambiguous = c.ambiguousSystemDialog(d, requesterPID)
			}
			return verifyDialogGone(d, strict, touched(), watchOK, authOK, ambiguous, finishAuth(strict))
		}
	}
	if !ambiguous {
		ambiguous = c.ambiguousSystemDialog(d, requesterPID)
	}
	if !ambiguous && finishAuth(strict) == authDenied {
		return fillRejected
	}
	return fillUnknown
}
