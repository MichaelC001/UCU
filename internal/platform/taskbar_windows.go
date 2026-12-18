package platform

import (
	"image"
	"maps"
	"slices"
	"strings"
	"time"
)

// Which taskbar buttons Windows has lit, to say that their app wants the user's attention.
// For WeChat, which shows no notifications of Windows', that is the sign of a new message
// while its window is out of sight, and the button's name says nothing of it ("微信 - 1 个运行
// 窗口", Windows 11, 2026-12-12). It is read off the screen: the messages of flash_windows.go
// tell only what was lit since UCU started.

// markLit sets Lit on the buttons of a taskbar, and reports whether any is in sight.
func markLit(bar hwnd, items []DesktopItem) (seen bool) {
	r := bar.rect()
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	var img *image.NRGBA
	var err error
	withoutCursors(func() { img, err = scaleDC(screen, screen, r, 0, 0) })
	if err != nil {
		return false
	}
	base := barRedness(img)
	for i := range items {
		it := &items[i]
		if it.Kind != "dock" {
			continue
		}
		if windowAtPoint(point{int32(it.X + it.W/2), int32(it.Y + it.H/2)}).root() != bar { // hidden, or under a full screen
			it.Lit = hasNews(it.Label, false)
			continue
		}
		seen = true
		on := image.Rect(int(it.X), int(it.Y), int(it.X+it.W), int(it.Y+it.H)).Sub(image.Pt(int(r.Left), int(r.Top)))
		lit, samples := litPlate(img, on, base)
		if debugging && slices.Max(samples[:]) > 0 {
			debugf("taskbar button at %d: redness %v, the bar's %d", on.Min.X, samples, base)
		}
		it.Lit = lit || hasNews(it.Label, true)
	}
	return seen
}

// barRedness is the usual redness of a taskbar, which the wallpaper shines through.
func barRedness(img *image.NRGBA) int {
	const points = 64
	var all []int
	for i := range points {
		all = append(all, redness(img, img.Rect.Dx()*(2*i+1)/(2*points), img.Rect.Dy()*(2*i+1)/(2*points)))
	}
	slices.Sort(all)
	return all[points/2]
}

// hasNews reports whether a window behind the button with this name was lit by its app
// since UCU started; now asks for one that blinks, and may be dark at the moment.
func hasNews(label string, now bool) bool {
	var news []hwnd
	taskButtons.Lock()
	for w, b := range taskButtons.of {
		if b.news && (!now || time.Since(b.flashed) < 1200*time.Millisecond) {
			news = append(news, w)
		}
	}
	taskButtons.Unlock()
	return slices.ContainsFunc(news, func(w hwnd) bool { return buttonOf(label, w) })
}

// buttonOf reports whether a taskbar button's name is that of a window or its app.
func buttonOf(label string, w hwnd) bool {
	names := []string{w.title()}
	if path := processPath(ownerPID(w)); path != "" {
		names = append(names, fileDescription(path), UserName(path, fileDescription(path)))
	}
	return slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.Contains(label, n) })
}

// newsAtStart notes the buttons already lit when UCU starts, so that none is put out, but for
// those UCU's own input had lit before it was restarted: they are put out now. When the window
// behind a lit one is not known, or no taskbar is in sight, every other window may be it.
func newsAtStart() {
	ours, news := loadTaskButtons()
	for h := range ours {
		clearFlash(h)
		debugf("put out the taskbar button of %s, left lit by UCU before a restart", h.class())
	}
	justPutOut := func(label string) bool { // and still red
		return slices.ContainsFunc(slices.Collect(maps.Keys(ours)), func(h hwnd) bool { return buttonOf(label, h) })
	}
	var lit []string
	d, err := readDesktop()
	seen := err == nil && d.seen
	if seen {
		for _, it := range d.items {
			if it.Lit && !justPutOut(it.Label) {
				lit = append(lit, it.Label)
			}
		}
	}
	frontRoot := foregroundWindow().rootOwner()
	var all, theirs []hwnd
	for _, h := range enumWindows() {
		if !appWindow(h) || ours[h.rootOwner()] {
			continue
		}
		all = append(all, h)
		if slices.ContainsFunc(lit, func(l string) bool { return buttonOf(l, h) }) || news[h.rootOwner()] && h.rootOwner() != frontRoot {
			theirs = append(theirs, h)
		}
	}
	if len(theirs) == 0 && (!seen || len(lit) > 0) {
		theirs = all
	}
	debugf("taskbar buttons lit before UCU started: %q; %d windows keep theirs", lit, len(theirs))
	taskButtons.Lock()
	defer taskButtons.Unlock()
	for _, h := range theirs {
		taskButtonOf(h.rootOwner()).news = true
	}
	scheduleTaskButtonsSave()
}
