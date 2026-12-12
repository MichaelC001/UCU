package platform

import "sync"

// The handlers of the native interface's choices, set by the daemon. The interface calls
// them through uiEvents, off its own thread.

var (
	handlersMu   sync.Mutex
	statusAction func(action, arg string)
	hotkeyFired  func()
	siteInput    func(text string) (id string, existing bool)
)

// OnSiteInput sets what reads a website typed in the window: the entry to add, or the one
// already listed, or "" when it cannot be added. The window waits for it.
func OnSiteInput(f func(text string) (id string, existing bool)) {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	siteInput = f
}

// OnStatusAction sets the handler for menu bar choices.
func OnStatusAction(f func(action, arg string)) {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	statusAction = f
}

// OnPauseShortcut sets the handler for the pause shortcut.
func OnPauseShortcut(f func()) {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	hotkeyFired = f
}

// uiEvents runs the handlers of menu bar choices and the pause shortcut off the main
// thread (they may show prompts or save files), one at a time in the order they came, so
// the last of two quick flips of a switch is the one that stays.
var uiEvents = make(chan func(), 64)

func init() {
	go func() {
		for f := range uiEvents {
			f()
		}
	}()
}
