package engine

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// webElement is an element of a page as a program gets it, placed in CSS pixels.
type webElement struct {
	ID       int    `json:"id"`
	Ref      int64  `json:"ref,omitempty"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	Value    any    `json:"value,omitempty"`
	Checked  *bool  `json:"checked,omitempty"`
	Selected bool   `json:"selected,omitempty"`
	Focused  bool   `json:"focused,omitempty"`
	Enabled  bool   `json:"enabled"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	W        int    `json:"w"`
	H        int    `json:"h"`
	Row      int    `json:"row,omitempty"` // the id of the row it is in
}

func (p *program) webElement(n platform.Node) webElement {
	it := p.web.items[n.ID]
	el := webElement{ID: n.ID, Ref: p.web.refOf(n.ID), Role: roleName(n), Name: shownName(n), Checked: it.On, Selected: n.Selected, Focused: n.Focused,
		Enabled: !n.Disabled, X: int(n.X + n.W/2), Y: int(n.Y + n.H/2), W: int(n.W), H: int(n.H), Row: it.Row}
	if v := listedValue(n); v != "" || n.Value != nil && !turnsOn(n) {
		el.Value = v
	}
	return el
}

type webRow struct {
	ID       int      `json:"id"`
	Role     string   `json:"role"`
	Name     string   `json:"name"`
	Cells    []string `json:"cells"`
	Selected bool     `json:"selected"`
	Header   bool     `json:"header,omitempty"`
	X        int      `json:"x"`
	Y        int      `json:"y"`
}

type webTabInfo struct {
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Site      string `json:"site"`
	URL       string `json:"url,omitempty"`
	Used      int    `json:"used"` // minutes ago, -1 for never
	Looking   bool   `json:"looking"`
	Mine      bool   `json:"mine"`
	Browser   string `json:"browser,omitempty"`   // while several are connected
	Ambiguous bool   `json:"ambiguous,omitempty"` // resolved by name from multiple matching tabs
}

type webDialogInfo struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Value   string   `json:"value,omitempty"`
	Buttons []string `json:"buttons"`
}

func dialogInfo(d *pageDialog) *webDialogInfo {
	if d == nil {
		return nil
	}
	return &webDialogInfo{d.kind, d.text, d.value, d.buttons}
}

// onPage does what a program asks of a page.
func (p *program) onPage(op string, a programArgs) (any, error) {
	p.web.used = true
	tab := int(a.Tab)
	args := func(extra map[string]any) map[string]any {
		out := map[string]any{"tab_id": tab}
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
	call := func(tool string, extra map[string]any, what string) (map[string]any, error) {
		p.web.done, p.web.dialog = webDone{}, nil
		c, err := p.call(tool, args(extra), what)
		if err != nil {
			return nil, err
		}
		return p.webOutcome(c), nil
	}
	look := func(target *aim, want string, wait float64, more func(*lookArgs)) ([]platform.Node, error) {
		l := lookArgs{Aim: target, Want: want, Timeout: wait}
		if more != nil {
			more(&l)
		}
		_, err := p.call("web_look", map[string]any{"tab_id": tab, "aim": l.Aim, "want": l.Want, "timeout": l.Timeout, "gone": l.Gone, "any": l.Any, "all": l.All, "read": l.Read, "quick": l.Quick}, "")
		return p.found, err
	}
	one := func(target *aim, want string) (platform.Node, error) {
		if target == nil || target.point() {
			return platform.Node{}, errors.New("this needs an element of the page: \"its name\", {role, name, value, nth}, or one of elements() or rows(). A place in the picture is for the window: tab.window().click([x, y])")
		}
		wait, quick := 3000.0, true
		if t, ok := a.Args["timeout"].(float64); ok {
			wait, quick = min(max(t, 0), 60000), false
		}
		nodes, err := look(target, want, wait, func(l *lookArgs) { l.Quick = quick })
		if err != nil {
			return platform.Node{}, err
		}
		return nodes[0], nil
	}
	switch op {
	case "click", "fill", "select", "check", "drag", "goto", "close", "answer", "press", "window":
		if a.Ambiguous {
			if amb, ok := p.web.ambiguous[tab]; ok {
				return nil, p.e.ambiguousTabsError(p.session, amb.query, amb.candidates)
			}
		}
	}
	switch op {
	case "tabs":
		if _, err := p.call("browser_tabs", a.Args, ""); err != nil {
			return nil, err
		}
		out := make([]webTabInfo, len(p.web.tabs))
		for i, t := range p.web.tabs {
			out[i] = tabInfo(t)
		}
		return out, nil
	case "tab":
		return p.findTab(a.Value)
	case "open":
		if _, err := p.call("browser_open", map[string]any{"url": a.Value, "browser": a.Args["browser"]}, "open "+clip(a.Value, 80)); err != nil {
			return nil, err
		}
		p.web.tab = p.web.opened
		return p.web.opened, nil
	case "elements":
		nodes, err := look(a.Target, "", 0, func(l *lookArgs) { l.All, l.Read = true, true })
		if err != nil {
			return nil, err
		}
		out := make([]webElement, len(nodes))
		for i, n := range nodes {
			out[i] = p.webElement(n)
		}
		return out, nil
	case "exists":
		nodes, err := look(a.Target, "", 0, func(l *lookArgs) { l.All, l.Read = true, true })
		return len(nodes) > 0, err
	case "find":
		if a.Target == nil || a.Target.point() {
			return nil, errors.New("pass what to look for: \"its name\" or {role, name, value, nth}")
		}
		wait := 3000.0
		if a.Timeout != nil {
			wait = min(max(*a.Timeout, 0), 60000)
		}
		nodes, err := look(a.Target, "", wait, func(l *lookArgs) { l.Gone, l.Any, l.Read = a.Gone, a.Any, true })
		if err != nil || a.Gone {
			return err == nil, err
		}
		if len(nodes) > 1 {
			return nil, nil
		}
		return p.webElement(nodes[0]), nil
	case "rows":
		within := 0
		if a.Target != nil {
			n, err := one(a.Target, "")
			if err != nil {
				return nil, err
			}
			within = n.ID
		}
		if _, err := p.call("web_rows", map[string]any{"tab_id": tab, "element": within}, ""); err != nil {
			return nil, err
		}
		out := make([]webRow, len(p.web.rows))
		for i, r := range p.web.rows {
			out[i] = webRow{r.ID, "row", webRowName(r), r.Cells, r.Selected, r.Header, int(r.X), int(r.Y)}
		}
		return out, nil
	case "click":
		n, err := one(a.Target, "act")
		if err != nil {
			return nil, err
		}
		return call("browser_click", map[string]any{"element": n.ID}, "click "+named(n))
	case "fill":
		n, err := one(a.Target, "write")
		if err != nil {
			return nil, err
		}
		return p.webFill(n, a, args)
	case "select":
		n, err := one(a.Target, "choose")
		if err != nil {
			return nil, err
		}
		if !n.Choice {
			return nil, fmt.Errorf("%s is not a list of the browser's own: click it, then click the option", brief(n))
		}
		return p.webFill(n, a, args)
	case "check":
		return p.webCheck(a, one, args)
	case "scroll":
		extra := map[string]any{}
		if a.Target != nil {
			n, err := one(a.Target, "")
			if err != nil {
				return nil, err
			}
			extra["element"] = n.ID
		}
		p.web.scrolled = nil
		if _, err := call("browser_scroll", extra, ""); err != nil {
			return nil, err
		}
		if s := p.web.scrolled; s != nil {
			out := map[string]any{"moved": s.Moved, "up": s.Up, "down": s.Down, "left": s.Left, "right": s.Right}
			if s.Incomplete {
				out["incomplete"] = true
				p.tell("The list was still loading at the end of scrolling; results may be incomplete")
			}
			return out, nil
		}
		return map[string]any{"dialog": dialogInfo(p.web.dialog)}, nil
	case "drag":
		from, err := one(a.Target, "")
		if err != nil {
			return nil, err
		}
		extra, to := map[string]any{"element": from.ID}, ""
		if a.To.point() {
			extra["dx"], extra["dy"] = *a.To.X, *a.To.Y
			to = fmt.Sprintf("by %.0f,%.0f", *a.To.X, *a.To.Y)
		} else {
			n, err := one(a.To, "")
			if err != nil {
				return nil, err
			}
			extra["to_element"], to = n.ID, "to "+named(n)
		}
		return call("browser_drag", extra, "drag "+named(from)+" "+to)
	case "read":
		c, err := p.call("browser_read", args(nil), "")
		return strings.TrimSpace(c.full), err
	case "goto":
		return call("browser_navigate", map[string]any{"url": a.Value}, "go to "+clip(a.Value, 80))
	case "close":
		return call("browser_close", nil, "close tab "+strconv.Itoa(tab))
	case "dialog":
		_, err := p.call("browser_dialog", map[string]any{"tab_id": tab}, "")
		if err != nil && strings.HasPrefix(err.Error(), "No dialog") {
			return nil, nil
		}
		return dialogInfo(p.web.dialog), err
	case "answer":
		p.web.done, p.web.dialog = webDone{}, nil
		c, err := p.call("browser_dialog", args(map[string]any{"action": a.Value}), a.Value+" the page's dialog")
		if err != nil {
			return nil, err
		}
		return p.written(c)
	case "screenshot":
		_, err := p.call("browser_read", map[string]any{"tab_id": tab, "screenshot": true, "max_chars": 1000}, "")
		return nil, err
	case "press":
		extra, what := map[string]any{"key": a.Value}, "press "+a.Value
		if a.Target != nil {
			n, err := one(a.Target, "")
			if err != nil {
				return nil, err
			}
			extra["element"], what = n.ID, what+" in "+named(n)
		}
		return call("browser_key", extra, what)
	case "hover":
		n, err := one(a.Target, "")
		if err != nil {
			return nil, err
		}
		return call("web_hover", map[string]any{"element": n.ID}, "")
	case "window":
		if _, err := p.call("browser_show", args(nil), ""); err != nil {
			return nil, err
		}
		p.web.tab = 0
		return map[string]string{"app": strconv.Itoa(p.e.Browser.PIDOf(tab)), "window": strconv.Itoa(int(p.web.window))}, nil
	}
	return nil, fmt.Errorf("unknown request %q", "web."+op)
}

// webOutcome is what an action in a page gives the program.
func (p *program) webOutcome(c called) map[string]any {
	opened := []int{}
	for _, t := range p.web.done.Opened {
		opened = append(opened, t.ID)
	}
	out := map[string]any{"text": strings.TrimSpace(c.full), "opened": opened}
	if d := dialogInfo(p.web.dialog); d != nil {
		out["dialog"] = d
	}
	if len(p.web.done.Dialogs) > 0 {
		out["unseen"] = p.web.done.Dialogs
		p.tell("%s", strings.TrimSuffix(strings.TrimSpace(strings.ReplaceAll(unseenNote(p.web.done.Dialogs, false), "\n", " ")), "."))
	}
	return out
}

// webFill has a page's field hold just this text, or a list this option.
func (p *program) webFill(n platform.Node, a programArgs, args func(map[string]any) map[string]any) (any, error) {
	if turnsOn(n) {
		return nil, fmt.Errorf("%s is on or off: use check", brief(n))
	}
	submit, _ := a.Args["submit"].(bool)
	// Of a list, the options may read alike: the page tells which it is.
	if !secret(&n) && !submit && !n.Choice && holdsNow(n, a.Value) {
		return nil, nil
	}
	what := fmt.Sprintf("fill %s with %d characters", named(n), len([]rune(a.Value)))
	if n.Choice {
		what = fmt.Sprintf("select %q in %s", clip(a.Value, 40), named(n))
	} else if secret(&n) {
		what = "fill " + named(n) + " with a password"
	}
	p.web.done, p.web.dialog = webDone{}, nil
	c, err := p.call("browser_type", args(map[string]any{"element": n.ID, "text": a.Value}), what)
	if err != nil {
		return nil, err
	}
	return p.written(c)
}

// written is the outcome of an action that may have written into a field, at once or after a
// dialog: the field then has to hold it.
func (p *program) written(c called) (any, error) {
	out := p.webOutcome(c)
	if out["dialog"] == nil && p.web.done.typed && !p.web.done.took {
		return nil, errors.New(strings.TrimSpace(c.full))
	}
	return out, nil
}

// webCheck has a check box, radio button or switch on or off, and reads it back.
func (p *program) webCheck(a programArgs, one func(*aim, string) (platform.Node, error), args func(map[string]any) map[string]any) (any, error) {
	n, err := one(a.Target, "check")
	if err != nil {
		return nil, err
	}
	is, ok := checked(n)
	if !ok {
		return nil, fmt.Errorf("%s is neither on nor off", brief(n))
	}
	if (is == "on") == a.On {
		return nil, nil
	}
	if n.Role == "AXRadioButton" && !a.On {
		return nil, fmt.Errorf("%s goes off only when another of its group is chosen: check that one", brief(n))
	}
	word := map[bool]string{true: "on", false: "off"}[a.On]
	p.web.done, p.web.dialog = webDone{}, nil
	c, err := p.call("browser_click", args(map[string]any{"element": n.ID}), "turn "+word+" "+named(n))
	if err != nil {
		return nil, err
	}
	if p.web.dialog != nil {
		return p.webOutcome(c), nil
	}
	byID := &aim{ID: n.ID}
	for deadline := time.Now().Add(time.Second); ; time.Sleep(50 * time.Millisecond) {
		now, err := one(byID, "")
		if err != nil {
			return nil, fmt.Errorf("%s was clicked and is gone, so it could not be read back: %w", brief(n), err)
		}
		if is, _ := checked(now); is == word {
			return p.webOutcome(c), nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%s was clicked and is still not %s", brief(n), word)
		}
	}
}

// findTab is the tab a program names by a part of its title, site or address, the last used
// of several, or the one the user is looking at when it names none.
func (p *program) findTab(words string) (any, error) {
	args := map[string]any{}
	if words == "" {
		args["active"] = true
	}
	if _, err := p.call("browser_tabs", args, ""); err != nil {
		return nil, err
	}
	var exact, fit []browser.ListedTab
	word := plainWords(words)
	for _, t := range p.web.tabs {
		if words == "" && t.Focused {
			fit = append(fit, t)
			continue
		}
		if words == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(t.URL), strings.TrimSpace(words)) || plainWords(t.Title) == word {
			exact = append(exact, t)
		}
		if strings.Contains(plainWords(t.Title+" "+t.Origin+" "+t.URL), word) {
			fit = append(fit, t)
		}
	}
	if len(exact) > 0 {
		fit = exact
	}
	if len(fit) == 0 && words == "" {
		return nil, errors.New("the user is not looking at a web page in this browser; tabs() lists what is open")
	}
	if len(fit) == 0 {
		return nil, fmt.Errorf("no open tab has %q in its title or address; tabs() lists them, openTab(url) opens one", words)
	}
	if len(fit) > 1 {
		var read []browser.ListedTab
		for _, t := range fit {
			if p.e.sessionReadTab(p.session, t.ID) {
				read = append(read, t)
			}
		}
		if len(read) == 1 {
			return tabInfo(read[0]), nil
		}
		if p.web.ambiguous == nil {
			p.web.ambiguous = map[int]ambiguousTab{}
		}
		p.web.ambiguous[fit[0].ID] = ambiguousTab{query: words, candidates: fit}
		in := ""
		if slices.ContainsFunc(fit, func(t browser.ListedTab) bool { return t.Browser != fit[0].Browser }) {
			in = " in " + fit[0].Browser + ", others are in another browser"
		}
		p.tell("%d tabs fit %q; the last used was taken for reading: tab %d %q%s (use tab(id) before changing one)", len(fit), words, fit[0].ID, clip(fit[0].Title, 60), in)
		info := tabInfo(fit[0])
		info.Ambiguous = true
		return info, nil
	}
	return tabInfo(fit[0]), nil
}

func tabInfo(t browser.ListedTab) webTabInfo {
	used := t.Idle
	if used > 0 {
		used /= 60
	}
	s, _ := siteOf(t.Origin)
	return webTabInfo{ID: t.ID, Title: t.Title, Site: s.name(), URL: t.URL, Used: used, Looking: t.Focused, Mine: t.OwnGroup, Browser: t.Browser}
}

// pageAfter is what changed in the page the program last worked in, since the agent read it;
// all of it only when the program failed, and else how to read it.
func (p *program) pageAfter(e *Engine, failed bool) string {
	at, tab, err := e.tabAt(p.session, p.web.tab)
	if err != nil {
		if browser.Code(err) == "no_tab" {
			return ""
		}
		return err.Error() + "\n"
	}
	page, err := e.webReading(p.session, at, browser.Reading{Session: p.session, MaxChars: webChars, ChangesOnly: true, Peek: !failed})
	if err != nil {
		return e.webFailed(err).Text + "\n"
	}
	if page.Mode == "full" && !failed {
		return fmt.Sprintf("Tab %d: %q — %s\n", tab.ID, clip(page.Title, 80), page.URL)
	}
	return pageText(tab.ID, page, "")
}
