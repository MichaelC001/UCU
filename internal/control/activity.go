package control

import (
	"slices"
	"strings"
	"time"

	"ucu/internal/l10n"
)

// activity is what one session last did, for "正在操作" in the menu bar panel and window.
type activity struct {
	Client string `json:"client"`
	Name   string `json:"name"` // the app or site
	Icon   string `json:"icon"` // app bundle path, or an SF Symbol name
	Verb   string `json:"verb"`
	At     int64  `json:"at"` // unix seconds
}

// verbs says in a few words what a tool does to an app.
var verbs = map[string]string{
	"get_app_state": l10n.T("viewing the window"), "get_desktop_state": l10n.T("viewing the screen"), "find": l10n.T("looking for something"),
	"list_windows": l10n.T("viewing the list of windows"), "list_menus": l10n.T("viewing the menus"), "click": l10n.T("clicking"), "perform_action": l10n.T("clicking"), "invoke_menu": l10n.T("using a menu"),
	"type_text": l10n.T("typing"), "set_value": l10n.T("typing"), "press_key": l10n.T("pressing keys"), "scroll": l10n.T("scrolling"),
	"drag": l10n.T("dragging"), "hover": l10n.T("moving the pointer"), "open_app": l10n.T("opening an app"), "open_url": l10n.T("opening a link"),
	"manage_window": l10n.T("arranging windows"), "wait_for": l10n.T("waiting"), "ask_user": l10n.T("waiting for you"),
}

// Working records what a session is doing in an app, after the user's controls let the
// call through. The panel and window are told when it changes, or every few seconds.
func (c *Controller) Working(session, client string, s Subject, tool string) {
	verb := verbs[tool]
	if strings.HasPrefix(tool, "browser_") {
		verb = l10n.T("using a web page")
	}
	if verb == "" {
		verb = l10n.T("working")
	}
	now := time.Now().Unix()
	c.mu.Lock()
	old, had := c.activity[session]
	c.activity[session] = activity{Client: Display(client), Name: s.Name, Icon: s.Icon, Verb: verb, At: now}
	for k, a := range c.activity { // sessions long gone
		if now-a.At > 24*3600 {
			delete(c.activity, k)
		}
	}
	changed := !had || old.Name != s.Name || old.Verb != verb || now-old.At >= 5
	c.mu.Unlock()
	if changed {
		go c.push()
	}
}

// activities lists the latest first, at most five; c.mu is held.
func (c *Controller) activities() []activity {
	out := make([]activity, 0, len(c.activity))
	for _, a := range c.activity {
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b activity) int { return int(b.At - a.At) })
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}
