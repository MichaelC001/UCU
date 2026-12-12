package engine

import (
	"encoding/json"
	"fmt"
	"strconv"

	"ucu/internal/platform"
)

// sk is the modifier of shortcuts in key combinations: cmd on macOS, ctrl on Windows.
const sk = platform.ShortcutKey

// ToolSpec is a tool as advertised over MCP, and how the engine runs its calls.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"` // MCP hints, e.g. readOnlyHint

	run     func(*Engine, string, json.RawMessage) Result
	admitBy admission // how the user's controls let a call through
	waits   bool      // waits (for the user, a condition, other steps) without taking the app's turn
	record  bool      // saved while recording: the tools that change something in an app
	aims    bool      // element, or x and y, name what the call acts on; replay aims at it anew
	// writes is the argument holding the text the call writes into the app. What goes into
	// a password field is not recorded, and replay hands that step to the user.
	writes string
}

// admission is how the user's controls (pausing, the locked screen, approvals) let a
// tool's calls through.
type admission int

const (
	byApp          admission = iota // the running app the arguments name ("desktop": the screen); none named, pausing and the locked screen only
	byScreen                        // the whole screen
	byAppToOpen                     // the app named, running or not
	byAppOrBrowser                  // the app named, else the browser that opens the address
	byAppOrTitles                   // the app named, else the titles of every app's windows
	bySelf                          // the tool applies them itself: a batch to each step, a browser tool to each site
)

// readOnly marks tools that only look: clients may run them without asking.
var readOnly = map[string]any{"readOnlyHint": true, "openWorldHint": false}

func bind[T any](f func(*Engine, string, T) Result) func(*Engine, string, json.RawMessage) Result {
	return func(e *Engine, session string, raw json.RawMessage) Result {
		var a T
		if err := json.Unmarshal(raw, &a); err != nil {
			return errorResult("invalid arguments: %v", err)
		}
		return f(e, session, a)
	}
}

// flexInt accepts 12 or "12"; 0 means unset (no element has id 0), as do null and "".
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	if s := string(b); s == "null" || s == `""` {
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		n = json.Number(s)
	}
	v, err := strconv.Atoi(string(n))
	if err != nil {
		return fmt.Errorf("element must be an id number, got %s", b)
	}
	*f = flexInt(v)
	return nil
}

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any {
	if desc == "" {
		return map[string]any{"type": typ}
	}
	return map[string]any{"type": typ, "description": desc}
}

func with(props map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range props {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

var (
	pApp        = prop("string", "App name, "+platform.AppID+" or pid.")
	pAppOrDesk  = prop("string", "App name, "+platform.AppID+" or pid; \"desktop\" for get_desktop_state ids.")
	pWindow     = prop("string", "Window id or title (default: the front one).")
	pElement    = prop("integer", "Element id from a state.")
	pX          = prop("number", "Screenshot pixel x.")
	pY          = prop("number", "Screenshot pixel y.")
	pShot       = prop("boolean", "Include the screenshot (default true).")
	pShotAct    = prop("boolean", "Include the screenshot (default: only when the elements show no change).")
	pFocus      = prop("boolean", "Allow taking keyboard focus (menus, desktop items).")
	pFore       = prop("boolean", "Last resort: real input with the app briefly in front.")
	pTarget     = prop("string", "Element label or text, instead of element.")
	pRole       = prop("string", "Element kind as in states: button, textfield, link…")
	base        = map[string]any{"app": pApp, "window": pWindow, "screenshot": pShot}
	acting      = with(base, map[string]any{"screenshot": pShotAct})         // tools that change something
	focusing    = with(acting, map[string]any{"allow_focus_change": pFocus}) // and may open a menu or switch apps
	pTab        = prop("integer", "Tab number from browser_tabs or browser_open.")
	pWebURL     = prop("string", "Full http or https address.")
	pWebElement = prop("integer", "Element number, the one in brackets in the page text.")
	pWebMode    = map[string]any{"type": "string", "enum": []string{"page", "window", "foreground"}, "description": "page (default): events made in the page, the tab may stay in the background; pages that check for real input ignore them. " +
		"window: real events sent to the browser window from the background; the tab is shown for the moment, the user's pointer is untouched. " +
		"foreground: the real pointer; waits for the user to pause and brings the browser forward for the moment."}
	pointed = with(acting, map[string]any{"element": pElement, "x": pX, "y": pY, "target": pTarget, "role": pRole, "foreground": pFore})
)

// Tools is the tool catalog in display order.
var Tools = []ToolSpec{
	{
		Name: "get_app_state",
		Description: "Screenshot plus accessibility elements of an app window, read in the background. " +
			"Call this first: the other tools take its element ids and screenshot-pixel x,y; ids stay valid while the element exists. " +
			"Open context menus are listed too. For huge windows use overview, then scope for one container. OCR text is added when the tree is sparse.",
		InputSchema: schema([]string{"app"}, with(base, map[string]any{
			"scope":    prop("integer", "Element id: list only that element's subtree."),
			"overview": prop("boolean", "Shallow listing; containers show how many elements they hold."),
			"ocr":      prop("boolean", "Force (true) or skip (false) text recognition; default runs it when the tree is sparse."),
			"annotate": prop("boolean", "Draw each actionable element's box and id on the screenshot."),
			"zoom": with(prop("array", "[x, y, width, height] in screenshot pixels: that region at full resolution, to read small text. Actions still use the normal screenshot's coordinates."),
				map[string]any{"items": prop("number", ""), "minItems": 4, "maxItems": 4}),
		})),
		Annotations: readOnly,
		run:         bind((*Engine).getAppState),
	},
	{
		Name: "find",
		Description: "Find elements by text (label or value, case-insensitive) and/or role without reading the whole window: returns their ids and positions. " +
			"Falls back to text recognition on the screenshot when no element matches.",
		InputSchema: schema([]string{"app"}, map[string]any{
			"app": pApp, "window": pWindow, "text": prop("string", "Text to look for."), "role": pRole,
			"limit": prop("integer", "Most matches to list, default 10."), "ocr": prop("boolean", "Set false to skip text recognition."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).find),
	},
	{
		Name: "wait_for",
		Description: "Wait until an element with this text and/or role appears (or, with gone, disappears), up to timeout seconds. " +
			"Use it after an action that loads or animates, instead of polling.",
		InputSchema: schema([]string{"app"}, map[string]any{
			"app": pApp, "window": pWindow, "text": prop("string", "Text to wait for."), "role": pRole,
			"gone":       prop("boolean", "Wait for it to disappear instead."),
			"timeout":    prop("number", "Seconds, default 10, at most 60."),
			"ocr":        prop("boolean", "Also look for the text on the screenshot (slower)."),
			"screenshot": prop("boolean", "Return the full state when the condition holds (default false: just the match)."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).waitFor),
		waits:       true,
	},
	{
		Name: "batch",
		Description: "Run several tool calls in one go, e.g. click, type_text, press_key, wait_for. Steps run in order and stop at the first failure; " +
			"each returns a one-line summary and the last returns its full result. Ids from a state stay valid across steps.",
		InputSchema: schema([]string{"steps"}, map[string]any{
			"steps": map[string]any{"type": "array", "description": "Up to 20 steps.", "items": map[string]any{
				"type": "object", "required": []string{"tool"},
				"properties": map[string]any{"tool": prop("string", "Tool name."), "args": map[string]any{"type": "object", "description": "That tool's arguments."}},
			}},
		}),
		run:     bind((*Engine).batch),
		admitBy: bySelf,
		waits:   true,
	},
	{
		Name: "click",
		Description: "Click an element by id, by its text (target), or at screenshot pixel x,y, in the background: the app is not activated and the user's pointer and keyboard are untouched. " +
			"Clicking a text field focuses it. Returns the new state.",
		InputSchema: schema([]string{"app"}, with(pointed, map[string]any{
			"app": pAppOrDesk, "allow_focus_change": pFocus,
			"button":    map[string]any{"type": "string", "enum": []string{"left", "right"}, "description": "Default left."},
			"count":     prop("integer", "2 double click, 3 triple click (selects a line or paragraph)."),
			"hold":      prop("number", "Seconds to keep the button down: a long press (press-and-hold menus, buttons that repeat). Always a pointer press, never an accessibility action."),
			"jitter":    prop("boolean", "With hold and foreground: a hand's very slight tremor while holding. Default off."),
			"modifiers": prop("string", "Keys held during the click: \""+sk+"\" adds an item to what is selected in a list, or takes it out, so several can be selected in the background."),
		})),
		run:    bind((*Engine).click),
		record: true,
		aims:   true,
	},
	{
		Name:        "type_text",
		Description: "Type text into an element (it is focused first) or, without one, the app's focused element. \\n presses Return, which sends the message in many chat boxes; shift+Return (press_key) usually breaks the line there.",
		InputSchema: schema([]string{"app", "text"}, with(acting, map[string]any{"element": pElement, "target": pTarget, "text": prop("string", "Text to type."), "foreground": pFore})),
		run:         bind((*Engine).typeText),
		record:      true,
		aims:        true,
		writes:      "text",
	},
	{
		Name:        "press_key",
		Description: "Press keys in the app: \"Return\", \"Escape\", \"" + sk + "+a\", \"shift+tab\", \"" + sk + "+=\", or a space-separated sequence like \"" + sk + "+a Delete\".",
		InputSchema: schema([]string{"app", "key"}, with(acting, map[string]any{"key": prop("string", "Key or key combination."), "foreground": pFore})),
		run:         bind((*Engine).pressKey),
		record:      true,
	},
	{
		Name:        "scroll",
		Description: "Scroll at an element or screenshot pixel x,y (default: window center), including nested scroll areas in web pages.",
		InputSchema: schema([]string{"app", "direction"}, with(pointed, map[string]any{
			"direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}},
			"amount":    prop("number", "Pages to scroll, default 1."),
		})),
		run:    bind((*Engine).scroll),
		record: true,
		aims:   true,
	},
	{
		Name: "hover",
		Description: "Rest the real pointer on an element or screenshot pixel x,y and return the window as it looks then (tooltips, hover menus, :hover styles). " +
			"Not possible in the background: this waits for the user to pause, brings the app forward for a moment, then puts the user's app and pointer back. " +
			"Use it only when the hover effect itself matters.",
		InputSchema: schema([]string{"app"}, with(base, map[string]any{
			"element": pElement, "x": pX, "y": pY, "target": pTarget, "role": pRole,
			"seconds": prop("number", "Seconds the pointer rests first (default 0.6, at most 5)."),
		})),
		run:  bind((*Engine).hover),
		aims: true,
	},
	{
		Name: "drag",
		Description: "Press at an element or screenshot pixel point, move to another and release, in the background: sliders, selecting text, moving things within a window, drawing. " +
			"An app's own tracking takes background events; a system drag and drop mostly does not (moving files in " + platform.FileManager + ", dragging selected text): " +
			"when the Result shows no change, retry with foreground=true, which waits for the user to pause and uses the real pointer. " +
			"Both ends are in the same window: dragging into another app or window is not supported. For web pages use browser_drag.",
		InputSchema: schema([]string{"app"}, with(acting, map[string]any{
			"from_element": pElement, "from_x": pX, "from_y": pY,
			"to_element": pElement, "to_x": pX, "to_y": pY,
			"hold":       prop("number", "Seconds the button stays down before moving (default 0.06). Long-press drags, such as reordering in some lists, need 0.5 to 1."),
			"path":       map[string]any{"type": "string", "enum": []string{"straight", "human"}, "description": "straight (default): a quick straight line. human: a curve at a hand's pace that slows down at the end, for pages and apps that check how the pointer moves."},
			"jitter":     prop("boolean", "A hand's slight tremor along the way and while holding. Default off."),
			"modifiers":  prop("string", "Keys held during the drag, e.g. \""+platform.AltKey+"\" or \""+sk+"+shift\"."),
			"foreground": pFore,
		})),
		run:    bind((*Engine).drag),
		record: true,
	},
	{
		Name:        "set_value",
		Description: "Write an element's accessibility value directly (sliders, steppers, native text fields), choose an option of a page's drop-down list by its name, or fill in a page's date or time field. For " + platform.TypedInto + " prefer type_text.",
		InputSchema: schema([]string{"app", "value"}, with(acting, map[string]any{"element": pElement, "target": pTarget, "value": prop("string", "New value; a date or time as 2027-01-16, 09:30, 2027-01-16T09:30 or 2027-01."), "foreground": pFore})),
		run:         bind((*Engine).setValue),
		record:      true,
		aims:        true,
		writes:      "value",
	},
	{
		Name:        "perform_action",
		Description: "Run an accessibility action listed on an element (actions=… in the state), e.g. Increment, Decrement, ShowMenu, Pick, Open.",
		InputSchema: schema([]string{"app", "action"}, with(focusing, map[string]any{"app": pAppOrDesk, "element": pElement, "target": pTarget, "action": prop("string", "Action name.")})),
		run:         bind((*Engine).performAction),
		record:      true,
		aims:        true,
	},
	{
		Name:        "invoke_menu",
		Description: "Choose a menu bar command by path, e.g. \"File > Save\". Works with the app in the background: commands on the current document or selection (Bold, Select All) act on the window given, or the app's front one.",
		InputSchema: schema([]string{"app", "path"}, with(focusing, map[string]any{"path": prop("string", "Menu titles joined by >."), "foreground": pFore})),
		run:         bind((*Engine).invokeMenu),
		record:      true,
	},
	{
		Name:        "list_menus",
		Description: "List an app's menu bar without opening anything: the menus, or with path the items of one menu with their shortcuts. Use with invoke_menu.",
		InputSchema: schema([]string{"app"}, map[string]any{"app": pApp, "path": prop("string", "Menu to list, e.g. \"File\" or \"Format > Font\".")}),
		Annotations: readOnly,
		run:         bind((*Engine).listMenus),
	},
	{
		Name:        "manage_window",
		Description: "Minimize, unminimize, move, resize, raise or close a window, without bringing the app forward. raise puts it before its app's other windows; with allow_focus_change=true before everything, to stay, for the user to see. x, y, width, height are in screen points.",
		InputSchema: schema([]string{"app", "action"}, with(focusing, map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"minimize", "unminimize", "move", "resize", "raise", "close"}},
			"x":      prop("number", "New left edge (move)."), "y": prop("number", "New top edge (move)."),
			"width": prop("number", "New width (resize)."), "height": prop("number", "New height (resize)."),
		})),
		run:    bind((*Engine).manageWindow),
		record: true,
	},
	{
		Name:        "open_url",
		Description: "Open a web page. With app set to a running browser, its front tab navigates in the background. new_tab, or a browser that is not running, briefly brings the browser forward; this waits for the user to pause and then puts their app back.",
		InputSchema: schema([]string{"url"}, with(acting, map[string]any{
			"url":     prop("string", "Address to open; a scheme is added when missing."),
			"new_tab": prop("boolean", "Open a new tab instead of reusing the front tab."),
		})),
		run:     bind((*Engine).openURL),
		admitBy: byAppOrBrowser,
		record:  true,
	},
	{
		Name: "browser_tabs",
		Description: "List Chrome tabs through the UCU extension: only tabs on sites the user approved for this client. " +
			"Pass site to ask for one more site's tabs, or active for the tab the user is looking at (the user is asked once per site). " +
			"For web pages prefer the browser_ tools over get_app_state: they read the page itself, per tab, in the background.",
		InputSchema: schema(nil, map[string]any{
			"site":   prop("string", "Host to ask for, e.g. github.com."),
			"active": prop("boolean", "Ask for the tab the user is looking at."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).webTabs),
		admitBy:     bySelf,
	},
	{
		Name: "browser_open",
		Description: "Open an address in a new background tab, in your tab group, and return the page. The user is asked the first time a client uses a site. " +
			"Tabs you open close when you disconnect, unless the user drags them out of your group.",
		InputSchema: schema([]string{"url"}, map[string]any{"url": pWebURL}),
		run:         bind((*Engine).webOpen),
		admitBy:     bySelf,
	},
	{
		Name: "browser_read",
		Description: "Read a tab's page as text: body text, and each actionable element as `[number] role \"name\" = value`. " +
			"Numbers stay the same while the element exists. What a password field holds is never returned.",
		InputSchema: schema([]string{"tab_id"}, map[string]any{
			"tab_id":    pTab,
			"max_chars": prop("integer", "Longest page text to return (default 12000)."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).webRead),
		admitBy:     bySelf,
	},
	{
		Name:        "browser_click",
		Description: "Click an element of a page by its number. Returns what changed on the page, and the tabs the click opened (in the background, in your tab group).",
		InputSchema: schema([]string{"tab_id", "element"}, map[string]any{
			"tab_id": pTab, "element": pWebElement,
			"hold":   prop("number", "Seconds to keep the button down: a long press."),
			"jitter": prop("boolean", "With hold: a hand's very slight tremor while holding. Default off."),
			"mode":   pWebMode,
		}),
		run:     bind((*Engine).webClick),
		admitBy: bySelf,
	},
	{
		Name: "browser_drag",
		Description: "Drag an element of a page (a slider's handle, a card, a list item) onto another element or by dx, dy CSS pixels, then return what changed. " +
			"By default the page gets pointer, mouse and, for draggable elements, drag and drop events made in it, with the tab in the background. " +
			"Some pages accept only real input (canvases, slider puzzles, checks that the input is real): when the page does not react, retry with mode=window, then mode=foreground.",
		InputSchema: schema([]string{"tab_id", "element"}, map[string]any{
			"tab_id": pTab, "element": pWebElement,
			"to_element": prop("integer", "Element number to drop on."),
			"dx":         prop("number", "CSS pixels to move right (negative: left), from to_element's middle or, without it, from where the drag starts."),
			"dy":         prop("number", "CSS pixels to move down (negative: up)."),
			"hold":       prop("number", "Seconds the button stays down before moving (default 0.06)."),
			"path":       map[string]any{"type": "string", "enum": []string{"straight", "human"}, "description": "straight (default), or human: a curve at a hand's pace that slows down at the end, for pages that check how the pointer moves."},
			"jitter":     prop("boolean", "A hand's slight tremor along the way and while holding. Default off."),
			"mode":       pWebMode,
		}),
		run:     bind((*Engine).webDrag),
		admitBy: bySelf,
	},
	{
		Name:        "browser_type",
		Description: "Replace the text of a field, or pick a popup's option by its text. Returns what changed on the page.",
		InputSchema: schema([]string{"tab_id", "element", "text"}, map[string]any{
			"tab_id": pTab, "element": pWebElement,
			"text":   prop("string", "The new text; for a popup, the option's text."),
			"submit": prop("boolean", "Press Return afterwards."),
		}),
		run:     bind((*Engine).webType),
		admitBy: bySelf,
		writes:  "text",
	},
	{
		Name:        "browser_scroll",
		Description: "Scroll a page by screens. Returns what changed on the page.",
		InputSchema: schema([]string{"tab_id"}, map[string]any{
			"tab_id":    pTab,
			"direction": map[string]any{"type": "string", "enum": []string{"up", "down"}},
			"pages":     prop("number", "Screens to scroll (default 1)."),
		}),
		run:     bind((*Engine).webScroll),
		admitBy: bySelf,
	},
	{
		Name:        "browser_navigate",
		Description: "Send a tab to another address and return the page.",
		InputSchema: schema([]string{"tab_id", "url"}, map[string]any{"tab_id": pTab, "url": pWebURL}),
		run:         bind((*Engine).webNavigate),
		admitBy:     bySelf,
	},
	{
		Name:        "browser_close",
		Description: "Close a tab.",
		InputSchema: schema([]string{"tab_id"}, map[string]any{"tab_id": pTab}),
		run:         bind((*Engine).webClose),
		admitBy:     bySelf,
	},
	{
		Name:        "ask_user",
		Description: "Hand a step to the user and wait until they finish (up to 10 minutes): passwords, two-factor codes, CAPTCHAs, payments, anything they should do themselves. The message shows in a panel that does not take their focus. Returns the app's state afterwards.",
		InputSchema: schema([]string{"message"}, map[string]any{
			"message": prop("string", "What the user should do, in their language."),
			"app":     pApp, "window": pWindow, "screenshot": pShot,
		}),
		run:    bind((*Engine).askUser),
		waits:  true,
		record: true,
	},
	{
		Name:        "open_app",
		Description: "Start an app (name, " + platform.AppID + ", or path) without bringing it forward, then return its state." + platform.OpensToo,
		InputSchema: schema([]string{"app"}, map[string]any{"app": prop("string", "App name, "+platform.AppID+", or path.")}),
		run:         bind((*Engine).openApp),
		admitBy:     byAppToOpen,
		record:      true,
	},
	{
		Name:        "get_desktop_state",
		Description: platform.DesktopTool,
		InputSchema: schema(nil, map[string]any{
			"display":    prop("integer", "Display index, 0 is the main display (listed in the result)."),
			"screenshot": pShot,
		}),
		Annotations: readOnly,
		run:         bind(func(e *Engine, _ string, a desktopArgs) Result { return e.getDesktopState(a) }),
		admitBy:     byScreen,
	},
	{
		Name:        "list_apps",
		Description: "Running apps with their " + platform.AppID + "s, pids and how many windows each has open; marks the app the user is working in. Asks the user for nothing: enough to tell which apps are open and count their windows.",
		InputSchema: schema(nil, map[string]any{}),
		Annotations: readOnly,
		run:         bind(func(e *Engine, _ string, _ struct{}) Result { return e.listApps() }),
	},
	{
		Name: "list_windows",
		Description: "Window ids and titles. To learn which windows are open, leave app out: one call gives the titles for every app, and the user is asked at most once. " +
			"Do not go through the apps one by one, which asks the user for each. With app: that app's windows, with sizes too, front to back.",
		InputSchema: schema(nil, map[string]any{"app": prop("string", "App name, "+platform.AppID+" or pid; leave out for every app.")}),
		Annotations: readOnly,
		run:         bind(func(e *Engine, _ string, a appArgs) Result { return e.listWindows(a) }),
		admitBy:     byAppOrTitles,
	},
}

// toolsByName is filled in init: Tools holds batch, which runs its steps through Call,
// which looks them up here.
var toolsByName map[string]ToolSpec

func init() {
	toolsByName = make(map[string]ToolSpec, len(Tools))
	for _, t := range Tools {
		toolsByName[t.Name] = t
	}
}
