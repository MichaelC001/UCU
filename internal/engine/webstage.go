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
	pid := e.Browser.PIDOf(at.TabID)
	before, _ := platform.Windows(pid)
	order := platform.HoldOrder(pid)
	var drawn []browser.Rect
	for _, d := range platform.DesktopScreens() {
		drawn = append(drawn, browser.Rect{X: d.X, Y: d.Y, W: d.W, H: d.H})
	}
	s, err := e.web(session).Stage(at, e.tabGroup(session), openedBy(session, at.TabID), drawn)
	if err != nil {
		if browser.Code(err) == "not_own" {
			err = fmt.Errorf("tab %d is the user's, and it is not moved out of their window: it can be pictured only while its window shows it. "+
				"browser_open with new_tab=true opens the page in a tab of your own", at.TabID)
		}
		return 0, platform.Window{}, err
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

// tabWindow is the window a tab is in, at b: the one made for it when it is staged, known by
// its number. Two of them in the same place with the same title were not told apart by where
// they lie (2026-12-19).
func tabWindow(tab, pid int, b browser.Rect) browserView {
	webStaged.Lock()
	st := webStaged.of[tab]
	webStaged.Unlock()
	if st != nil {
		wins, _ := platform.Windows(pid)
		for _, w := range wins {
			if w.ID == st.win.ID {
				return browserView{win: w, ext: b, scale: platform.BrowserScale(w.ID)}
			}
		}
	}
	return findBrowserWindow(pid, b)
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
	for try := 0; ; try++ {
		var win platform.Window
		if tab.Active {
			win = browserWindow(e.Browser.PIDOf(at.TabID), tab.Window).win
		} else {
			var err error
			if _, win, err = e.stageTab(session, at); err != nil {
				return nil, err
			}
		}
		if win.ID != 0 {
			platform.DrawPages(win.ID)
		}
		shot, err := web.Capture(at)
		if err == nil {
			return shot.Image, nil
		}
		// A window the user uncovered for a moment and covered again before KeepDrawn: a new one
		// draws from the start.
		if browser.Code(err) != "not_drawn" || tab.Active || try > 0 {
			return nil, err
		}
		e.unstage(at.TabID)
	}
}

type webKeyArgs struct {
	TabID   flexInt `json:"tab_id"`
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
	r := e.webAct(session, webStep{tab: a.TabID, element: a.Element, kind: actScroll, act: func(web browser.Calls, at browser.At) (webDone, error) {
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
