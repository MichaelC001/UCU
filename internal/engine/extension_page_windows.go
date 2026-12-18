package engine

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"ucu/internal/platform"
)

// OpenExtensionPage handles the user's click on Open Extensions. Chrome's startup
// URL filter discarded chrome://extensions on Windows (2026-12-18). Wait for a
// browser window with a usable toolbar, including after first-run onboarding.
func (e *Engine) OpenExtensionPage(ctx context.Context, app platform.AppInfo, page string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	open := e.For(ctx, false)
	open.userExtensionPage = true
	if err := open.ended(); err != nil {
		return err
	}
	running, t := extensionBrowserWindow(app.Path)
	if !running {
		if err := open.inUserPause(func() error {
			_, _, err := platform.LaunchApp(app.Path)
			return err
		}); err != nil {
			return err
		}
	}
	for t.win.ID == 0 {
		if err := open.ended(); err != nil {
			return err
		}
		time.Sleep(300 * time.Millisecond)
		_, t = extensionBrowserWindow(app.Path)
	}
	const session = "open-extension-page"
	turn := open.turnOf(appKey(t.app))
	if !turn.take(ctx, session) {
		return ctx.Err()
	}
	defer turn.give()

	result := open.navigate(session, urlArgs{appArgs: appArgs{Foreground: true}, URL: page, NewTab: true}, t)
	if result.IsError {
		return errors.New(result.Text)
	}
	return nil
}

func extensionBrowserWindow(path string) (running bool, chosen target) {
	apps, _ := platform.Apps()
	windows, _ := platform.OpenWindows()
	var candidates []target
	for _, app := range apps {
		if !strings.EqualFold(app.Path, path) {
			continue
		}
		running = true
		for _, w := range windows[app.PID] {
			if !w.Popup && usableWindow(w) {
				candidates = append(candidates, target{app: app, win: w, view: NewView(w.X, w.Y, w.W, w.H)})
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i].win, candidates[j].win
		if a.Onscreen != b.Onscreen {
			return a.Onscreen
		}
		return a.Order < b.Order
	})
	for _, t := range candidates {
		if t.reached(nil) != nil {
			continue
		}
		snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
		if err != nil {
			continue
		}
		if pages := topLevelPages(snap.Nodes); len(pages) > 0 {
			page := platform.AXWebURL(t.app.PID, t.win.ID, pages[0].ID)
			if browserOnboarding(page) {
				return running, target{}
			}
		}
		if addressField(snap.Nodes) != nil && len(browserTabIDs(snap.Nodes)) > 0 {
			return running, t
		}
	}
	return running, target{}
}
