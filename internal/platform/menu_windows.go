package platform

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Menus. A classic menu bar (a menu handle on the window) is read and chosen without
// opening it, as on macOS: the app is told the menu is about to open, so it updates which
// items apply, then gets the item's command. Menus an app draws itself (Windows 11
// Notepad, WinUI, WPF) exist only while open: UCU opens each level through UI Automation,
// chooses the item, and closes what is still open.

const (
	wmCommand       = 0x0111
	wmInitMenu      = 0x0116
	wmInitMenuPopup = 0x0117

	miimState    = 0x1
	miimID       = 0x2
	miimSubmenu  = 0x4
	miimString   = 0x40
	miimFType    = 0x100
	mftSeparator = 0x800
	mfsDisabled  = 0x3
)

type menuItemInfo struct {
	size, mask, ftype, state, id      uint32
	submenu, checked, unchecked, data uintptr
	typeData                          *uint16
	cch                               uint32
	bmpItem                           uintptr
}

// menuWindow is the app's front window, whose menu bar the menu tools use.
func menuWindow(pid int) (hwnd, error) {
	if Quiet(pid) {
		return 0, ErrQuiet
	}
	if ws := appWindows(pid); len(ws) > 0 {
		return ws[0], nil
	}
	return 0, errors.New("the app has no window, so no menu bar")
}

var accelSuffix = regexp.MustCompile(`\s*\(&?\w\)$`)

// menuTitle cleans a menu text: the access-key ampersand, a "(&F)" access key after a
// translated title, and the shortcut after a tab.
func menuTitle(text string) (title, shortcut string) {
	title, shortcut, _ = strings.Cut(text, "\t")
	title = strings.ReplaceAll(strings.ReplaceAll(title, "&&", "\x00"), "&", "")
	title = accelSuffix.ReplaceAllString(strings.ReplaceAll(title, "\x00", "&"), "")
	return strings.TrimSpace(title), strings.TrimSpace(shortcut)
}

func menuMatches(title, want string) bool {
	trim := func(s string) string { return strings.ToLower(strings.Trim(s, " .…")) }
	a := trim(title)
	return a != "" && a == trim(want)
}

// missingItem is the answer for a menu or an item that is not there by that name. Sublime
// Text's menu bar has ten menus without a name, and the answer ended in "there are:"
// (2026-12-12).
func missingItem(want string, titles []string) error {
	named := slices.DeleteFunc(slices.Clone(titles), func(t string) bool { return t == "" })
	if len(named) == 0 && len(titles) > 0 {
		return errUnnamed(len(titles))
	}
	return fmt.Errorf("no menu item %q; there are: %s", want, strings.Join(named, ", "))
}

func errUnnamed(n int) error {
	return fmt.Errorf("this app does not tell the names of its %d menus or items here, so none can be listed or chosen by name. "+
		"Open a menu with the keyboard instead: press_key alt+<the letter underlined in its name> (alt+f for File in most apps), then the arrow keys and Return, with a screenshot to see where they are", n)
}

// AXMenu chooses the menu item at the path, such as ["File", "Save"].
func (t Target) AXMenu(path []string) error {
	pid := t.PID
	if len(path) < 2 {
		return errors.New(`menu path needs at least a menu and an item, e.g. ["File", "Save"]`)
	}
	h, err := menuWindow(pid)
	if err != nil {
		return err
	}
	if m := menuHandle(h); m != 0 {
		return t.classicChoose(h, m, path)
	}
	return t.drawnMenu(h, pid, path, true, nil)
}

// AXMenus lists the menu bar, or the items under a path.
func AXMenus(pid int, path []string) ([]MenuItem, error) {
	h, err := menuWindow(pid)
	if err != nil {
		return nil, err
	}
	if m := menuHandle(h); m != 0 {
		return classicList(h, m, path)
	}
	var out []MenuItem
	err = (Target{PID: pid, Window: uint32(h)}).drawnMenu(h, pid, path, false, &out)
	return out, err
}

// AXCloseMenus closes the menus the app has open, as Escape does. Menus UCU reads are
// never opened, but a context menu a click opened stays open while the app is in the
// background: File Explorer's still was after 45 s (2026-12-12).
func AXCloseMenus(pid int) int {
	if w, ok := keyWindows.Load(pid); ok && !w.(hwnd).valid() {
		keyWindows.Delete(pid)
	}
	n := 0
	for ; n < 3 && menuOpen(pid); n++ {
		if to, err := PrepareKey(pid, false); err == nil {
			KeyEvent(to, KeyEscape, 0, true)
			KeyEvent(to, KeyEscape, 0, false)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return n
}

// menuOpen reports whether the app shows a menu: a classic one, or one in a pop-up window
// as XAML's (PopupHost, Xaml_WindowedPopupClass).
func menuOpen(pid int) bool {
	for _, h := range enumWindows() {
		if h.pid() == pid && h.visible() && !h.cloaked() && !appWindow(h) &&
			(h.class() == "#32768" || strings.Contains(h.class(), "Popup")) {
			return true
		}
	}
	return false
}

// —— classic menus ——

func menuHandle(h hwnd) uintptr {
	m, _, _ := procGetMenu.Call(uintptr(h))
	if m == 0 {
		return 0
	}
	if n, _, _ := procGetMenuItemCount.Call(m); int32(n) <= 0 {
		return 0
	}
	return m
}

type classicItem struct {
	MenuItem
	id  uint32
	sub uintptr
}

// classicItems reads a menu after telling the window it opens (index < 0: the menu bar).
func classicItems(h hwnd, m uintptr, index int) []classicItem {
	var res uintptr
	if index < 0 {
		procSendMessageTimeoutW.Call(uintptr(h), wmInitMenu, m, 0, smtoAbortIfHung, 500, uintptr(unsafe.Pointer(&res)))
	} else {
		procSendMessageTimeoutW.Call(uintptr(h), wmInitMenuPopup, m, uintptr(index), smtoAbortIfHung, 500, uintptr(unsafe.Pointer(&res)))
	}
	n, _, _ := procGetMenuItemCount.Call(m)
	var out []classicItem
	for i := range int(int32(n)) {
		var buf [260]uint16
		mi := menuItemInfo{mask: miimState | miimID | miimSubmenu | miimString | miimFType, typeData: &buf[0], cch: uint32(len(buf))}
		mi.size = uint32(unsafe.Sizeof(mi))
		if r, _, _ := procGetMenuItemInfoW.Call(m, uintptr(i), 1, uintptr(unsafe.Pointer(&mi))); r == 0 {
			continue
		}
		title, shortcut := menuTitle(windows.UTF16ToString(buf[:]))
		it := classicItem{MenuItem: MenuItem{Title: title, Shortcut: shortcut,
			Disabled: mi.state&mfsDisabled != 0, Separator: mi.ftype&mftSeparator != 0}, id: mi.id, sub: mi.submenu}
		if mi.submenu != 0 {
			it.Count = itemCount(mi.submenu)
		}
		out = append(out, it)
	}
	return out
}

// itemCount counts a menu's items, not its separators, as list_menus shows them.
func itemCount(m uintptr) int {
	n, _, _ := procGetMenuItemCount.Call(m)
	count := 0
	for i := range int(int32(n)) {
		mi := menuItemInfo{mask: miimFType}
		mi.size = uint32(unsafe.Sizeof(mi))
		if r, _, _ := procGetMenuItemInfoW.Call(m, uintptr(i), 1, uintptr(unsafe.Pointer(&mi))); r != 0 && mi.ftype&mftSeparator == 0 {
			count++
		}
	}
	return count
}

// classicFind walks the path and returns the last item and the menu it is in.
func classicFind(h hwnd, m uintptr, path []string) (classicItem, error) {
	items := classicItems(h, m, -1)
	var found classicItem
	for depth, want := range path {
		if depth > 0 {
			if found.sub == 0 {
				return found, fmt.Errorf("%q has no items under it", found.Title)
			}
			items = classicItems(h, found.sub, indexOf(items, found))
		}
		var titles []string
		ok := false
		for _, it := range items {
			if it.Separator {
				continue
			}
			titles = append(titles, it.Title)
			if menuMatches(it.Title, want) {
				found, ok = it, true
				break
			}
		}
		if !ok {
			return found, missingItem(want, titles)
		}
	}
	return found, nil
}

func indexOf(items []classicItem, it classicItem) int {
	for i, x := range items {
		if x.sub == it.sub && x.id == it.id {
			return i
		}
	}
	return 0
}

func (t Target) classicChoose(h hwnd, m uintptr, path []string) error {
	it, err := classicFind(h, m, path)
	if err != nil {
		return err
	}
	if it.sub != 0 {
		return fmt.Errorf("%q is a menu; add the item to choose in it", it.Title)
	}
	if it.Disabled {
		return ErrMenuDisabled
	}
	if err := t.check(); err != nil {
		return err
	}
	if !postMessage(h, wmCommand, uintptr(it.id&0xFFFF), 0) {
		return errors.New("the app did not take the menu command")
	}
	flush(h, 1)
	return nil
}

func classicList(h hwnd, m uintptr, path []string) ([]MenuItem, error) {
	items := classicItems(h, m, -1)
	if len(path) > 0 {
		it, err := classicFind(h, m, path)
		if err != nil {
			return nil, err
		}
		if it.sub == 0 {
			return nil, fmt.Errorf("%q is an item, not a menu", it.Title)
		}
		items = classicItems(h, it.sub, 0)
	}
	var out []MenuItem
	named, unnamed := 0, 0
	for _, it := range items {
		switch {
		case it.Separator:
			out = append(out, it.MenuItem)
		case it.Title == "":
			unnamed++
		default:
			out, named = append(out, it.MenuItem), named+1
		}
	}
	if named == 0 && unnamed > 0 {
		return nil, errUnnamed(unnamed)
	}
	return out, nil
}

// —— menus the app draws ——

type drawnItem struct {
	el   *comObject
	p    uiaProps
	menu string // runtime id of the menu bar, menu or item it hangs off
}

// drawnItems reads the menu items of the window and the pop-ups of its app, with the menu
// bar's id. The title bar's system menu is left out.
func drawnItems(c *uiaClient, h hwnd, pid int) (items []drawnItem, bar string) {
	wins := []hwnd{h}
	for _, w := range enumWindows() {
		if w != h && w.pid() == h.pid() && w.visible() && !w.cloaked() && !appWindow(w) {
			wins = append(wins, w)
		}
	}
	// A pop-up the window's tree already holds is read again as a window: Notepad's menus
	// were listed twice (2026-12-12).
	seen := map[string]bool{}
	var visit func(el *comObject, menu string)
	visit = func(el *comObject, menu string) {
		for _, k := range cachedChildren(el) {
			p := readProps(k)
			if p.key == "" { // a .NET menu's items have no runtime id (2026-12-13)
				for p.key = menu + "/" + p.name; seen[p.key]; {
					p.key += "#"
				}
			}
			if seen[p.key] {
				k.release()
				continue
			}
			seen[p.key] = true
			under, keep := menu, false
			switch p.controlType {
			case ctTitleBar:
				k.release()
				continue
			case ctMenuBar:
				under = p.key
				if bar == "" {
					bar = p.key
				}
			case ctMenu:
				under = p.key
			case ctMenuItem:
				if menu != "" {
					items = append(items, drawnItem{el: k, p: p, menu: menu})
					keep = true
				}
				under = p.key
			}
			visit(k, under)
			if !keep {
				k.release()
			}
		}
	}
	for _, w := range wins {
		root, err := c.fromWindow(w)
		if err != nil {
			continue
		}
		cached, err := c.cache(root, c.subtree)
		root.release()
		if err != nil {
			continue
		}
		visit(cached, "")
		cached.release()
	}
	return items, bar
}

// firstUnder is the first item of a menu, or nil.
func firstUnder(items []drawnItem, menu string) *drawnItem {
	for i := range items {
		if items[i].menu == menu {
			return &items[i]
		}
	}
	return nil
}

func releaseItems(items []drawnItem) {
	for _, it := range items {
		it.el.release()
	}
}

// drawnMenu walks the path through menus the app draws, opening each level, then chooses
// the last item (choose) or lists the items under the path (into out).
func (t Target) drawnMenu(h hwnd, pid int, path []string, choose bool, out *[]MenuItem) error {
	c, err := automation()
	if err != nil {
		return err
	}
	// top is the window an item is in: a menu that is open, or the app's.
	top := func(p uiaProps) hwnd {
		for _, w := range popups(h) {
			if r := w.rect(); p.x >= float64(r.Left) && p.y >= float64(r.Top) && p.x < float64(r.Right) && p.y < float64(r.Bottom) {
				return w
			}
		}
		return h
	}
	var opened []*comObject // expanded items, closed in reverse at the end
	var pressed *comObject  // a .NET menu opened by a press, which another one closes
	defer func() {
		if pressed != nil {
			_, _ = t.pressPosted(pressed, h)
			pressed.release()
		}
		for i := len(opened) - 1; i >= 0; i-- {
			if p := pattern(opened[i], patExpandCollapse); p != nil {
				p.call(4) // Collapse
				p.release()
			}
			opened[i].release()
		}
	}()
	items, bar := drawnItems(c, h, pid)
	if bar == "" {
		releaseItems(items)
		return errors.New("the app has no menu bar")
	}
	level := bar
	for depth := 0; ; depth++ {
		var here []drawnItem
		for _, it := range items {
			if it.menu == level {
				here = append(here, it)
			}
		}
		if depth == len(path) { // list this level
			var titles []string
			for _, it := range here {
				titles = append(titles, it.p.name)
				*out = append(*out, MenuItem{Title: it.p.name, Disabled: !it.p.enabled})
			}
			releaseItems(items)
			if len(here) > 0 && strings.Join(titles, "") == "" {
				*out = nil
				return errUnnamed(len(here))
			}
			return nil
		}
		var found *drawnItem
		var titles []string
		for i, it := range here {
			titles = append(titles, it.p.name)
			if menuMatches(it.p.name, path[depth]) {
				found = &here[i]
				break
			}
		}
		if found == nil {
			releaseItems(items)
			return missingItem(path[depth], titles)
		}
		last := depth == len(path)-1
		if last && choose {
			el := found.el
			el.addRef()
			releaseItems(items)
			defer el.release()
			if !found.p.enabled {
				return ErrMenuDisabled
			}
			if found.p.expand && !found.p.invoke {
				return fmt.Errorf("%q is a menu; add the item to choose in it", found.p.name)
			}
			if done, err := t.pressPosted(el, top(found.p)); done {
				if err == nil && pressed != nil { // the menu closes with the choice
					pressed.release()
					pressed = nil
				}
				return err
			}
			return shielded(h, func() error {
				if err := t.check(); err != nil {
					return err
				}
				return invoke(el)
			})
		}
		if !found.p.expand && firstUnder(items, found.p.key) != nil {
			// A .NET menu: its items are listed while it is closed, without a place.
			level = found.p.key
			if !choose {
				continue
			}
			el, at := found.el, top(found.p)
			el.addRef()
			releaseItems(items)
			done, err := t.pressPosted(el, at)
			if pressed == nil {
				pressed = el
			} else {
				el.release()
			}
			if err != nil || !done {
				return fmt.Errorf("the menu %q did not open: %w", path[depth], cmp.Or(err, errNoPattern))
			}
			for deadline := time.Now().Add(time.Second); ; {
				time.Sleep(60 * time.Millisecond)
				items, _ = drawnItems(c, h, pid)
				if it := firstUnder(items, level); it != nil && it.p.w > 0 {
					break
				}
				releaseItems(items)
				if time.Now().After(deadline) {
					return fmt.Errorf("the menu %q did not open", path[depth])
				}
			}
			continue
		}
		if !found.p.expand {
			releaseItems(items)
			return fmt.Errorf("%q has no items under it", found.p.name)
		}
		before := map[string]bool{}
		for _, it := range items {
			before[it.menu] = true
		}
		el, key := found.el, found.p.key
		el.addRef()
		releaseItems(items)
		opened = append(opened, el)
		if err := shielded(h, func() error {
			if err := t.check(); err != nil {
				return err
			}
			return expand(el)
		}); err != nil {
			return err
		}
		// The items show up under the item itself, or in a menu that was not there before.
		level = ""
		for deadline := time.Now().Add(time.Second); level == "" && time.Now().Before(deadline); {
			time.Sleep(60 * time.Millisecond)
			items, _ = drawnItems(c, h, pid)
			for _, it := range items {
				if it.menu == key || (!before[it.menu] && it.menu != bar) {
					level = it.menu
					break
				}
			}
			if level == "" {
				releaseItems(items)
				items = nil
			}
		}
		if level == "" {
			return fmt.Errorf("the menu %q did not open", path[depth])
		}
	}
}

func expand(el *comObject) error {
	p := pattern(el, patExpandCollapse)
	if p == nil {
		return errNoPattern
	}
	defer p.release()
	return hrResult("open the menu", p.call(3))
}
