package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ucu/internal/journal"
	"ucu/internal/l10n"
	"ucu/internal/platform"
)

// Recording: while it is on, every action is saved with the element it aimed at (role,
// label, and position within the window) and the screenshot after it, so the steps can
// be reviewed and replayed later, when element ids no longer hold.

// Mark describes the element an action aimed at, in terms that survive a restart.
type Mark struct {
	App      string  `json:"app"`    // appKey
	Name     string  `json:"name"`   // app name
	PID      int     `json:"pid"`    // the instance recorded, used again while it runs
	Window   string  `json:"window"` // window title
	Element  bool    `json:"element,omitempty"`
	WindowID uint32  `json:"window_id,omitempty"`
	Role     string  `json:"role,omitempty"`
	Label    string  `json:"label,omitempty"`
	RX       float64 `json:"rx"` // element center relative to the window, in points
	RY       float64 `json:"ry"`
	// Secure includes input whose destination was not identified.
	Secure bool  `json:"secure,omitempty"`
	From   *Mark `json:"from,omitempty"`
	To     *Mark `json:"to,omitempty"`
}

// Step is one recorded action.
type Step struct {
	N       int             `json:"n"`
	Time    time.Time       `json:"time"`
	Tool    string          `json:"tool"`
	Args    json.RawMessage `json:"args"`
	Mark    *Mark           `json:"mark,omitempty"`
	Result  string          `json:"result"`
	Outcome string          `json:"outcome,omitempty"`
	Image   string          `json:"image,omitempty"`
}

type recorder struct {
	mu      sync.Mutex
	dir     string
	n       int
	stopped bool  // steps that finish after the stop are not saved
	err     error // the first step that could not be saved
}

// RecordedTools names the tools a recording saves: the ones that change something in an
// app. Reading state is not replayed, nor are the browser_ tools, whose tab and element
// numbers do not hold later.
func RecordedTools() []string {
	var out []string
	for _, t := range Tools {
		if t.record {
			out = append(out, t.Name)
		}
	}
	return out
}

// StartRecording begins saving actions to a new folder under dir and returns its path.
func (e *Engine) StartRecording(dir, name string) (string, error) {
	if name == "" {
		name = "recording"
	}
	path := filepath.Join(dir, name+"-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	e.rec.Store(&recorder{dir: path})
	return path, nil
}

// StopRecording ends the recording and reports where it is and how many steps it has.
// A step being saved is waited for; actions still running are not saved.
func (e *Engine) StopRecording() (string, error) {
	r := e.rec.Swap(nil)
	if r == nil {
		return "", errors.New("not recording")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	if r.err != nil {
		return "", fmt.Errorf("%s (%d steps): a step could not be saved: %v", r.dir, r.n, r.err)
	}
	return fmt.Sprintf("%s (%d steps)", r.dir, r.n), nil
}

// markFor describes the element an action is about to aim at, found as the tools find
// it: by id, by its text (target), at a point, else the focused element. It runs in the
// app's turn right before the action, so it finds the element the action will use. The
// window is located without asking the app for one, which the action itself does.
func markFor(raw json.RawMessage) *Mark {
	var a struct {
		App    string `json:"app"`
		Window string `json:"window"`
		pointArgs
		From flexInt `json:"from_element"`
		To   flexInt `json:"to_element"`
	}
	if json.Unmarshal(raw, &a) != nil || a.App == "" || isDesktop(a.App) {
		return nil
	}
	t, err := targetNoReopen(a.App, a.Window)
	if err != nil {
		return nil
	}
	m := &Mark{App: appKey(t.app), Name: t.app.Name, PID: t.app.PID, Window: t.win.Title, WindowID: t.win.ID, Element: a.Element != 0}
	if a.From != 0 || a.To != 0 {
		var rows map[int]*rowText
		endpoint := func(id flexInt) *Mark {
			if id == 0 {
				return nil
			}
			n, err := elementFor(t, id, "", "")
			if err != nil || n == nil {
				return nil
			}
			label := shownName(*n)
			if label == "" && (n.Role == "AXRow" || n.Role == itemRole) {
				if rows == nil {
					if snap, err := seeNodes(t); err == nil {
						rows = rowsOf(snap.Nodes)
					}
				}
				label = rowLabel(rows[n.ID])
			}
			return &Mark{Role: n.Role, Label: label, RX: n.X + n.W/2 - t.win.X, RY: n.Y + n.H/2 - t.win.Y}
		}
		m.From, m.To = endpoint(a.From), endpoint(a.To)
		return m
	}
	var n *platform.Node
	switch {
	case a.Element != 0 || strings.TrimSpace(a.Target) != "":
		n, _ = elementFor(t, a.Element, a.Target, a.Role)
	case a.X != nil && a.Y != nil:
		gx, gy := t.view.ToGlobal(*a.X, *a.Y)
		m.RX, m.RY = gx-t.win.X, gy-t.win.Y
		n, _ = platform.AXHit(t.app.PID, t.win.ID, gx, gy)
		if n != nil {
			m.Role, m.Label = n.Role, shownName(*n)
		}
		return m
	default:
		n = platform.AXFocused(t.app.PID, t.win.ID)
	}
	if n == nil {
		return m
	}
	m.Role, m.Label = n.Role, shownName(*n)
	m.RX, m.RY = n.X+n.W/2-t.win.X, n.Y+n.H/2-t.win.Y
	m.Secure = n.Sub == "AXSecureTextField"
	return m
}

func rowLabel(row *rowText) string {
	if row == nil {
		return ""
	}
	return strings.TrimSpace(strings.Join(row.texts, "\n"))
}

// onlyNamedKeys is whether what a step wrote is keys that type nothing, such as Return, which
// replay can press again.
func onlyNamedKeys(v any, written string) bool {
	s, ok := v.(string)
	return ok && written == "key" && journal.Keys(s) == strings.Join(strings.Fields(s), " ")
}

// save writes a step and its screenshot. What was written into a password field is
// dropped: replay hands that step to the user.
func (r *recorder) save(tool string, args json.RawMessage, m *Mark, res Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	r.n++
	if m != nil && res.secure {
		m.Secure = true
	}
	summary := firstLines(res.Text, 2)
	if written := toolsByName[tool].writes; written != "" {
		summary = writeSummary(tool, res)
		var a map[string]any
		known := m != nil && !m.Secure && m.Role != "" && m.Role != "AXUnknown"
		if known && tool != "set_value" {
			known = m.Role == "AXTextField" || m.Role == "AXTextArea" || m.Role == "AXComboBox" || m.Role == "AXSearchField"
		}
		if json.Unmarshal(args, &a) == nil && (!known || hasKey(a, "x") || hasKey(a, "y")) && !onlyNamedKeys(a[written], written) {
			if m != nil {
				m.Secure = true
			}
			maps.DeleteFunc(a, func(k string, _ any) bool { return strings.EqualFold(k, written) })
			args, _ = json.Marshal(a)
		}
	}
	s := Step{N: r.n, Time: time.Now(), Tool: tool, Args: args, Mark: m, Result: summary, Outcome: "done"}
	if res.unsent {
		s.Outcome = "unsent"
	} else if res.IsError || res.Partial != "" {
		s.Outcome = "uncertain"
	}
	if len(res.Images) > 0 {
		s.Image = fmt.Sprintf("step-%03d.png", r.n)
		r.keep(os.WriteFile(filepath.Join(r.dir, s.Image), res.Images[0], 0o600))
	}
	b, _ := json.Marshal(s)
	f, err := os.OpenFile(filepath.Join(r.dir, "steps.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		r.keep(err)
		return
	}
	_, err = f.Write(append(b, '\n'))
	r.keep(err)
	r.keep(f.Close())
}

// hasKey looks for an argument as the tools read them, in any case.
func hasKey(args map[string]any, key string) bool {
	for k := range args {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

// keep remembers the first error saving a step, for the stop to report.
func (r *recorder) keep(err error) {
	if r.err == nil {
		r.err = err
	}
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(strings.TrimSpace(s), "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// Replanned is a recorded step as a call on the app as it is now, given what Locate found
// for its mark: in the window found, and aimed at the element (or point) found in place of
// the recorded one. Text written into a password field was not saved, so that step goes
// to the user.
func Replanned(tool string, m Mark, args, found map[string]any) (string, map[string]any) {
	spec := toolsByName[tool]
	args["app"], args["window"] = found["app"], found["window"]
	for _, key := range []string{"from_element", "to_element"} {
		if id, ok := found[key]; ok {
			args[key] = id
		}
	}
	_, element := args["element"]
	_, point := args["x"]
	if spec.aims && (element || point) {
		delete(args, "element")
		delete(args, "x")
		delete(args, "y")
		for _, k := range []string{"element", "x", "y"} {
			if v, ok := found[k]; ok {
				args[k] = v
			}
		}
	}
	if keys, gone := KeysGone(args); gone {
		return handOver(keys, args["app"], args["window"])
	}
	if spec.writes != "" && !hasKey(args, spec.writes) {
		return missingInput(args)
	}
	return tool, args
}

// KeysGone are the keys of a step that types characters no longer kept (journal.RemoveOldKeys).
func KeysGone(args map[string]any) (keys string, gone bool) {
	for k, v := range args {
		if s, ok := v.(string); ok && strings.EqualFold(k, "key") && journal.KeysRemoved(s) {
			return s, true
		}
	}
	return "", false
}

// handOver has the user press what the recording no longer tells.
func handOver(keys string, app, window any) (string, map[string]any) {
	out := map[string]any{"message": fmt.Sprintf(l10n.T("This step pressed keys the recording no longer has, as they may have been a password: %s. Please press them yourself."),
		journal.TellRemoved(keys, func(n int) string { return fmt.Sprintf(l10n.T("(%d characters)"), n) }))}
	for k, v := range map[string]any{"app": app, "window": window} {
		if v != nil {
			out[k] = v
		}
	}
	return "ask_user", out
}

func missingInput(args map[string]any) (string, map[string]any) {
	return "ask_user", map[string]any{"app": args["app"], "window": args["window"], "message": l10n.T("This input was not recorded because it may be a password. Please enter it here.")}
}

// Unplaced is Replanned for a step whose app was not known as it was recorded.
func Unplaced(tool string, args map[string]any) (string, map[string]any) {
	if keys, gone := KeysGone(args); gone {
		return handOver(keys, args["app"], nil)
	}
	if key := toolsByName[tool].writes; key != "" && !hasKey(args, key) {
		return missingInput(args)
	}
	return tool, args
}

// Locate finds a recorded element in the app as it is now: the element with the same
// role and label nearest to its old place. Only point-based steps may reuse coordinates. It returns the
// arguments to aim with: window plus element, or window plus x, y screenshot pixels.
func (e *Engine) Locate(m Mark) (map[string]any, error) {
	app, err := locateApp(m)
	if err != nil {
		return nil, err
	}
	var win platform.Window
	if m.Window == "" {
		win, err = resolveWindow(app, "")
	} else {
		wins, err := platform.Windows(app.PID)
		if err != nil {
			return nil, err
		}
		var only platform.Window
		count := 0
		for _, w := range wins {
			if !usableWindow(w) {
				continue
			}
			if (w.Onscreen || w.Title != "") && !w.Popup && !toolbarStrip(w, wins) {
				count++
				only = w
			}
			if w.Title == m.Window {
				if win.ID != 0 {
					return nil, fmt.Errorf("several windows named %q; leave only the intended one open", m.Window)
				}
				win = w
			}
		}
		if win.ID == 0 && count == 1 {
			// A window action such as Close has no element to check after a restart.
			if m.PID == app.PID && m.WindowID != 0 {
				if only.ID == m.WindowID {
					win = only
				}
			} else if m.Element || m.From != nil || m.To != nil {
				win = only
			}
		}
		if win.ID == 0 {
			return nil, fmt.Errorf("open the recorded window %q before resuming", m.Window)
		}
	}
	if err != nil {
		return nil, err
	}
	t := target{app: app, win: win, view: NewView(win.X, win.Y, win.W, win.H)}
	noteRead(t)
	out := map[string]any{"app": strconv.Itoa(app.PID), "window": strconv.Itoa(int(win.ID))}
	if m.Label != "" || m.From != nil || m.To != nil {
		snap, err := seeNodes(t)
		if err != nil {
			return nil, err
		}
		var rows map[int]*rowText
		for key, mark := range map[string]*Mark{"element": &m, "from_element": m.From, "to_element": m.To} {
			if mark == nil || mark.Label == "" {
				continue
			}
			best, bestD := -1, math.MaxFloat64
			for _, n := range snap.Nodes {
				if n.Role != mark.Role {
					continue
				}
				label := shownName(n)
				fromRow := label == "" && key != "element" && (n.Role == "AXRow" || n.Role == itemRole)
				if fromRow {
					if rows == nil {
						rows = rowsOf(snap.Nodes)
					}
					label = rowLabel(rows[n.ID])
				}
				if label != mark.Label {
					continue
				}
				if fromRow && best >= 0 {
					return nil, fmt.Errorf("several rows match %q; choose the intended row before resuming", label)
				}
				d := math.Hypot(n.X+n.W/2-win.X-mark.RX, n.Y+n.H/2-win.Y-mark.RY)
				if d < bestD {
					best, bestD = n.ID, d
				} else if d == bestD {
					best = -1
				}
			}
			if best >= 0 {
				out[key] = best
			}
		}
		if out["element"] != nil {
			return out, nil
		}
	}
	px, py := t.view.ToPixel(win.X+m.RX, win.Y+m.RY)
	out["x"], out["y"] = px, py
	return out, nil
}

// locateApp picks the recorded app: the same process while it runs, else an instance with
// a window of the recorded title, else the most recently started instance.
func locateApp(m Mark) (platform.App, error) {
	apps, err := platform.Apps()
	if err != nil {
		return platform.App{}, err
	}
	var same []platform.App
	for _, a := range apps {
		if appKey(a) == m.App {
			if a.PID == m.PID {
				return a, nil
			}
			same = append(same, a)
		}
	}
	if len(same) == 0 {
		return resolveApp(m.Name)
	}
	for _, a := range same {
		wins, _ := platform.Windows(a.PID)
		for _, w := range wins {
			if m.Window != "" && w.Title == m.Window && usableWindow(w) {
				return a, nil
			}
		}
	}
	latest := same[0]
	for _, a := range same[1:] {
		if a.PID > latest.PID {
			latest = a
		}
	}
	return latest, nil
}
