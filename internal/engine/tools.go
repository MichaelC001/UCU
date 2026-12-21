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
	byApp          admission = iota // the running app the arguments name; none named, pausing and the locked screen only
	byAppOrDesktop                  // the app named, or "desktop" for an item of the screen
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
			return errorResult(invalidArguments+"%v", err)
		}
		return f(e, session, a)
	}
}

const invalidArguments = "invalid arguments: "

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

// flexTab accepts a tab keyword string ("orders", "active") or a numeric tab id (12 or "12").
type flexTab string

func (f *flexTab) UnmarshalJSON(b []byte) error {
	if s := string(b); s == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*f = flexTab(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexTab(n.String())
		return nil
	}
	return fmt.Errorf("tab must be a title/URL keyword or tab id number, got %s", b)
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
	pApp        = prop("string", "Name, "+platform.AppID+", or pid.")
	pAppOrDesk  = prop("string", "App or \"desktop\".")
	pWindow     = prop("string", "")
	pElement    = prop("integer", "")
	pX          = prop("number", "")
	pY          = prop("number", "")
	pShot       = prop("boolean", "")
	pShotAct    = prop("boolean", "Default: on no change.")
	pFocus      = prop("boolean", "")
	pFore       = prop("boolean", "Real input in front.")
	pTarget     = prop("string", "Element text.")
	pRole       = prop("string", "")
	base        = map[string]any{"app": pApp, "window": pWindow, "screenshot": pShot}
	acting      = with(base, map[string]any{"screenshot": pShotAct})         // tools that change something
	focusing    = with(acting, map[string]any{"allow_focus_change": pFocus}) // and may open a menu or switch apps
	pTab        = prop("integer", "")
	pTabName    = prop("string", "Title/URL word or active.")
	pWebURL     = prop("string", "http/https URL.")
	pWebElement = prop("integer", "")
	pWebMode    = map[string]any{"type": "string", "enum": []string{"page", "window", "foreground"}}
	pointed     = with(acting, map[string]any{"element": pElement, "x": pX, "y": pY, "target": pTarget, "role": pRole, "foreground": pFore})
)

// Tools is the tool catalog in display order.
var Tools = []ToolSpec{
	{
		Name:        scriptTool,
		Description: programDescription,
		InputSchema: schema([]string{"code"}, map[string]any{"code": prop("string", "JavaScript source (or String(() => { ... })).")}),
		run:         bind((*Engine).runScript),
		admitBy:     bySelf,
		waits:       true,
	},
	{
		Name: "get_app_state",
		Description: "Read a window's screenshot and elements (ids, coordinates). " +
			"Use overview/scope for large windows; for multi-step app tasks, run_script can inspect and act from turn 1.",
		InputSchema: schema([]string{"app"}, with(base, map[string]any{
			"scope":              prop("integer", "Subtree element id."),
			"overview":           prop("boolean", "Shallow listing."),
			"ocr":                prop("boolean", "Force/skip OCR."),
			"annotate":           prop("boolean", "Draw boxes/ids."),
			"screenshot_format":  map[string]any{"type": "string", "enum": []string{"png", "jpeg", "auto"}},
			"screenshot_quality": prop("integer", ""),
			"zoom": with(prop("array", "[x,y,w,h] full-res crop."),
				map[string]any{"items": prop("number", ""), "minItems": 4, "maxItems": 4}),
		})),
		Annotations: readOnly,
		run:         bind((*Engine).getAppState),
	},
	{
		Name:        "find",
		Description: "Find elements by text and/or role without reading the full window; falls back to OCR text.",
		InputSchema: schema([]string{"app"}, map[string]any{
			"app": pApp, "window": pWindow, "text": prop("string", "Text to match."), "role": pRole,
			"limit": prop("integer", "Default 10."), "ocr": prop("boolean", "false skips OCR."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).find),
	},
	{
		Name:        "wait_for",
		Description: "Wait for an element matching text and/or role to appear (or disappear with gone).",
		InputSchema: schema([]string{"app"}, map[string]any{
			"app": pApp, "window": pWindow, "text": prop("string", "Text to wait for."), "role": pRole,
			"gone":       prop("boolean", "Wait until gone."),
			"timeout":    prop("number", "Seconds (default 10, max 60)."),
			"ocr":        prop("boolean", "Also check OCR text."),
			"screenshot": prop("boolean", "Return full state when matched."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).waitFor),
		waits:       true,
	},
	{
		Name:        "batch",
		Description: "Run up to 20 tool calls in order, stopping on first failure; returns step summaries and final state. Prefer run_script for loops or waits.",
		InputSchema: schema([]string{"steps"}, map[string]any{
			"steps": map[string]any{"type": "array", "description": "Up to 20 steps.", "items": map[string]any{
				"type": "object", "required": []string{"tool"},
				"properties": map[string]any{"tool": prop("string", ""), "args": map[string]any{"type": "object"}},
			}},
		}),
		run:     bind((*Engine).batch),
		admitBy: bySelf,
		waits:   true,
	},
	{
		Name:        "click",
		Description: "Click an element by id, target text, or screenshot pixel x,y in the background. Returns what changed.",
		InputSchema: schema([]string{"app"}, with(pointed, map[string]any{
			"app": pAppOrDesk, "allow_focus_change": pFocus,
			"button":    map[string]any{"type": "string", "enum": []string{"left", "right"}, "description": "Default left."},
			"count":     prop("integer", "2 double, 3 triple click."),
			"hold":      prop("number", "Long-press seconds."),
			"jitter":    prop("boolean", "Slight hand tremor with hold."),
			"modifiers": prop("string", "Held keys, e.g. \""+sk+"\" or \"shift\"."),
		})),
		run:     bind((*Engine).click),
		admitBy: byAppOrDesktop,
		record:  true,
		aims:    true,
	},
	{
		Name:        "type_text",
		Description: "Type text into an element (focuses it first) or the focused element. \\n usually presses Return (use press_key shift+Return for a newline in chat boxes).",
		InputSchema: schema([]string{"app", "text"}, with(acting, map[string]any{"element": pElement, "target": pTarget, "text": prop("string", "Text to type."), "foreground": pFore})),
		run:         bind((*Engine).typeText),
		record:      true,
		aims:        true,
		writes:      "text",
	},
	{
		Name:        "press_key",
		Description: "Press a key, shortcut, or space-separated sequence, e.g. \"Return\", \"" + sk + "+a Delete\", \"shift+tab\".",
		InputSchema: schema([]string{"app", "key"}, with(acting, map[string]any{"key": prop("string", "Keys."), "foreground": pFore})),
		run:         bind((*Engine).pressKey),
		writes:      "key",
		record:      true,
	},
	{
		Name:        "scroll",
		Description: "Scroll at an element, pixel x,y, or window center.",
		InputSchema: schema([]string{"app", "direction"}, with(pointed, map[string]any{
			"direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}},
			"amount":    prop("number", "Pages, default 1."),
		})),
		run:    bind((*Engine).scroll),
		record: true,
		aims:   true,
	},
	{
		Name:        "hover",
		Description: "Reveal hover UI or tooltips at an element or x,y. Tries background accessibility first when supported; else uses the real pointer once the user pauses.",
		InputSchema: schema([]string{"app"}, with(base, map[string]any{
			"element": pElement, "x": pX, "y": pY, "target": pTarget, "role": pRole,
			"seconds": prop("number", "Dwell seconds, default 0.6, max 5."),
		})),
		run:  bind((*Engine).hover),
		aims: true,
	},
	{
		Name:        "drag",
		Description: "Drag between elements or points, or across windows/desktop (to_app/to_window, real pointer). Retry with foreground=true if ignored. Guide: ucu://guides/gestures.",
		InputSchema: schema([]string{"app"}, with(acting, map[string]any{
			"from_element": pElement, "from_target": pTarget, "from_x": pX, "from_y": pY,
			"to_app":     prop("string", "Dest app or \"desktop\"."),
			"to_window":  pWindow,
			"to_display": prop("integer", "Display index."),
			"to_element": pElement, "to_target": pTarget, "to_x": pX, "to_y": pY,
			"hold":       prop("number", "Hold seconds before moving."),
			"path":       map[string]any{"type": "string", "enum": []string{"straight", "human"}},
			"jitter":     prop("boolean", "Hand tremor."),
			"modifiers":  prop("string", "Held keys."),
			"foreground": pFore,
		})),
		run:     bind((*Engine).drag),
		admitBy: bySelf,
		record:  true,
	},
	{
		Name:        "set_value",
		Description: "Replace a control's value (text fields, sliders, steppers, drop-downs, web dates/times). Prefer type_text for " + platform.TypedInto + " when appending or if ignored.",
		InputSchema: schema([]string{"app", "value"}, with(acting, map[string]any{"element": pElement, "target": pTarget, "value": prop("string", "New value, option name, or date/time."), "foreground": pFore})),
		run:         bind((*Engine).setValue),
		record:      true,
		aims:        true,
		writes:      "value",
	},
	{
		Name:        "perform_action",
		Description: "Run an element's listed accessibility action (actions=…), e.g. Increment, ShowMenu, ShowAlternateUI, Open.",
		InputSchema: schema([]string{"app", "action"}, with(focusing, map[string]any{"app": pAppOrDesk, "element": pElement, "target": pTarget, "action": prop("string", "Action name.")})),
		run:         bind((*Engine).performAction),
		admitBy:     byAppOrDesktop,
		record:      true,
		aims:        true,
	},
	{
		Name:        "invoke_menu",
		Description: "Invoke a menu bar command by \">\" path, e.g. \"File > Save\", in the background.",
		InputSchema: schema([]string{"app", "path"}, with(focusing, map[string]any{"path": prop("string", "Menu path joined by >."), "foreground": pFore})),
		run:         bind((*Engine).invokeMenu),
		record:      true,
	},
	{
		Name:        "list_menus",
		Description: "List an app's menu bar titles or a menu's items and shortcuts without opening menus.",
		InputSchema: schema([]string{"app"}, map[string]any{"app": pApp, "path": prop("string", "Menu path, e.g. \"File\".")}),
		Annotations: readOnly,
		run:         bind((*Engine).listMenus),
	},
	{
		Name:        "manage_window",
		Description: "Minimize, unminimize, move, resize, raise or close a window (screen " + platform.ScreenUnit + "; raise + allow_focus_change brings before all apps).",
		InputSchema: schema([]string{"app", "action"}, with(focusing, map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"minimize", "unminimize", "move", "resize", "raise", "close"}},
			"x":      prop("number", ""), "y": prop("number", ""),
			"width": prop("number", ""), "height": prop("number", ""),
		})),
		run:    bind((*Engine).manageWindow),
		record: true,
	},
	{
		Name:        "open_url",
		Description: "Open a URL or app link. Uses the browser extension when connected, or navigates the specified browser/app; file: URLs require naming a browser in app.",
		InputSchema: schema([]string{"url"}, with(acting, map[string]any{
			"url":     prop("string", "Address."),
			"new_tab": prop("boolean", "Open a new tab."),
		})),
		run:     bind((*Engine).openURL),
		admitBy: byAppOrBrowser,
		record:  true,
	},
	{
		Name:        "browser_tabs",
		Description: "List open tabs (active first, then recent). Pass site or active to request approval; run_script has tabs() and tab(\"word\") directly.",
		InputSchema: schema(nil, map[string]any{
			"site":   prop("string", "Host to request."),
			"active": prop("boolean", "Request active tab."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).webTabs),
		admitBy:     bySelf,
	},
	{
		Name:        "browser_open",
		Description: "Open a URL in your background tab group (or reuse the user's non-active tab; new_tab=true opens a fresh one). Agent tabs close on disconnect.",
		InputSchema: schema([]string{"url"}, map[string]any{
			"url":     pWebURL,
			"new_tab": prop("boolean", "Force fresh agent tab."),
			"browser": prop("string", "Browser/profile name."),
		}),
		run:     bind((*Engine).webOpen),
		admitBy: bySelf,
	},
	{
		Name:        "browser_read",
		Description: "Read a tab as text (`[id] role \"name\" = value`). Pass tab_id or tab (title/URL word or \"active\"). Long pages read around viewport; use browser_find to search.",
		InputSchema: schema(nil, map[string]any{
			"tab_id":     pTab,
			"tab":        pTabName,
			"max_chars":  prop("integer", "Default 12000."),
			"full":       prop("boolean", "Whole long page."),
			"screenshot": prop("boolean", "Include page screenshot."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).webRead),
		admitBy:     bySelf,
	},
	{
		Name:        "browser_find",
		Description: "Search a tab's whole page (and embedded frames) by text, /regex/, or role; returns matching lines with element ids and context.",
		InputSchema: schema(nil, map[string]any{
			"tab_id": pTab,
			"tab":    pTabName,
			"text":   prop("string", "Text or /regex/."),
			"role":   pRole,
			"limit":  prop("integer", "Default 15."),
		}),
		Annotations: readOnly,
		run:         bind((*Engine).webFind),
		admitBy:     bySelf,
	},
	{
		Name:        "browser_click",
		Description: "Click a page element; returns changes, opened tabs, or dialogs. Reports overlays unless force=true.",
		InputSchema: schema([]string{"element"}, map[string]any{
			"tab_id": pTab, "tab": pTabName, "element": pWebElement,
			"hold":   prop("number", "Long-press seconds."),
			"jitter": prop("boolean", "Hand tremor."),
			"mode":   pWebMode,
			"force":  prop("boolean", "Click through overlay."),
		}),
		run:     bind((*Engine).webClick),
		admitBy: bySelf,
	},
	{
		Name:        "browser_drag",
		Description: "Drag a page element onto another or by dx,dy CSS pixels. Retry with mode=window or mode=foreground if ignored.",
		InputSchema: schema([]string{"element"}, map[string]any{
			"tab_id": pTab, "tab": pTabName, "element": pWebElement,
			"to_element": prop("integer", "Drop element id."),
			"dx":         prop("number", "CSS px right."),
			"dy":         prop("number", "CSS px down."),
			"hold":       prop("number", "Hold seconds."),
			"path":       map[string]any{"type": "string", "enum": []string{"straight", "human"}},
			"jitter":     prop("boolean", "Hand tremor."),
			"mode":       pWebMode,
		}),
		run:     bind((*Engine).webDrag),
		admitBy: bySelf,
	},
	{
		Name:        "browser_type",
		Description: "Replace a page field's text or pick a select option by text; reads back to verify.",
		InputSchema: schema([]string{"element", "text"}, map[string]any{
			"tab_id": pTab, "tab": pTabName, "element": pWebElement,
			"text":   prop("string", "Text or option name."),
			"submit": prop("boolean", "Press Return afterwards."),
		}),
		run:     bind((*Engine).webType),
		admitBy: bySelf,
		writes:  "text",
	},
	{
		Name:        "browser_scroll",
		Description: "Scroll a page or scrollable region. For collecting or filtering a whole scrolling list, one run_script loop (t.rows() + t.scroll) is much faster.",
		InputSchema: schema(nil, map[string]any{
			"tab_id":    pTab,
			"tab":       pTabName,
			"element":   prop("integer", "Scrollable region element id."),
			"direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}},
			"pages":     prop("number", "Default 1."),
		}),
		run:     bind((*Engine).webScroll),
		admitBy: bySelf,
	},
	{
		Name:        "browser_navigate",
		Description: "Navigate a tab to a URL and return its page.",
		InputSchema: schema([]string{"url"}, map[string]any{"tab_id": pTab, "tab": pTabName, "url": pWebURL}),
		run:         bind((*Engine).webNavigate),
		admitBy:     bySelf,
	},
	{
		Name:        "browser_dialog",
		Description: "Inspect or answer an open page dialog (alert, confirm, prompt, beforeunload).",
		InputSchema: schema(nil, map[string]any{
			"tab_id": pTab,
			"tab":    pTabName,
			"action": map[string]any{"type": "string", "enum": []string{"accept", "dismiss"}},
			"text":   prop("string", "Prompt input."),
		}),
		run:     bind((*Engine).webDialog),
		admitBy: bySelf,
	},
	{
		Name:        "browser_key",
		Description: "Send real browser keys (shortcuts, Escape, arrows, scrolling) to an agent tab in its background window.",
		InputSchema: schema([]string{"key"}, map[string]any{
			"tab_id":  pTab,
			"tab":     pTabName,
			"key":     prop("string", "Key, combo, or space-separated sequence."),
			"element": prop("integer", "Element to focus first."),
		}),
		run:     bind((*Engine).webKey),
		admitBy: bySelf,
	},
	{
		Name:        "browser_show",
		Description: "Show a tab in a background browser window so desktop tools can handle canvases, file panels, or blocked frames.",
		InputSchema: schema(nil, map[string]any{"tab_id": pTab, "tab": pTabName}),
		run:         bind((*Engine).webShow),
		admitBy:     bySelf,
	},
	{
		Name:        "browser_close",
		Description: "Close a browser tab.",
		InputSchema: schema(nil, map[string]any{"tab_id": pTab, "tab": pTabName}),
		run:         bind((*Engine).webClose),
		admitBy:     bySelf,
	},
	{
		Name:        "ask_user",
		Description: "Hand a step to the user (passwords, 2FA, CAPTCHAs, payments); waits up to 4 min (panel stays 10 min; call again to keep waiting).",
		InputSchema: schema([]string{"message"}, map[string]any{
			"message": prop("string", "Message in user's language."),
			"app":     pApp, "window": pWindow, "screenshot": pShot,
		}),
		run:    bind((*Engine).askUser),
		waits:  true,
		record: true,
	},
	{
		Name:        "open_app",
		Description: "Start an app in the background and return its window state." + platform.OpensToo,
		InputSchema: schema([]string{"app"}, map[string]any{"app": prop("string", "Name, "+platform.AppID+" or path.")}),
		run:         bind((*Engine).openApp),
		admitBy:     byAppToOpen,
		record:      true,
	},
	{
		Name:        "get_desktop_state",
		Description: platform.DesktopTool,
		InputSchema: schema(nil, map[string]any{
			"display":            prop("integer", "Display index, default 0."),
			"screenshot":         pShot,
			"screenshot_format":  map[string]any{"type": "string", "enum": []string{"png", "jpeg", "auto"}},
			"screenshot_quality": prop("integer", ""),
		}),
		Annotations: readOnly,
		run:         bind(func(e *Engine, _ string, a desktopArgs) Result { return e.getDesktopState(a) }),
		admitBy:     byScreen,
	},
	{
		Name:        "list_apps",
		Description: "List running apps with ids, pids, and open window counts (marks user's frontmost app). Asks no approval.",
		InputSchema: schema(nil, map[string]any{}),
		Annotations: readOnly,
		run:         bind(func(e *Engine, _ string, _ struct{}) Result { return e.listApps() }),
	},
	{
		Name:        "list_windows",
		Description: "List one app's windows (ids, titles, sizes). Without app, asks approval to list all apps' window titles; check browser_tabs first for web pages.",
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
