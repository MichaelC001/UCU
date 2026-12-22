package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// A picture of a page, and keys the browser takes as a person's, need the tab drawn in a
// window. The session's own tab is shown in a window of its own for that, behind the user's
// (the extension's stage.js), which keeps drawing while covered (platform.KeepDrawn). The tab
// goes back to its group once the session has left it alone for stageHold, so that a window
// that draws all the while costs power only while it is used. A tab of the user's is never
// moved: it is pictured only while its window shows it.

const stageHold = time.Minute

type stagedTab struct {
	session string
	pid     int
	win     platform.Window
	release func() // of KeepDrawn
	back    *time.Timer
}

var webStaged = struct {
	sync.Mutex
	of map[int]*stagedTab // by tab
}{of: map[int]*stagedTab{}}

// stageTab shows the session's tab in its own window, or keeps it there, and returns that
// window.
func (e *Engine) stageTab(session string, at browser.At) (int, platform.Window, error) {
	return e.stageTabMode(session, at, true)
}

func (e *Engine) stageTabMode(session string, at browser.At, requireWindow bool) (int, platform.Window, error) {
	pid := e.Browser.PIDOf(at.TabID)
	webStaged.Lock()
	existing := webStaged.of[at.TabID]
	webStaged.Unlock()
	// A browser window made without focus off any shown desktop while the browser still
	// takes itself for active (from a prior key hold) is never accepted as its main or key
	// window afterwards (Chrome 154, macOS 27.2, 2026-12-19).
	if pid > 0 && (existing == nil || !platform.WindowOf(pid, existing.win.ID)) {
		platform.KeyReleasePID(pid)
	}
	before, _ := platform.Windows(pid)
	order := platform.HoldOrder(pid)
	var drawn []browser.Rect
	for _, d := range platform.DesktopScreens() {
		drawn = append(drawn, browser.Rect{X: d.X, Y: d.Y, W: d.W, H: d.H})
	}
	s, err := e.web(session).Stage(at, e.tabGroup(session), openedBy(session, at.TabID), drawn)
	if err != nil {
		if browser.Code(err) == "not_own" {
			openHint := "browser_open with new_tab=true opens the page in a tab of your own"
			if e.inProgram() {
				openHint = "openTab(url) opens the page in a tab of your own"
			}
			err = fmt.Errorf("tab %d is the user's, and it is not moved out of their window: it can be pictured only while its window shows it. %s", at.TabID, openHint)
		}
		return 0, platform.Window{}, err
	}
	// Headless browsers have no OS desktop windows, yet Chrome still paints the newly staged
	// tab window directly. When the caller only needs a paint (e.g. flushing a deferred
	// dialog close event), skip waiting for a desktop window handle.
	if !requireWindow && (pid == 0 || len(before) == 0) {
		order()
		return pid, platform.Window{}, nil
	}
	webStaged.Lock()
	defer webStaged.Unlock()
	st := webStaged.of[at.TabID]
	if st == nil || s.Fresh {
		v := browserView{}
		if s.Fresh {
			v = newWindow(pid, before, s.Window)
		} else {
			v = browserWindow(pid, s.Window)
		}
		if v.win.ID == 0 {
			if !requireWindow {
				order()
				return pid, platform.Window{}, nil
			}
			go e.unstage(at.TabID)
			return 0, platform.Window{}, fmt.Errorf("the window made for tab %d was not found on the screen", at.TabID)
		}
		if st != nil {
			st.back.Stop()
			st.release()
		}
		st = &stagedTab{session: session, pid: pid, win: v.win, release: platform.KeepDrawn(v.win.ID)}
		order()
		tab := at.TabID
		st.back = time.AfterFunc(stageHold, func() { e.unstage(tab) })
		webStaged.of[at.TabID] = st
	}
	st.back.Reset(stageHold)
	return st.pid, st.win, nil
}

// flushDialogClose paints an agent-owned hidden tab in its own background window just long
// enough for Chrome to deliver a deferred native <dialog> close event, then returns the tab
// to its original window and group. User tabs are never moved (returns false).
func (e *Engine) flushDialogClose(session string, at browser.At) bool {
	webStaged.Lock()
	alreadyStaged := webStaged.of[at.TabID] != nil
	webStaged.Unlock()
	if alreadyStaged {
		painted, err := e.web(session).WaitPaint(at)
		return err == nil && painted
	}
	_, win, err := e.stageTabMode(session, at, false)
	if err != nil {
		return false
	}
	defer func() {
		webStaged.Lock()
		tracked := webStaged.of[at.TabID] != nil
		webStaged.Unlock()
		if tracked {
			e.unstage(at.TabID)
		} else {
			_ = e.Browser.For(context.Background(), nil, nil).Unstage(at.TabID, e.tabGroup(session))
		}
	}()
	if win.ID != 0 {
		platform.DrawPages(win.ID)
	}
	painted, err := e.web(session).WaitPaint(at)
	return err == nil && painted
}

// tabWindow is the window a tab is in, at b: the one made for it when it is staged, known by
// its number. Two of them in the same place with the same title were not told apart by where
// they lie, nor one made for another tab from the user's window it came from (2026-12-19).
func tabWindow(tab, pid int, b browser.Rect) browserView {
	webStaged.Lock()
	st := webStaged.of[tab]
	var others []uint32
	for t, o := range webStaged.of {
		if t != tab && o.pid == pid {
			others = append(others, o.win.ID)
		}
	}
	webStaged.Unlock()
	if st == nil && len(others) == 0 {
		return findBrowserWindow(pid, b)
	}
	wins, _ := platform.Windows(pid)
	if st != nil {
		for _, w := range wins {
			if w.ID == st.win.ID {
				return browserView{win: w, ext: b, scale: platform.BrowserScale(w.ID)}
			}
		}
	}
	return matchWindow(slices.DeleteFunc(wins, func(w platform.Window) bool { return slices.Contains(others, w.ID) }), b)
}

// newWindow is the browser's window at b that was not among before: the one made for a tab
// has the frame of the user's it came from, and often the title of the page they show too.
func newWindow(pid int, before []platform.Window, b browser.Rect) browserView {
	for deadline := time.Now().Add(time.Second); ; time.Sleep(50 * time.Millisecond) {
		now, _ := platform.Windows(pid)
		now = slices.DeleteFunc(now, func(w platform.Window) bool {
			return slices.ContainsFunc(before, func(o platform.Window) bool { return o.ID == w.ID })
		})
		if v := matchWindow(now, b); v.win.ID != 0 || time.Now().After(deadline) {
			return v
		}
	}
}

// unstage has a staged tab go back to where it was, into its session's group.
func (e *Engine) unstage(tab int) {
	webStaged.Lock()
	st := webStaged.of[tab]
	delete(webStaged.of, tab)
	webStaged.Unlock()
	if st == nil {
		return
	}
	st.back.Stop()
	st.release()
	_ = e.Browser.For(context.Background(), nil, nil).Unstage(tab, e.tabGroup(st.session))
}

// unstageSession sends the session's staged tabs back, before its group closes with it.
func (e *Engine) unstageSession(session string) {
	webStaged.Lock()
	var tabs []int
	for tab, st := range webStaged.of {
		if st.session == session {
			tabs = append(tabs, tab)
		}
	}
	webStaged.Unlock()
	for _, tab := range tabs {
		e.unstage(tab)
	}
}

// webShot is a picture of the page a tab shows: the session's own tab is staged for it, one
// of the user's has to be the one its window shows.
func (e *Engine) webShot(session string, at browser.At, tab browser.TabNow) ([]byte, error) {
	if err := e.webKept(session, at); err != nil {
		return nil, err
	}
	web := e.web(session)
	// A tab its window shows is pictured there. The session's own tab is staged when it is not,
	// or when that window is not drawn: one browser_show turned the user's window to, on a
	// desktop out of sight (2026-12-19).
	staged, fresh := !tab.Active, false
	var shown error
	for {
		var win platform.Window
		if staged {
			var err error
			if _, win, err = e.stageTab(session, at); err != nil {
				if shown != nil {
					return nil, shown
				}
				return nil, err
			}
		} else {
			win = browserWindow(e.Browser.PIDOf(at.TabID), tab.Window).win
		}
		if win.ID != 0 {
			platform.DrawPages(win.ID)
		}
		shot, err := web.Capture(at)
		if err == nil {
			return shot.Image, nil
		}
		switch {
		case browser.Code(err) != "not_drawn" || fresh:
			return nil, err
		case !staged:
			staged, shown = true, err
		default:
			// A window the user uncovered for a moment and covered again before KeepDrawn: a new
			// one draws from the start.
			e.unstage(at.TabID)
			fresh = true
		}
	}
}

type webKeyArgs struct {
	TabID   flexInt `json:"tab_id"`
	Tab     flexTab `json:"tab"`
	Key     string  `json:"key"`
	Element flexInt `json:"element"`
}

// webKey presses keys in the session's tab, staged in its own window: they reach the page
// from outside it, as a person's would, by the same way as press_key.
func (e *Engine) webKey(session string, a webKeyArgs) Result {
	if strings.TrimSpace(a.Key) == "" {
		return errorResult("key is empty")
	}
	var secure bool
	r := e.webAct(session, webStep{tab: a.TabID, tabName: a.Tab, element: a.Element, kind: actScroll, act: func(web browser.Calls, at browser.At) (webDone, error) {
		pid, win, err := e.stageTab(session, at)
		if err != nil {
			return webDone{}, err
		}
		if a.Element != 0 {
			if err := web.Focus(at, int(a.Element)); err != nil {
				return webDone{}, err
			}
		}
		pressed := e.pressKey(session, keyArgs{appArgs: appArgs{App: fmt.Sprint(pid), Window: fmt.Sprint(win.ID), Screenshot: new(false)}, Key: a.Key})
		secure = pressed.secure
		if pressed.IsError {
			return webDone{}, errors.New(pressed.Text)
		}
		return webDone{note: fmt.Sprintf("Pressed %s.", a.Key)}, nil
	}})
	r.secure = r.secure || secure
	return r
}
