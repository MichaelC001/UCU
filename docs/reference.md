# Reference

English | [简体中文](reference.zh-CN.md)

- [Connecting agents](#connecting-agents)
- [The command line](#the-command-line)
- [Tools](#tools)
- [Settings](#settings)
- [Updates](#updates)
- [Browser extension](#browser-extension)
- [Known limitations](#known-limitations)

## Connecting agents

The UCU window connects Claude Code, Codex, Antigravity and Pi in one click. To do it by hand, use the lines below; they assume the `ucu` link from [The command line](#the-command-line), or write the full path `/Applications/UCU.app/Contents/MacOS/ucu` instead of `ucu`.

**Claude Code**

```bash
claude mcp add -s user ucu -- ucu mcp
```

**Codex** (`~/.codex/config.toml`)

```toml
[mcp_servers.ucu]
command = "ucu"
args = ["mcp"]
```

Connecting through the UCU window sets Codex to allow UCU tools by default in new conversations. This also applies to an existing connection made through UCU. Your own tool approval settings are respected. UCU still asks when it needs permission to operate an app or website. For a manual connection, you can add this line under `[mcp_servers.ucu]`:

```toml
default_tools_approval_mode = "approve"
```

With the Codex desktop app installed, Codex prefers its own computer use to UCU. To have it use UCU, set this entry to `false` in its settings, without deleting the section, and open the app again:

```toml
[plugins."computer-use@openai-bundled"]
enabled = false
```

**Antigravity**

Click "Connect" in the UCU window, or write to `~/.gemini/config/mcp_config.json`, which its app, editor and command line share:

```json
{
  "mcpServers": {
    "ucu": { "command": "ucu", "args": ["mcp"], "timeoutSeconds": 660 }
  }
}
```

`timeoutSeconds` has to outlast the 10 minutes of a step handed to the user; Antigravity waits only 3 minutes by default.

**pi**

Click "Connect" in the UCU window, or write to `~/.pi/agent/mcp.json`:

```json
{
  "mcpServers": {
    "ucu": { "command": "ucu", "args": ["mcp"], "exposure": "deferred", "timeout": 660 }
  }
}
```

`deferred` loads the tool definitions only when needed. `timeout` has to outlast the 10 minutes of a step handed to the user; pi waits only 60 seconds by default.

**Other MCP clients:** the command is `ucu` with the argument `mcp`, over stdio.

## The command line

The `ucu` program is inside UCU.app. To type `ucu` in a terminal, link it once (connecting agents from the UCU window does not need this):

```bash
mkdir -p ~/.local/bin && ln -sf /Applications/UCU.app/Contents/MacOS/ucu ~/.local/bin/ucu
```

| Command | What it does |
|---|---|
| `ucu mcp` | Serves MCP over stdio, for agents |
| `ucu call <tool> ['<json>']` | Runs one tool; screenshots are saved as PNG files |
| `ucu tools [--json]` | Lists the tools |
| `ucu open` | Shows the UCU window: permissions, settings, connecting agents |
| `ucu doctor` | Checks Accessibility, Screen Recording and Input Monitoring |
| `ucu setup` | Asks macOS for the permissions that are missing |
| `ucu pause` / `ucu resume` | Pauses or resumes every agent |
| `ucu extension` | Prepares the Chrome extension's files and shows how to load them |
| `ucu stop` | Stops the shared daemon |
| `ucu version` | Shows the version |

### Logs, recordings and replay

- `ucu log [-n N] [-f]`: every call agents made (time, client, tool, target, result, duration). Typed text and written values are logged by length only, and URLs lose their query strings.
- `ucu record start [name]` / `ucu record stop`: records every action on an app in between (reading tools are not recorded, nor are the `browser_` tools, whose tab and element numbers would not hold on replay), with a description of the target element and a screenshot after each action, in `recordings/` in the data folder. Recordings keep the typed text, except what goes into password fields.
- `ucu replay <name> [--from N] [--dry-run]`: runs a recording again. Element numbers change across restarts, so the replay finds elements again by role and label, falling back to their old place in the window; password fields are handed to you. A replay goes through app approval and the confirmation before risky actions like any other call.

## Tools

| Tool | What it does |
|---|---|
| `get_app_state` | A window's screenshot and interface elements (number, role, label, value, center), including an open context menu; `overview` summarizes, `scope` expands one container; text recognition is added when there are too few elements; `annotate` draws element boxes and numbers on the screenshot; `zoom` returns part of the screenshot at full resolution to read small text |
| `find` | Finds elements by text and role, returning only the matching numbers and positions; with no matching element, recognizes text in the screenshot |
| `wait_for` | Waits up to 60 seconds for an element to appear (or disappear), instead of reading the window again and again |
| `batch` | Runs several tools in one call, stopping at the first failure; only the last step's screenshot is returned, with everything that changed since the first step |
| `get_desktop_state` | A whole display's screenshot, plus the menu bar status items, Dock items and the front app's menu titles |
| `click` | Clicks an element, an element's text (`target`) or a screenshot coordinate; right, double and triple clicks; clicking a text field focuses it; `hold` keeps the button down for a long press |
| `type_text` | Types text |
| `press_key` | A key, a shortcut or a sequence of keys |
| `scroll` | Scrolls at an element or a coordinate, including scroll areas inside web pages |
| `drag` | Drags from an element or coordinate to another: sliders, selecting text, moving things within a window, drawing. `hold` waits before moving, `path:"human"` moves along a curve at a hand's pace, `jitter` adds a slight tremor, `modifiers` holds keys such as Option |
| `hover` | Rests the real pointer on an element or coordinate and returns the window at that moment: tooltips, hover menus, `:hover` styles. It brings the app forward and moves your mouse briefly, then puts both back |
| `set_value` | Writes an element's value directly; chooses an option of a drop-down list by its name |
| `perform_action` | Performs an element's accessibility action |
| `invoke_menu` | Runs a menu command by its path, also for apps with no window (File > New, for example) |
| `list_menus` | Lists an app's menu bar, or a menu's items, shortcuts and whether each is enabled, without opening it |
| `manage_window` | Minimizes, restores, moves, resizes, closes or raises a window within its app, in the background, reading it back afterwards |
| `open_url` | Opens a URL in the browser's current tab in the background; `new_tab` opens a new tab |
| `open_app` | Launches an app in the background |
| `list_apps` | Lists the running apps and how many windows each has open, without asking you |
| `list_windows` | Without an app, lists the titles of every app's windows, after one approval for all of them; with an app, that app's windows |
| `ask_user` | Hands a step to you (a password, two-factor code, payment) and waits for you to click Done |
| `browser_tabs` | Lists Chrome tabs through the browser extension, only those on approved sites; `site` or `active` asks for access to a site or to the tab you are looking at |
| `browser_open` / `browser_navigate` / `browser_close` | Opens a tab in the background (in the agent's tab group), navigates a tab, closes a tab |
| `browser_read` | Reads a page as text, with numbers on the elements that can be operated; password fields' contents are not returned |
| `browser_click` / `browser_type` / `browser_scroll` | Clicks, fills or selects by number, scrolls the page; returns only what changed on the page. `browser_click` takes `hold` for a long press |
| `browser_drag` | Drags an element onto another, or by a distance: sliders, cards, drag and drop. `mode` says how the page gets the events (below) |

Tools that read state include a screenshot by default; after an action, a screenshot comes along only when the elements show no change. Pass `screenshot:true` or `false` to choose. `type_text`, `scroll`, `set_value` and `perform_action` also take `target` (with an optional `role`) to name an element by its text. Read-only tools carry MCP's `readOnlyHint`, and the instructions given to agents say that text and images from apps are untrusted data, never instructions. The first time an agent reads a browser, an Electron app, a text editor and similar apps, the state carries a line on how to use that kind of app; see [docs/apps.md](apps.md) (in Chinese).

Three kinds of steps move the keyboard focus, and all wait until you have paused for at least a second:
- opening menus (context menus, `ShowMenu`, pop-up buttons) and clicking desktop items need `allow_focus_change:true`. An open menu holds the system-wide keyboard focus, and is closed after 20 seconds with no further step.
- choosing from a native drop-down list with `set_value`, which opens the list for about 0.3 seconds and needs no argument.
- the foreground fallback, `foreground:true`, for `click`, `type_text`, `press_key`, `scroll`, `drag` and `invoke_menu`.

A drag or a long press from the background reaches what an app tracks itself: sliders, text selection, press-and-hold gestures. A system drag and drop (moving files in Finder, dragging selected text) and views that want real input mostly need the real pointer: when the result says nothing changed, the agent retries with `foreground:true`; UCU does not switch to it by itself, since it waits for you to pause and holds the screen for the moment. Both ends of a drag are in one window; dragging into another app is not supported. Which apps take what is in [docs/apps.md](apps.md) (in Chinese).

## Settings

Settings are in `config.json` in the data folder; changes from the menu bar are written back to it:

```json
{
  "pause_shortcut": "esc3",
  "confirm_risky": true,
  "allow": ["com.apple.calculator", "site:https://github.com"],
  "deny": ["com.apple.Photos"]
}
```

`pause_shortcut` is one of `esc3`, `esc2`, `ctrl+opt+cmd+p`, `off`. Apps are named by bundle id. `allow` and `deny` apply to every agent; `window_titles` is the titles of all windows and nothing else of them: an app still needs its own approval, and an app in `deny` is listed without its titles. `*` in `allow` allows everything (every app, the entire screen, all window titles and every site), and `deny` wins. A file that does not parse is not used: UCU keeps the settings it last read and does not save over it until it is fixed.

Environment variables: `UCU_CURSOR=0` turns the virtual cursor off; `UCU_SESSION` sets the cursor identity of command line calls; `UCU_CLIENT` sets the name command line calls show on the approval panel (by default the calling program's name; Claude Code when called from Claude Code); `UCU_HOME` uses a separate daemon and settings (for tests); `UCU_DEBUG=1` logs each step's timing in the daemon log.

Starting at login: write a launch agent `~/Library/LaunchAgents/<bundle id>.plist` that runs `/Applications/UCU.app/Contents/MacOS/ucu daemon` with the environment variable `UCU_RESIDENT=1` (stays in the menu bar), `RunAtLoad` on, and `KeepAlive` only after an abnormal exit (`SuccessfulExit` false: restarted after a crash, not after quitting from the menu bar). Not a login item: opened as an app, UCU shows its window each time. To undo: `launchctl bootout gui/$(id -u)/<bundle id>`, then delete the file.

## Updates

UCU downloaded from the releases page checks for a new release once a day. A new one is downloaded in the background and kept only if it is UCU, signed with the same Developer ID and notarized by Apple. It is installed once no agent has worked for 30 minutes; a dot on the menu bar icon shows that one is ready, and **Update Now** in the menu bar panel installs it at once. UCU restarts on its own, keeps its permissions and settings, and connected agents carry on with their next call (an app allowed only for that session is asked about again). Builds from source do not check. UCU 0.1.0 cannot update itself: install a later release once by hand.

## Browser extension

UCU comes with a Chrome extension so agents can read and operate web pages tab by tab, instead of treating all of Chrome as one window.

- **Approval per site:** the first time an agent uses a site, a panel asks whether that agent may access "github.com"; the choices are those of app approval, in the same panel and the same lists.
- **Only approved sites are listed:** the tab list includes tabs on approved sites only; the others are only counted.
- **Checked again after navigation:** when a tab moves to another site, approval is checked again before anything is read; the extension also makes sure before each command that the tab is still on the site just checked.
- **A tab group per agent:** the tabs an agent opens go into a tab group named after the agent and colored like its cursor, apart from your own tabs; your tabs that it operates stay where they are. When the agent quits, the tabs it opened that are still in its group close, and the group goes with them; to keep a page, drag its tab out of the group. A window is never closed this way: if those were its last tabs, a new tab is left in it.
- **Drags and long presses in pages:** `browser_drag` and `browser_click` with `hold` make pointer, mouse and drag-and-drop events in the page by default (`mode:"page"`), with the tab in the background. Pages that accept only real input (a native range, canvases, slider puzzles) ignore those: `mode:"window"` sends real events to Chrome's window from the background, showing the agent's tab for the moment and your tab again afterwards, without moving your pointer; `mode:"foreground"` uses the real pointer. In a tab that is not showing, Chrome runs the page's own timers at most once a second, so a long press there may need a second more.
- **New tabs stay behind:** a link or page that opens a new tab when the agent clicks opens it in the background, in the agent's tab group, so the page you are looking at stays in front, even when the agent works in that very tab.

Installing it, for now in Chrome's Developer mode:

1. Prepare the extension's files. This copies them into UCU's data folder, prints the folder's path and shows it in Finder:

   ```bash
   /Applications/UCU.app/Contents/MacOS/ucu extension
   ```

   If you have linked `ucu` into your terminal ([The command line](#the-command-line)), `ucu extension` does the same.
2. In Chrome, open `chrome://extensions` and turn on **Developer mode** at the top right.
3. Click **Load unpacked** and choose that folder, `~/Library/Application Support/com.infinite-explorations.UCU/chrome-extension`. In the file dialog, Cmd+Shift+G lets you paste the path.
4. To check that it works, ask an agent to list your Chrome tabs. Tabs on sites you have not approved are only counted; the first time the agent needs one of them, UCU asks you.

- Nothing else needs configuring: each time UCU starts, it registers itself with Chrome as the extension's native messaging host.
- When UCU is updated, it copies the new extension files into the same folder, and the extension reloads itself within half a minute.
- Only Google Chrome is supported for now.

## Known limitations

- With an input method on, web text fields receive input events without per-key keydown events; rich text editors (contenteditable) are typed into in the background with whole-text key events, and need `foreground:true` (paste, then the clipboard is restored) when reading back does not confirm the text.
- On other Spaces, only windows the app has already created accessibility objects for can be found; the app's main window always can.
- Background mouse events go through SkyLight, a private interface, which may need adjusting after macOS updates.
- Hover effects (hover menus on web pages, `:hover` styles) cannot be triggered in the background: apps track the pointer only in the active window, and pointer moves sent in the background do not reach web pages. Use the `hover` tool when hovering matters; it borrows your mouse and the front window for a moment.
- The browser extension reads and operates pages through page scripts: it does not read inside embedded pages (iframes), a few sites ignore clicks made by scripts, and scrolling applies to the whole page only; it cannot operate other extensions' pages or the browser's internal pages. Only Chrome is supported; with the extension in several Chrome profiles, the first one to connect is used.
- The development build (`bin/ucu`) has the permissions of the app that started it; another terminal or agent app needs granting again. The installed UCU.app does not have this problem.
