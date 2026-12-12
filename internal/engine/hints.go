package engine

import (
	"slices"
	"strings"

	"ucu/internal/platform"
)

// Usage notes for kinds of apps, shown once per session the first time an agent reads
// the app: what works best there, learned from testing (docs/apps.md).
var (
	browserIDs = []string{"com.google.chrome", "com.microsoft.edgemac", "com.brave.browser", "company.thebrowser.browser",
		"com.vivaldi.vivaldi", "org.chromium.chromium", "com.apple.safari", "org.mozilla.firefox"}
	appHints = map[string]string{
		"com.apple.finder":            "Finder: for file work, prefer your own file tools; use Finder to show things to the user.",
		"com.apple.terminal":          "Terminal: run commands in your own shell instead of typing into the user's terminal.",
		"com.googlecode.iterm2":       "iTerm: run commands in your own shell instead of typing into the user's terminal.",
		"com.apple.textedit":          "TextEdit: typing, shortcuts and Format menu items (Bold, fonts) work in the background, on the window given.",
		"com.apple.notes":             "Notes: typing works in the background; formatting commands need foreground=true while the app is not in front.",
		"com.apple.systempreferences": "System Settings: open a pane directly with open_url and an x-apple.systempreferences: address.",
	}

	quietHint = "This app watches for automation, so UCU reads it only from screenshots and text recognition: " +
		"there are no element ids. Click with x,y, use find for text, type with type_text and press_key. " +
		platform.QuietLimits + " are not available here."
	browserHint = "Browser: navigate with open_url (the front tab changes in the background; new_tab briefly takes focus). " +
		"Web fields take type_text; rich editors (contenteditable) too, in the background; type_text says so if one needs foreground=true. " +
		"On checkout and payment pages the user is asked before the first action, unless they turned confirmations off; " +
		"once they allow it, the page is open to you for 10 minutes."
	// What its hidden field says, "The editor is not accessible at this time. To enable screen
	// reader optimized mode, use Shift+Alt+F1", would change the user's setting.
	codeEditorIDs  = []string{"com.microsoft.vscode", "com.todesktop.230313mzl4w4u92"}
	codeEditorHint = "Code editor: what a file holds is not among the elements, whatever its text field says; leave its screen reader mode alone. " +
		"Read and change files with your own file tools; to see what the editor or its terminal shows, use the screenshot or ocr:true. "
	electronHint = "Electron app: its editors are web views: click the editor first, then type_text; " +
		"shortcuts and press_key reach it for 30 s after a click. Menu items that act on a document " +
		"(Save, Close) are disabled while it is in the background; quitting from the menu needs foreground=true."
)

// hintFor returns the usage note for an app, or "".
func hintFor(a platform.App) string {
	id := strings.ToLower(a.BundleID)
	if platform.Quiet(a.PID) {
		return quietHint
	}
	if h, ok := appHints[id]; ok {
		return h
	}
	for _, b := range browserIDs {
		if strings.HasPrefix(id, b) {
			return browserHint
		}
	}
	if slices.Contains(codeEditorIDs, id) {
		return codeEditorHint + electronHint
	}
	if platform.SelfActivates(a.Path) { // Chromium inside: Electron and other Chromium shells
		return electronHint
	}
	return ""
}

// hintOnce returns an app's note the first time a session reads it.
func (e *Engine) hintOnce(session string, a platform.App) string {
	h := hintFor(a)
	if h == "" {
		return ""
	}
	if _, seen := e.hinted.LoadOrStore(session+"|"+appKey(a), true); seen {
		return ""
	}
	return h
}
