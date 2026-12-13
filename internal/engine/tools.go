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
	pApp        = prop("string", "Name, "+platform.AppID+" or pid.")
	pAppOrDesk  = prop("string", "Name, "+platform.AppID+" or pid; \"desktop\" for get_desktop_state ids.")
	pWindow     = prop("string", "Id or title; default the front one.")
	pElement    = prop("integer", "Element id.")
	pX          = prop("number", "")
	pY          = prop("number", "")
	pShot       = prop("boolean", "Default true.")
	pShotAct    = prop("boolean", "Default: only when the elements show no change.")
	pFocus      = prop("boolean", "For what takes the keyboard: menus, desktop items.")
	pFore       = prop("boolean", "Last resort: the app comes in front for the moment.")
	pTarget     = prop("string", "The element's text, instead of its id.")
	pRole       = prop("string", "Kind as in states, e.g. button.")
	base        = map[string]any{"app": pApp, "window": pWindow, "screenshot": pShot}
	acting      = with(base, map[string]any{"screenshot": pShotAct})         // tools that change something
	focusing    = with(acting, map[string]any{"allow_focus_change": pFocus}) // and may open a menu or switch apps
	pTab        = prop("integer", "Tab number.")
	pWebURL     = prop("string", "Full http or https address.")
	pWebElement = prop("integer", "Number in brackets in the page text.")
	pWebMode    = map[string]any{"type": "string", "enum": []string{"page", "window", "foreground"}, "description": "page (default): events made in the page; pages that check for real input ignore them. " +
		"window: real events sent to the browser window from the background, with the tab shown for the moment. " +
		"foreground: the real pointer, with the browser in front for the moment, once the user pauses."}
	pointed = with(acting, map[string]any{"element": pElement, "x": pX, "y": pY, "target": pTarget, "role": pRole, "foreground": pFore})
)

// Tools is the tool catalog in display order.
var Tools = []ToolSpec{
	{
		Name: "get_app_state",
		Description: "Screenshot and accessibility elements of an app window. Start with it: the other tools take its element ids and screenshot-pixel x,y; ids stay valid while the element exists. " +
			"Not needed after an action, whose result lists all that changed and any window it opened. " +
			"For huge windows use overview, then scope. Text recognition is added when there are few elements.",
		InputSchema: schema([]string{"app"}, with(base, map[string]any{
			"scope":    prop("integer", "Element id: list only what is in it."),
			"overview": prop("boolean", "Shallow listing; containers tell how many elements they hold."),
			"ocr":      prop("boolean", "Force or skip text recognition."),
			"annotate": prop("boolean", "Draw the elements' boxes and ids on the screenshot."),
			"zoom": with(prop("array", "[x, y, width, height] in screenshot pixels: that region at full resolution, to read small text. Actions keep the normal coordinates."),
				map[string]any{"items": prop("number", ""), "minItems": 4, "maxItems": 4}),
		})),
		Annotations: readOnly,
		run:         bind((*Engine).getAppState),
	},
	{
		Name: "find",
		Description: "Find elements by text (label or value) and/or role without reading the whole window: their ids and positions. " +
			"Looks in the screenshot's text when no element matches.",
		InputSchema: schema([]string{"app"}, map[string]any{
			"app": pApp, "window": pWindow, "text": prop("string", "Text to look for."), "role": pRole,
			"limit": prop("integer", "Default 10."), "ocr": prop("boolean", "false: no text recognition."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).find),
	},
	{
		Name:        "wait_for",
		Description: "Wait until an element with this text and/or role appears or, with gone, disappears: after an action that loads or animates, instead of polling.",
		InputSchema: schema([]string{"app"}, map[string]any{
			"app": pApp, "window": pWindow, "text": prop("string", "Text to wait for."), "role": pRole,
			"gone":       prop("boolean", "Wait for it to disappear."),
			"timeout":    prop("number", "Seconds, default 10, at most 60."),
			"ocr":        prop("boolean", "Also look in the screenshot's text (slower)."),
			"screenshot": prop("boolean", "Return the full state then; default: just the match."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).waitFor),
		waits:       true,
	},
	{
		Name: "batch",
		Description: "Run several tool calls in one go, e.g. fill in a form. Steps run in order and stop at the first failure. Each gives a one-line summary, " +
			"and the last its full result, which lists what all of them changed: end with the last action, not with get_app_state.",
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
		Name:        "click",
		Description: "Click an element by id, by its text (target), or at screenshot pixel x,y, in the background. A text field gets the focus. Returns what changed.",
		InputSchema: schema([]string{"app"}, with(pointed, map[string]any{
			"app": pAppOrDesk, "allow_focus_change": pFocus,
			"button":    map[string]any{"type": "string", "enum": []string{"left", "right"}, "description": "Default left."},
			"count":     prop("integer", "2 double click, 3 triple click."),
			"hold":      prop("number", "Seconds to keep the button down: a long press."),
			"jitter":    prop("boolean", "With hold and foreground: a hand's slight tremor."),
			"modifiers": prop("string", "Keys held, e.g. \""+sk+"\" (adds an item to the selection of a list, or takes it out) or \"shift\" (selects up to it)."),
		})),
		run:    bind((*Engine).click),
		record: true,
		aims:   true,
	},
	{
		Name:        "type_text",
		Description: "Type text at the cursor of an element (it gets the focus first) or, without one, of the app's focused element. \\n presses Return, which sends the message in many chat boxes; shift+Return (press_key) usually breaks the line there.",
		InputSchema: schema([]string{"app", "text"}, with(acting, map[string]any{"element": pElement, "target": pTarget, "text": prop("string", "Text to type."), "foreground": pFore})),
		run:         bind((*Engine).typeText),
		record:      true,
		aims:        true,
		writes:      "text",
	},
	{
		Name:        "press_key",
		Description: "Press keys in the app: \"Return\", \"Escape\", \"" + sk + "+a\", \"shift+tab\", \"" + sk + "+=\", or a space-separated sequence like \"" + sk + "+a Delete\".",
		InputSchema: schema([]string{"app", "key"}, with(acting, map[string]any{"key": prop("string", "Keys."), "foreground": pFore})),
		run:         bind((*Engine).pressKey),
		record:      true,
	},
	{
		Name:        "scroll",
		Description: "Scroll at an element or screenshot pixel x,y; default: the window's center.",
		InputSchema: schema([]string{"app", "direction"}, with(pointed, map[string]any{
			"direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}},
			"amount":    prop("number", "Pages, default 1."),
		})),
		run:    bind((*Engine).scroll),
		record: true,
		aims:   true,
	},
	{
		Name: "hover",
		Description: "Rest the real pointer on an element or screenshot pixel x,y and return the window as it looks then (tooltips, hover menus). " +
			"Only when the hover effect itself matters: it waits for the user to pause and has the app in front for the moment.",
		InputSchema: schema([]string{"app"}, with(base, map[string]any{
			"element": pElement, "x": pX, "y": pY, "target": pTarget, "role": pRole,
			"seconds": prop("number", "Seconds it rests first, default 0.6, at most 5."),
		})),
		run:  bind((*Engine).hover),
		aims: true,
	},
	{
		Name: "drag",
		Description: "Press at an element or screenshot pixel point, move to another in the same window and release: sliders, selecting text, moving things, drawing. " +
			"A system drag and drop mostly takes nothing from the background (files in " + platform.FileManager + ", selected text): " +
			"when the Result shows no change, retry with foreground=true. For web pages use browser_drag.",
		InputSchema: schema([]string{"app"}, with(acting, map[string]any{
			"from_element": pElement, "from_x": pX, "from_y": pY,
			"to_element": pElement, "to_x": pX, "to_y": pY,
			"hold":       prop("number", "Seconds the button stays down before moving, default 0.06. Reordering in some lists needs 0.5 to 1."),
			"path":       map[string]any{"type": "string", "enum": []string{"straight", "human"}, "description": "human: a curve at a hand's pace, for apps that check how the pointer moves. Default straight."},
			"jitter":     prop("boolean", "A hand's slight tremor along the way and while holding. Default off."),
			"modifiers":  prop("string", "Keys held, e.g. \""+platform.AltKey+"\" or \""+sk+"+shift\"."),
			"foreground": pFore,
		})),
		run:    bind((*Engine).drag),
		record: true,
	},
	{
		Name:        "set_value",
		Description: "Replace an element's value (sliders, steppers, text fields), choose an option of a drop-down list by its name in one step, or fill in a page's date or time field. To type into " + platform.TypedInto + " prefer type_text.",
		InputSchema: schema([]string{"app", "value"}, with(acting, map[string]any{"element": pElement, "target": pTarget, "value": prop("string", "A date or time as 2027-01-16, 09:30, 2027-01-16T09:30 or 2027-01."), "foreground": pFore})),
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
		Description: "Choose a menu bar command by path, e.g. \"File > Save\", in the background. Commands on a document or selection (Bold, Select All) act on the window given, or the app's front one.",
		InputSchema: schema([]string{"app", "path"}, with(focusing, map[string]any{"path": prop("string", "Menu titles joined by >."), "foreground": pFore})),
		run:         bind((*Engine).invokeMenu),
		record:      true,
	},
	{
		Name:        "list_menus",
		Description: "List an app's menus or, with path, the items of one with their shortcuts, for invoke_menu. Opens nothing.",
		InputSchema: schema([]string{"app"}, map[string]any{"app": pApp, "path": prop("string", "Menu to list, e.g. \"File\" or \"Format > Font\".")}),
		Annotations: readOnly,
		run:         bind((*Engine).listMenus),
	},
	{
		Name:        "manage_window",
		Description: "Minimize, unminimize, move, resize, raise or close a window in the background. raise puts it before its app's other windows; with allow_focus_change=true before everything, to stay, for the user to see. Sizes are in screen points.",
		InputSchema: schema([]string{"app", "action"}, with(focusing, map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"minimize", "unminimize", "move", "resize", "raise", "close"}},
			"x":      prop("number", "Left edge (move)."), "y": prop("number", "Top edge (move)."),
			"width": prop("number", "For resize."), "height": prop("number", "For resize."),
		})),
		run:    bind((*Engine).manageWindow),
		record: true,
	},
	{
		Name:        "open_url",
		Description: "Open a web page. With app set to a running browser, its front tab goes there in the background. new_tab, or a browser that is not running, comes forward for a moment once the user pauses.",
		InputSchema: schema([]string{"url"}, with(acting, map[string]any{
			"url":     prop("string", "Address."),
			"new_tab": prop("boolean", "Open a new tab."),
		})),
		run:     bind((*Engine).openURL),
		admitBy: byAppOrBrowser,
		record:  true,
	},
	{
		Name: "browser_tabs",
		Description: "List Chrome tabs through the UCU extension, on sites the user approved for this client. " +
			"Pass site for one more site's tabs, or active for the tab the user is looking at; the user is asked once per site. " +
			"For web pages prefer the browser_ tools over get_app_state.",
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
		Description: "Open an address in a new background tab and return the page. The user is asked the first time a client uses a site. " +
			"The tab closes when you disconnect.",
		InputSchema: schema([]string{"url"}, map[string]any{"url": pWebURL}),
		run:         bind((*Engine).webOpen),
		admitBy:     bySelf,
	},
	{
		Name: "browser_read",
		Description: "Read a tab's page as text, with each actionable element as `[number] role \"name\" = value`. " +
			"Numbers stay the same while the element exists.",
		InputSchema: schema([]string{"tab_id"}, map[string]any{
			"tab_id":    pTab,
			"max_chars": prop("integer", "Default 12000."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).webRead),
		admitBy:     bySelf,
	},
	{
		Name:        "browser_click",
		Description: "Click an element of a page. Returns what changed, and the tabs the click opened in the background.",
		InputSchema: schema([]string{"tab_id", "element"}, map[string]any{
			"tab_id": pTab, "element": pWebElement,
			"hold":   prop("number", "Seconds to keep the button down: a long press."),
			"jitter": prop("boolean", "With hold: a hand's slight tremor."),
			"mode":   pWebMode,
		}),
		run:     bind((*Engine).webClick),
		admitBy: bySelf,
	},
	{
		Name: "browser_drag",
		Description: "Drag an element of a page (a slider's handle, a card, a list item) onto another element or by dx, dy CSS pixels, then return what changed. " +
			"Some pages accept only real input (canvases, slider puzzles): when the page does not react, retry with mode=window, then mode=foreground.",
		InputSchema: schema([]string{"tab_id", "element"}, map[string]any{
			"tab_id": pTab, "element": pWebElement,
			"to_element": prop("integer", "Number of the element to drop on."),
			"dx":         prop("number", "CSS pixels to the right, from to_element's middle or, without it, from the start."),
			"dy":         prop("number", "CSS pixels down."),
			"hold":       prop("number", "Seconds the button stays down before moving, default 0.06."),
			"path":       map[string]any{"type": "string", "enum": []string{"straight", "human"}, "description": "human: a curve at a hand's pace, for pages that check how the pointer moves. Default straight."},
			"jitter":     prop("boolean", "A hand's slight tremor along the way and while holding. Default off."),
			"mode":       pWebMode,
		}),
		run:     bind((*Engine).webDrag),
		admitBy: bySelf,
	},
	{
		Name:        "browser_type",
		Description: "Replace the text of a field, or pick a popup's option by its text. Returns what changed.",
		InputSchema: schema([]string{"tab_id", "element", "text"}, map[string]any{
			"tab_id": pTab, "element": pWebElement,
			"text":   prop("string", "New text, or the option's."),
			"submit": prop("boolean", "Press Return afterwards."),
		}),
		run:     bind((*Engine).webType),
		admitBy: bySelf,
		writes:  "text",
	},
	{
		Name:        "browser_scroll",
		Description: "Scroll a page by screens. Returns what changed.",
		InputSchema: schema([]string{"tab_id"}, map[string]any{
			"tab_id":    pTab,
			"direction": map[string]any{"type": "string", "enum": []string{"up", "down"}},
			"pages":     prop("number", "Default 1."),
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
		Description: "Hand a step to the user and wait until they finish, up to 10 minutes: passwords, two-factor codes, CAPTCHAs, payments, anything they should do themselves. Returns the app's state afterwards.",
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
		InputSchema: schema([]string{"app"}, map[string]any{"app": prop("string", "Name, "+platform.AppID+" or path.")}),
		run:         bind((*Engine).openApp),
		admitBy:     byAppToOpen,
		record:      true,
	},
	{
		Name:        "get_desktop_state",
		Description: platform.DesktopTool,
		InputSchema: schema(nil, map[string]any{
			"display":    prop("integer", "Display index; 0 is the main one."),
			"screenshot": pShot,
		}),
		Annotations: readOnly,
		run:         bind(func(e *Engine, _ string, a desktopArgs) Result { return e.getDesktopState(a) }),
		admitBy:     byScreen,
	},
	{
		Name:        "list_apps",
		Description: "Running apps with their " + platform.AppID + "s, pids and how many windows each has open; marks the app the user is working in. Asks the user for nothing.",
		InputSchema: schema(nil, map[string]any{}),
		Annotations: readOnly,
		run:         bind(func(e *Engine, _ string, _ struct{}) Result { return e.listApps() }),
	},
	{
		Name: "list_windows",
		Description: "Window ids and titles. Leave app out to learn what is open: one call gives the titles for every app and asks the user at most once, where going app by app asks for each. " +
			"With app: its windows with sizes, front to back.",
		InputSchema: schema(nil, map[string]any{"app": prop("string", "Name, "+platform.AppID+" or pid.")}),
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
