package engine

import (
	"context"
	"errors"
	"time"

	"ucu/internal/platform"
)

// OpenExtensionPage handles the user's click on Open Extensions. Chrome's startup
// URL filter discarded chrome://extensions on Windows (2026-12-18). Use the selected
// browser's address bar once it has a window.
func (e *Engine) OpenExtensionPage(ctx context.Context, app platform.AppInfo, page string) error {
	open := e.For(ctx, false)
	open.userExtensionPage = true
	if err := open.ended(); err != nil {
		return err
	}
	t, err := targetNoReopen(app.Path, "")
	if err != nil {
		var ambiguous severalError
		if errors.As(err, &ambiguous) {
			return err
		}
		err = open.inUserPause(func() error {
			_, _, err := platform.LaunchApp(app.Path)
			return err
		})
		if err != nil {
			return err
		}
	}
	for deadline := time.Now().Add(4 * time.Second); t.win.ID == 0; {
		if err := open.ended(); err != nil {
			return err
		}
		t, err = targetNoReopen(app.Path, "")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(150 * time.Millisecond)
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
