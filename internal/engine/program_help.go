package engine

import (
	"sort"
	"strings"

	"ucu/internal/platform"
)

// programDescription is always loaded in tools/list, so it stays concise; full examples
// live in the MCP resource ucu://guides/run-script and help().
const programDescription = `Finish multi-step tasks (forms, search, scrolling/filtering lists, cross-app) in ONE call from turn 1—no prior read or follow-up verify turn needed. Inspect elements()/rows()/tabs(), act with fill/select/check/click (each reads back and stops on mismatch before submit), loop/filter in JS, and return only the answer. Combine read, fill, submit, and confirmation in one script; single tools fit visual screenshots. Errors list what ran and the current window.
Apps: const a=app("Name",window?) or open("Name"); elements rows exists find waitFor waitGone click type press fill select check scroll drag hover action menu manage windows window ocr screenshot.
Pages: const t=tab("words"|id?) or openTab(url); same plus read({full}) goto close accept dismiss dialog window.
Patterns:
- Form: const a=app("App"); a.fill(/Age|年龄/i,"9"); a.select(/Camp/i,"Forest"); a.click(/Submit|提交/i); return a.find(/status|已收到/i);
- Search: const t=tab("url-or-title"); t.click(/Library/); t.fill({role:"textfield"},q,{submit:true}); return t.read();
- Scroll+copy: const t=tab("Orders"),m=new Map(); do{for(const r of t.rows())if(!r.header)m.set(r.id+":"+r.name,r.name)}while(t.scroll("down",10).moved); const out=[...m.values()].join("\n"); app("Notes").fill({role:"textarea"},out); return out;
Globals: app open tab openTab tabs apps sleepMs(ms) assert print store tool help. Targets: "exact", /regex/, {role,name,value,nth}, element, [x,y]. Sync (no await); 2 min / 200 steps. Guides: help("examples"), help("tab"), ucu://guides/run-script.` + platform.ProgramNote

// programHelps is what help() prints, by function.
var programHelps = map[string]string{
	"app":        `app(name, window?) -> handle of a running app; window is an id or title, default the front one.`,
	"open":       `open(name) -> handle; starts the app in the background, or shows a window of it.` + map[bool]string{true: " Also takes a file or folder path."}[platform.OpensPaths],
	"apps":       `apps() -> text: the running apps.`,
	"window":     `a.window(idOrTitle) -> handle of another window of the app, e.g. one a click opened: const r = a.click("New"); const w = a.window(r.opened[0]).`,
	"windows":    `a.windows() -> [{id, title, x, y, w, h, onscreen}], front to back, in screen ` + platform.ScreenUnit + `.`,
	"elements":   `a.elements(target?) -> every element (that fits) now, in order: [{id, role, name, value, checked, selected, focused, enabled, x, y, w, h, depth, menu, cells, actions}]. x, y is the middle in screenshot pixels, to compare places; to act on one, pass the element. value is text as get_app_state lists it: "on", "off" or "mixed" for check boxes, radio buttons and switches, whose checked is true or false, and undefined for "mixed" or an unknown state. Filter it in the program. A field without a name: take it by nth, or by its place beside its caption: const c = a.find("Email"); const f = a.elements({role: "textfield"}).find(e => Math.abs(e.y - c.y) < 10).`,
	"rows":       `a.rows(table?) -> the rows of the window's tables and lists, or of the one named: [{id, cells: ["Jam", "36"], selected, x, y}]; pass one as a target. Without a table, the rows of a sidebar (a tree left of a wider list) are left out: a.rows({role: "outline"}) has them.`,
	"exists":     `a.exists(target) -> true or false, now.`,
	"find":       `a.find(target, {timeout: 3000}) -> the one element that fits, waiting for it; an error when there is none or more than one.`,
	"waitFor":    `a.waitFor(target, {timeout: 5000}) -> the element, once it is there (at most 60000 ms); null when several fit.`,
	"waitGone":   `a.waitGone(target, {timeout: 5000}) waits until it has disappeared.`,
	"click":      `a.click(target, {button: "right", count: 2, modifiers: "` + sk + `", hold: seconds, foreground, allow_focus_change}) -> {changed, opened, text}. changed false: nothing visibly happened. Options are those of the click tool; a click that opens a menu needs allow_focus_change: true, then click the item: a.click({role: "menuitem", name: "Copy"}, {allow_focus_change: true}).`,
	"type":       `a.type(text, target?, {foreground}) types at the caret of the target or of the focused element; \n usually presses Return (with foreground: true on Mac while an input method is enabled, text is pasted instead). The target is an element, not a point: with only a picture to go by, a.click([x, y]) first, then a.type(text). To replace what a field holds use fill.`,
	"press":      `a.press("` + sk + `+s") presses keys; several: a.press("Tab Tab Return").`,
	"fill":       `a.fill(target, value, {foreground}) has a field hold exactly this, replacing what it held, and reads it back; also sliders, steppers, dates and drop-down lists. An error when it reads back differently. For a field that rewrites its text, or to add to it, use type.`,
	"select":     `a.select(target, option) chooses an option of a drop-down list by its name and reads it back; an unknown option is an error that lists them.`,
	"check":      `a.check(target, on = true) has a check box or switch on or off, whatever it was.`,
	"scroll":     `a.scroll("down", pages = 1, target?) ; also up, left, right.`,
	"drag":       `a.drag(from, to, {to_app, to_window, hold, path, modifiers, foreground}); without to_app/to_window both are in the same window; with them it drags into that window (or "desktop") with the real pointer.`,
	"hover":      `a.hover(target, {seconds}) rests the real pointer there: takes the user's pointer for a moment.`,
	"action":     `a.action(target, "Increment") runs one of the element's actions.`,
	"menu":       `a.menu("File > Save As…") chooses from the menu bar. tool("list_menus", {app: "X", path: "File"}).text lists a menu.`,
	"manage":     `a.manage("minimize" | "unminimize" | "raise" | "close", …) or ("move", {x, y}), ("resize", {width, height}), in screen ` + platform.ScreenUnit + `.`,
	"ocr":        `a.ocr() -> the text in the window's picture: [{text, x, y, w, h}], for apps without elements: const t = a.ocr().find(t => t.text.includes("Send")); a.click([t.x, t.y]).`,
	"screenshot": `a.screenshot() sends you the window's picture with the result (at most 4); the program cannot look at it.`,
	"tab": `tab(number | "words" | nothing) -> a browser tab that is open: by its number, by words of its title, site or address (the last used of several), or the one the user is looking at. It has elements rows exists find waitFor waitGone click fill select check scroll drag press hover screenshot as an app has (waitFor and waitGone wait up to 10 s, as a page may be loading; action targets fail after ~1 s when a loaded page is idle, so pass waitFor or timeout when expecting something to appear), and:
  t.read() -> its text, as browser_read; t.goto(url); t.close(); t.id
  t.press(key, target?) sends real keys to the tab in its own background window without disturbing the user.
  t.screenshot() attaches the page's screenshot to the result (at most 4); the program itself cannot inspect it.
  t.hover(target) dispatches pointer hover events to the page; for CSS-only :hover styles use t.window().hover.
  t.fill(target, text, {submit: true}) presses Return after; t.click(target, {hold: seconds, force: true}). When several elements share a name and only one is actionable, click picks it; transient loading masks wait up to 2.5 s while dialogs report at once.
  t.scroll("down", pages = 1, region?) -> {moved, up, down, left, right}: which way there is more. A region is {role: "scrollarea", nth} or something in it.
  t.drag(from, to), or t.drag(from, [dx, dy]) by so many pixels.
  elements() tell the row they are in: const r = t.rows().find(r => r.name.includes("Jam")); t.click(t.elements({name: "Edit"}).find(e => e.row === r.id)). A row's name is its cells joined with " · ".
  What opens a dialog of the page returns it: if (t.click("Delete").dialog) t.accept(); or t.accept("text") for a prompt, t.dismiss(); t.dialog() looks for one.
  t.window() shows the tab in its window and gives the app handle of that window, with type, ocr, [x, y] and the rest, for what a page function cannot do; the window turns back when the program has ended.
Embedded pages are part of the page. A click returns {text, opened: [tab numbers], dialog}. Return read text or rows at the end of the program to avoid another round-trip.`,
	"openTab": `openTab(url, {browser}?) -> a new background tab with the address, see tab. With several browsers connected it is the one the user used last, or the one named as in tabs(). A page that is open already, such as one the user filled in, is tab("words").`,
	"tabs":    `tabs() -> the open tabs, the last used first: [{id, title, site, url, used: minutes ago, looking, mine, browser}]; browser when several are connected.`,
	"sleepMs": `sleepMs(ms) waits that many milliseconds (or sleep("500ms") / sleep("1.5s")). Where something should appear or disappear, waitFor and waitGone are quicker and more reliable than a fixed wait.`,
	"assert":  `assert(condition, "message") stops the program when the condition does not hold.`,
	"print":   `print(...values) adds to what you get back; also console.log. Returned and printed text is cut at 8000 characters each.`,
	"store":   `store is an object your next program of this connection finds again: store.rows = rows. At most 1 MB of JSON; texts and numbers, not elements. Programs of the command line (ucu script) keep nothing.`,
	"tool":    `tool(name, args) -> {text, changed, opened} calls another tool of UCU with its own arguments, e.g. tool("get_desktop_state", {screenshot: false}).text.`,
}

func programHelp(about string) string {
	key := strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(about), "()"), "a.")
	if key == "sleep" {
		key = "sleepMs"
	}
	if key == "examples" || key == "guide" || key == "guides" {
		if g, ok := GuideByURI("ucu://guides/run-script"); ok {
			return g.Content
		}
	}
	if h, ok := programHelps[key]; ok {
		return h
	}
	names := make([]string, 0, len(programHelps))
	for n := range programHelps {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(programHelps[n] + "\n")
	}
	return b.String()
}
