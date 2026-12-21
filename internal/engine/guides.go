package engine

import "ucu/internal/platform"

// Guide is an on-demand reference document exposed via MCP resources (resources/list and
// resources/read) and mirrored in run_script's help() so lengthy examples stay out of the
// always-loaded tool catalog.
type Guide struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MIMEType    string `json:"mimeType"`
	Content     string `json:"-"`
}

// Guides lists UCU's on-demand reference guides.
var Guides = []Guide{
	{
		URI:         "ucu://guides/run-script",
		Name:        "run_script Guide and Examples",
		Description: "Complete JavaScript examples, targets, waits, web tab functions, and limits for run_script.",
		MIMEType:    "text/markdown",
		Content: `# run_script Guide

Use ` + "`run_script`" + ` from turn 1 when you have several steps (filling a form, searching, scrolling/filtering a list, copying across apps, toggling settings, verifying the result). It runs JavaScript in one call—inspecting ` + "`elements()`" + `/` + "`rows()`" + `/` + "`tabs()`" + `, acting with readback verification, looping, and returning only what you need. Single tools work better for visual screenshot inspection; if a program stops mid-way, the error lists what already ran and the current window so you can continue from there.

## Desktop Example

` + "```js" + `
const a = app("Stock", "New item"); // app(name, window?); open("Stock") starts it
for (const [name, unit] of [["Jam", "box"], ["Oats", "bag"]]) {
  a.fill({role: "textfield", name: "Item"}, name);
  a.select("Unit", unit);
  a.click("Add");
}
a.waitFor("2 items");
const jams = a.rows().filter(r => /jam/i.test(r.cells[0]));
jams.forEach((r, i) => a.click(r, i ? {modifiers: "` + sk + `"} : {})); // multi-select
a.press("` + sk + `+c"); // or "Tab Tab Return"
return jams.map(r => r.cells);
` + "```" + `

## Web Page Example

` + "```js" + `
const t = tab("sign-up"); // by title/site word, number, or tab() for the active tab; openTab(url) opens a new one
t.fill("Email", "a@b.c");
const row = t.rows().find(r => r.name.includes("Order 12"));
t.click(t.elements({name: "Edit"}).find(e => e.row === row.id));
if (t.click("Delete").dialog) t.accept();
` + "```" + `

## Targets & Rules

- Target forms: ` + "`\"exact name\"`" + `, ` + "`{role, name, value, nth}`" + ` (name/value accept ` + "`/regex/`" + `; ` + "`nth`" + ` is 0-based), an element from ` + "`elements()`" + `/` + "`rows()`" + `/` + "`find()`" + `, or ` + "`[x, y]`" + ` for screenshot-only elements. Elements are safer than coordinates in moving lists.
- Returning the text, rows, or values you need at the end of the same program often saves an extra read call.
- Prefer ` + "`waitFor`" + ` / ` + "`waitGone`" + ` over fixed ` + "`sleepMs(ms)`" + ` (or ` + "`sleep(\"1s\")`" + `) when waiting for UI changes. Action targets fail after ~1 s when a loaded page is idle instead of waiting the full 3 s; use ` + "`waitFor`" + ` or ` + "`timeout`" + ` when expecting something to appear.
- Ambiguous matches stop and list candidates (when several web elements share a name and only one is actionable, click picks that one).
- ` + "`rows()`" + ` omits a left sidebar tree by default; pass ` + "`{role: \"outline\"}`" + ` to read it.
- ` + "`fill`" + `, ` + "`select`" + `, and ` + "`check`" + ` read back to verify.
- Synchronous API (no ` + "`await`" + `). ` + "`store.x`" + ` persists JSON across programs in the same MCP session.
- Limits: 2 minutes, 200 steps. Not available inside scripts: files, network, ` + "`ask_user`" + `, ` + "`batch`" + `.
- Call ` + "`help(\"drag\")`" + `, ` + "`help(\"tab\")`" + `, or ` + "`help()`" + ` inside a script for function signatures.
` + platform.ProgramNote,
	},
	{
		URI:         "ucu://guides/gestures",
		Name:        "Drags, Long Presses, and Hover Guide",
		Description: "Detailed usage of drag, cross-window drags, browser_drag modes, human paths, file transfer tips, and hover.",
		MIMEType:    "text/markdown",
		Content: `# Drags, Long Presses, and Hover

## Desktop drag & long press
- Same-window drag: pass ` + "`from_element`" + `/` + "`from_target`" + `/` + "`from_x,from_y`" + ` and ` + "`to_element`" + `/` + "`to_target`" + `/` + "`to_x,to_y`" + `.
- Cross-window or desktop drag: add ` + "`to_app`" + ` (or ` + "`\"desktop\"`" + ` with ` + "`to_display`" + `) and/or ` + "`to_window`" + `. Cross-window drags use the real pointer after the user pauses, briefly pause before releasing, restore pointer/foreground, and report changes on both sides.
- Background system drag-and-drop often has no effect; if the result reports no change, retrying with ` + "`foreground: true`" + ` uses the real pointer.
- For moving/copying files in ` + platform.FileManager + `, your shell/file tools are usually faster. To send a file into chat or mail apps in the background, copying the file path to the clipboard and pasting with ` + "`" + sk + "+v`" + ` often works (note: replaces clipboard); otherwise use cross-window drag.` + platform.DragFileNote + `
- ` + "`hold`" + `: seconds before moving (default 0.06; list reordering often needs 0.5–1.0).
- ` + "`path: \"human\"`" + ` uses a curved hand-paced trajectory; ` + "`jitter: true`" + ` adds slight tremor while moving/holding.

## Web drag & long press modes (` + "`browser_click`" + ` / ` + "`browser_drag`" + `)
- ` + "`page`" + ` (default): dispatches synthetic events inside the page in the background; canvases, native sliders, and bot checks may ignore untrusted events.
- ` + "`window`" + `: sends real background pointer events to the browser window (temporarily showing the tab in a background window).
- ` + "`foreground`" + `: uses the real pointer once the user pauses.

## Hover
- On macOS, ` + "`hover`" + ` first tries expanding native hover controls via accessibility (` + "`AXShowAlternateUI`" + `) in the background without moving the real pointer.
- When accessibility hover does not apply (web ` + "`:hover`" + `, tooltips, custom views), it waits for the user to pause, briefly brings the app forward with the real pointer, reads the window (including unowned tooltip windows on Windows), and restores the user's app and pointer.
`,
	},
	{
		URI:         "ucu://guides/browser",
		Name:        "Browser Extension & Tabs Guide",
		Description: "Working with user tabs vs agent tabs, multiple browsers/profiles, screenshots, dialogs, and switching to window tools.",
		MIMEType:    "text/markdown",
		Content: `# Browser Tools Guide

- **Continuing the user's page**: Users often open or half-fill a page and ask you to continue. Pass ` + "`tab: \"title or site word\"`" + ` (or ` + "`tab: \"active\"`" + `) directly to ` + "`browser_read`" + `/` + "`browser_find`" + ` to skip listing tabs, or call ` + "`browser_tabs`" + ` (sorted by active tab first, then most recently used) and operate in place on that tab so their inputs stay intact.
- **Opening a new page**: ` + "`browser_open`" + ` opens a background tab in your session's tab group (auto-closed when you disconnect). If the user already has that URL open in a background tab, it returns that tab so you can continue there; pass ` + "`new_tab: true`" + ` to force a fresh tab of your own.
- **Multiple browsers/profiles**: Pass ` + "`browser`" + ` using the name reported by ` + "`browser_tabs`" + ` when more than one browser or profile is connected.
- **Long pages**: Use ` + "`browser_find`" + ` to search the whole page (including embedded frames) by text, ` + "`/regex/`" + `, or role without scrolling. ` + "`browser_read`" + ` reads long pages around the viewport; pass ` + "`full: true`" + ` for the whole page. Searching targets inside ` + "`run_script`" + ` still searches the whole page.
- **Screenshots, real keys & hover**: ` + "`browser_read`" + ` with ` + "`screenshot: true`" + ` (or ` + "`t.screenshot()`" + ` in ` + "`run_script`" + `, up to 4 per run) pictures charts, canvases, and images. ` + "`browser_key`" + ` / ` + "`t.press(key, target?)`" + ` sends real browser keys (shortcuts, Escape, arrows, scrolling) to your tabs in a background window. ` + "`t.hover(target)`" + ` dispatches hover events inside the page (use ` + "`t.window().hover`" + ` for CSS-only ` + "`:hover`" + ` styles).
- **Clicks & overlays**: When several elements share a name and only one is actionable, click chooses that one. Transient loading overlays wait up to 2.5 s; blocking dialogs report right away.
- **Dialogs**: When a click or submit opens alert/confirm/prompt/leave dialogs, the result reports it; answer with ` + "`browser_dialog`" + `.
- **Window fallback**: When page tools cannot reach a canvas, file picker, or blocked embedded frame, ` + "`browser_show`" + ` (or ` + "`t.window()`" + `) brings the tab up in a background browser window so desktop tools can operate it.
- **Tab summary & efficiency**: ` + "`run_script`" + ` prints a summary of your session's tabs at the end (reusing tabs with ` + "`goto`" + ` or closing finished ones keeps things tidy), and returning the text or rows you need at the end of a script saves a follow-up read.
`,
	},
	{
		URI:         "ucu://guides/troubleshooting",
		Name:        "Troubleshooting & Edge Cases",
		Description: "What to try when an app ignores background input, exposes no accessibility elements, or needs user handoff.",
		MIMEType:    "text/markdown",
		Content: `# Troubleshooting & Alternatives

- **Sparse or custom-drawn apps**: When few accessibility elements are listed, use screenshots with pixel coordinates or ` + "`ocr: true`" + `. ` + "`get_app_state`" + ` with ` + "`zoom: [x,y,w,h]`" + ` enlarges small text at full resolution (actions still use normal screenshot coordinates).
- **Large windows**: Use ` + "`get_app_state`" + ` with ` + "`overview: true`" + `, then ` + "`scope: <id>`" + ` to inspect one container, or ` + "`find`" + ` to locate elements directly.
- **Background input ignored**: If a result reports no visible change, try an element's listed ` + "`actions`" + ` (` + "`perform_action`" + `), a menu command (` + "`invoke_menu`" + `), or retry with ` + "`foreground: true`" + ` (waits for the user to pause, acts with real input, and restores the user's app and pointer).
- **Passwords, 2FA, CAPTCHAs, payments**: Hand these to the user with ` + "`ask_user`" + `. Each call waits up to 4 minutes while keeping the panel open up to 10 minutes; call again with the same app and message to keep waiting.
- **Screenshots**: Screenshots default to ` + "`\"auto\"`" + ` (lossless PNG for small UI captures, JPEG for large photographic images); pass ` + "`screenshot_format: \"png\"`" + ` or ` + "`\"jpeg\"`" + ` to override, while local OCR always uses lossless PNG.
`,
	},
}

// GuideByURI returns the guide for a resource URI.
func GuideByURI(uri string) (Guide, bool) {
	for _, g := range Guides {
		if g.URI == uri {
			return g, true
		}
	}
	return Guide{}, false
}
