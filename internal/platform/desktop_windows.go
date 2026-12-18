package platform

import (
	"path/filepath"
	"strings"
)

// DesktopSnapshot lists what can be pressed on the taskbars (every display's) and in the
// flyout of hidden notification icons while it is open. Items in the notification area
// are "status" items, the rest "dock" items, as on macOS; "notice" items are what Windows
// shows in notifications and the notification center. They are elements of pid 0, window 0,
// for AXInfo and AXPerform.
func DesktopSnapshot() ([]DesktopItem, error) {
	d, err := readDesktop()
	if err != nil {
		return nil, err
	}
	return d.items, nil
}

func readDesktop() (*desktopWalk, error) {
	c, err := automation()
	if err != nil {
		return nil, err
	}
	reg := windowRegistry(0, 0)
	reg.mu.Lock()
	defer reg.mu.Unlock()
	d := &desktopWalk{reg: reg, keep: map[int]*comObject{}}
	// Use allTopWindows so ShellExperienceHost's notification toasts and notification center
	// (on higher Z-order bands skipped by EnumWindows) are included.
	for _, h := range allTopWindows() {
		cls := h.class()
		overflow := strings.Contains(cls, "Overflow") && isExplorer(h.pid()) // NotifyIconOverflowWindow (10), TopLevelWindowForOverflowXamlIsland (11)
		notice := cls == coreWindow && !h.cloaked() && strings.EqualFold(filepath.Base(processPath(h.pid())), "ShellExperienceHost.exe")
		if notice {
			r := h.rect()
			notice = r.Right-r.Left > 2 && r.Bottom-r.Top > 2 // skip 1x1 hidden/placeholder CoreWindows
		}
		if cls != "Shell_TrayWnd" && cls != "Shell_SecondaryTrayWnd" && !overflow && !notice || !h.visible() {
			continue
		}
		root, err := c.fromWindow(h)
		if err != nil {
			continue
		}
		cached, err := c.cache(root, c.subtree)
		root.release()
		if err != nil {
			continue
		}
		if notice {
			d.notice(cached, oneLine(h.title()), "")
			continue
		}
		first := len(d.items)
		d.visit(cached, overflow)
		if !overflow && markLit(h, d.items[first:]) {
			d.seen = true
		}
	}
	for id, el := range reg.elems {
		if d.keep[id] != el {
			el.release()
		}
	}
	reg.elems, reg.nodes, reg.paren = d.keep, d.nodes, map[int]int{}
	return d, nil
}

type desktopWalk struct {
	reg   *axRegistry
	keep  map[int]*comObject
	items []DesktopItem
	nodes []Node
	seen  bool // a taskbar is in sight
}

// visit lists el and its descendants that can be pressed; tray says it is in the
// notification area. It takes ownership of el.
func (d *desktopWalk) visit(el *comObject, tray bool) {
	kept := false
	defer func() {
		if !kept {
			el.release()
		}
	}()
	if len(d.items) >= 300 {
		return
	}
	p := readProps(el)
	// Windows 11 names its notification area's classes SystemTray.*; Windows 10 keeps the
	// icons in a toolbar inside TrayNotifyWnd.
	tray = tray || strings.HasPrefix(p.class, "SystemTray.") || p.class == "TrayNotifyWnd"
	if p.w > 0 && p.h > 0 && !p.offscreen && p.name != "" && (p.invoke || p.toggle || p.expand || p.selectable) {
		kept = true
		kind := "dock"
		if tray {
			kind = "status"
		}
		d.list(el, p, DesktopItem{Kind: kind}, true)
	}
	for _, kid := range cachedChildren(el) {
		d.visit(kid, tray)
	}
}

// notice lists the texts of a notification window and what can be pressed in it. above is
// what is listed of the elements around el: a notification's own name repeats its texts.
func (d *desktopWalk) notice(el *comObject, window, above string) {
	p, kids := readProps(el), cachedChildren(el)
	name, press := oneLine(p.name), p.invoke || p.toggle || p.expand || p.selectable
	if len(d.items) < 300 && p.w > 0 && p.h > 0 && !p.offscreen && name != "" && (press || len(kids) == 0 && !strings.Contains(above, name)) {
		d.list(el, p, DesktopItem{Kind: "notice", App: window}, press)
		above += "\n" + name
	} else {
		el.release()
	}
	for _, kid := range kids {
		d.notice(kid, window, above)
	}
}

// list adds an element to the items and keeps it.
func (d *desktopWalk) list(el *comObject, p uiaProps, it DesktopItem, press bool) {
	it.ID, it.Role, it.Label = d.reg.idFor(p.key, el, d.keep), roleOf(p, false), oneLine(p.name)
	it.X, it.Y, it.W, it.H = p.x, p.y, p.w, p.h
	d.items = append(d.items, it)
	n := Node{ID: it.ID, Role: it.Role, Label: it.Label, X: p.x, Y: p.y, W: p.w, H: p.h}
	if press {
		n.Actions = []string{"AXPress"}
	}
	d.nodes = append(d.nodes, n)
}

func isExplorer(pid int) bool {
	return strings.EqualFold(filepath.Base(processPath(pid)), "explorer.exe")
}

// oneLine is a notification icon's tooltip on one line, without the direction marks the
// clock puts around its date ("时钟 4:40\n\u200e2026/\u200e12/\u200e12", 2026-12-12).
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\u200e' || r == '\u200f' {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
