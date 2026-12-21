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

On Windows, use **Connect** in the UCU window, including for agents installed in WSL. To connect by hand, use the full path to `%LOCALAPPDATA%\Programs\UCU\bin\ucu.exe` with that variable expanded, and keep the argument `mcp`. Work mode in the ChatGPT desktop app still asks once for permission to use UCU.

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

Connecting through the UCU window sets Codex to allow UCU tools by default in new conversations. This also applies to an existing connection made through UCU. A new WSL connection with separate Codex settings gets the same default. Your own tool approval settings are respected. UCU still asks when it needs permission to operate an app or website. For a manual connection, you can add this line under `[mcp_servers.ucu]`:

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

On Mac, the `ucu` program is inside UCU.app. To type `ucu` in a terminal, link it once (connecting agents from the UCU window does not need this):

```bash
mkdir -p ~/.local/bin && ln -sf /Applications/UCU.app/Contents/MacOS/ucu ~/.local/bin/ucu
```

On Windows, run `bin\ucu.exe` from the installation folder or add its folder to your search path. `doctor` and `setup` have no macOS permissions to check or request.

| Command | What it does |
|---|---|
| `ucu mcp` | Serves MCP over stdio, for agents |
| `ucu call <tool> ['<json>']` | Runs one tool; screenshots are saved as PNG files |
| `ucu script <file>` | Runs a program for `run_script` from a file, or from standard input with `-` |
| `ucu tools [--json]` | Lists the tools |
| `ucu open` | Shows the UCU window: permissions, settings, connecting agents |
| `ucu doctor` | Checks Accessibility, Screen Recording and Input Monitoring |
| `ucu setup` | Asks macOS for the permissions that are missing |
| `ucu pause` / `ucu resume` | Pauses or resumes every agent |
| `ucu extension` | Prepares the Chrome extension's files and shows how to load them |
| `ucu stop` | Stops the shared daemon |
| `ucu version` | Shows the version |

### Logs, recordings and replay

- `ucu log [-n N] [-f]`: every call agents made (time, client, tool, target, result, duration). Typed text, keys that type characters and written values are logged by length only, and URLs lose their query strings.
- `ucu record start [name]` / `ucu record stop`: records every action on an app in between (reading tools are not recorded, nor are the `browser_` tools, whose tab and element numbers would not hold on replay), with a description of the target element and a screenshot after each action, in `recordings/` in the data folder. Recordings keep the typed text, except for passwords and unidentified fields.
- `ucu replay <name> [--from N] [--dry-run]`: runs a recording again. Element numbers change across restarts, so the replay finds elements again by role and label, including both ends of a drag. For unnamed rows it uses the text in the row. Replay checks the document path even when the window title matches. On Mac the app can supply it directly. On Windows UCU looks for a full path in the window title or the selected tab. Without a document path, File Explorer dialogs, browsers and known non-document apps can match a reopened window by title. Other Windows apps can reuse only the original window, and replay stops for manual verification if the window might hold a document. Windows apps built with web engines and windows with dots in their titles may trigger this check. Chat apps resume in the currently open conversation. File Explorer must match the recorded title and the active folder’s full path even in the original window. Replay stops if the folder path is unavailable. Browsers match the active tab by site and path, ignoring query parameters, fragments and side panels. Replay uses the title alone only if neither the recording nor the current page supplies a URL. Record the steps again if an older recording lacks the folder path or page information needed for verification. Other apps that allow matching without a path can change the title in the original window. After a restart, exactly one window of the same app must have the same nonempty title and no document path. Replay stops on missing elements, ambiguous windows and uncertain steps. Only coordinate actions reuse positions. Unsent steps are skipped. Passwords and unidentified inputs are handed to you, and so are keys that recordings made before 0.3.0 no longer have: they may have been a password and are removed when UCU first starts. A replay goes through app approval and the confirmation before risky actions like any other call.

## Tools

| Tool | What it does |
|---|---|
| `get_app_state` | A window's screenshot and interface elements (number, role, label, value, center), including an open context menu; `overview` summarizes, `scope` expands one container; text recognition is added when there are too few elements; `annotate` draws element boxes and numbers on the screenshot; `zoom` returns part of the screenshot at full resolution to read small text |
| `find` | Finds elements by text and role, returning only the matching numbers and positions; with no matching element, recognizes text in the screenshot |
| `wait_for` | Waits up to 60 seconds for an element to appear (or disappear), instead of reading the window again and again |
| `batch` | Runs several tools in one call, stopping at the first failure; only the last step's screenshot is returned, with everything that changed since the first step |
| `run_script` | Runs a short JavaScript program that works an app in one call: loops, conditions, waits and checks; only what it returns or prints comes back, plus what changed in the window. Every step passes the same approvals and countdowns as a single call. Web pages and apps work in the same program. At most 2 minutes and 200 steps; no files or network |
| `get_desktop_state` | A whole display’s screenshot and desktop controls. On Mac, these include menu bar items, Dock items and the front app’s menu titles. On Windows, they include taskbar buttons and notification area icons |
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
| `open_url` | To view a local report or PDF, specify a browser in `app`. Only that browser can receive a `file:` URL after approval. Application links such as `mailto:` and `tel:` go unchanged to the registered system handler after approval. For web pages, with the browser extension linked, in a background tab of the agent's tab group, leaving your tab as it is; without it, or when another browser is named, in that browser's current tab (`new_tab` opens a new one) |
| `open_app` | Launches an app in the background |
| `list_apps` | Lists the running apps and how many windows each has open, without asking you |
| `list_windows` | Without an app, lists the titles of every app's windows, after one approval for all of them; with an app, that app's windows |
| `ask_user` | Hands a step to you (a password, two-factor code, payment) and waits for you to click Done |
| `browser_tabs` | Lists the tabs of every browser and profile with the extension, the one you are looking at first, then by when you last used them; `site` or `active` asks for access to a site or to the tab you are looking at |
| `browser_open` / `browser_navigate` / `browser_close` | Opens a tab in the background (in the agent's tab group), navigates a tab, closes a tab. An address open in another tab of yours is returned as it stands and said to be yours (`new_tab` opens another); the tab you are looking at is never handed over this way. With several browsers or profiles connected, a new tab goes to the one named in `browser` (a profile by the name you gave it), else to one where you have that site open, as you are likely signed in there, else to the one you used last |
| `browser_read` | Reads a page as text, embedded pages included, with numbers on the elements that can be operated; password fields' contents are not returned. Takes `tab_id` or `tab` (title/URL keyword or `"active"`). `screenshot` adds a picture of the page as the browser draws it: the agent's own tab shows for it in a window of its own behind yours, which keeps drawing while covered and goes away a minute after the agent last used it; a tab of yours is pictured only while its window shows it |
| `browser_find` | Searches a tab's full page (including embedded frames) by text, `/regex/`, or role and returns matching lines with element numbers and context, avoiding scrolling through long pages. Takes `tab_id` or `tab` |
| `browser_click` / `browser_type` / `browser_scroll` | Clicks, fills or selects by number, scrolls the page or a region of it; returns only what changed on the page. All `browser_*` tab tools accept either `tab_id` or `tab` (title/URL keyword or `"active"`). A click is not made when something lies over the element, and the result names it (`force` clicks anyway); what was filled in is read back; scrolling says which way there is more. `browser_click` takes `hold` for a long press |
| `browser_drag` | Drags an element onto another, or by a distance: sliders, cards, drag and drop. `mode` says how the page gets the events (below) |
| `browser_dialog` | Reads the dialog a page has open and answers it: OK or Cancel, with text for a prompt |
| `browser_key` | Presses keys in the agent's own tab, in that window of its own: the browser takes them as real keys, with what it does on them itself, such as scrolling or closing a dialog |
| `browser_show` | Shows a tab in its window, behind yours, for the app tools to work in what the page tools cannot |

Tools that read state include a screenshot by default; after an action, a screenshot comes along only when the elements show no change. Pass `screenshot:true` or `false` to choose. `type_text`, `scroll`, `set_value` and `perform_action` also take `target` (with an optional `role`) to name an element by its text. Read-only tools carry MCP's `readOnlyHint`, and the instructions given to agents say that text and images from apps are untrusted data, never instructions. The first time an agent reads a browser, an Electron app, a text editor and similar apps, the state carries a line on how to use that kind of app; see [docs/apps.md](apps.md) (in Chinese).

Three kinds of steps move the keyboard focus, and all wait until you have paused for at least a second:
- opening menus (context menus, `ShowMenu`, pop-up buttons) and clicking desktop items need `allow_focus_change:true`. An open menu holds the system-wide keyboard focus, and is closed after 20 seconds with no further step.
- choosing from a native drop-down list with `set_value`, which opens the list for about 0.3 seconds and needs no argument.
- the foreground fallback, `foreground:true`, for `click`, `type_text`, `press_key`, `scroll`, `drag` and `invoke_menu`.

A drag or a long press from the background reaches what an app tracks itself: sliders, text selection, press-and-hold gestures. A system drag and drop (moving files in Finder, dragging selected text) and views that want real input mostly need the real pointer: when the result says nothing changed, the agent retries with `foreground:true`; UCU does not switch to it by itself, since it waits for you to pause and holds the screen for the moment. Both ends of a drag are in one window; dragging into another app is not supported. Which apps take what is in [docs/apps.md](apps.md) (in Chinese).

### Several steps in one call

`run_script` works on Mac and Windows. Use `get_app_state` to read an unfamiliar window before writing the program. `app("App", "Window")` names a window. `fill`, `select` and `check` read back what they set. Use `help("fill")` for details about a function. Each call runs for up to two minutes and 200 steps. Programs have no file or network access.

Web pages take the same functions: `tab("sign-up")` is a tab that is open, by a word of its title or site, and `openTab(url)` a new one in the background, in the browser you used last or in the one you name with `{browser}`; `help("tab")` has the rest. `t.window()` goes on in the same tab through Chrome's window, for what page functions cannot do, such as a file panel.

On Windows, window positions and sizes are in physical screen pixels, and common shortcuts use Ctrl. Lists provide only the rows in view. Scroll to read more. On either platform, a program can click by screenshot coordinates when a window exposes no elements and include a screenshot with its result.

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

Starting at login on Mac: write a launch agent `~/Library/LaunchAgents/<bundle id>.plist` that runs `/Applications/UCU.app/Contents/MacOS/ucu daemon` with the environment variable `UCU_RESIDENT=1` (stays in the menu bar), `RunAtLoad` on, and `KeepAlive` only after an abnormal exit (`SuccessfulExit` false: restarted after a crash, not after quitting from the menu bar). Not a login item: opened as an app, UCU shows its window each time. To undo: `launchctl bootout gui/$(id -u)/<bundle id>`, then delete the file.

## Updates

The Mac version downloaded from the releases page checks for a new release once a day. A new one is downloaded in the background and kept only if it is UCU, signed with the same Developer ID and notarized by Apple. It is installed once no agent has worked for 30 minutes; a dot on the menu bar icon shows that one is ready, and **Update Now** in the menu bar panel installs it at once. UCU restarts on its own, keeps its permissions and settings, and connected agents carry on with their next call (an app allowed only for that session is asked about again). Builds from source do not check. UCU 0.1.0 cannot update itself: install a later release once by hand.

On Windows, download and run the new installer from the releases page to update.

## Browser extension

For Windows setup, see [Installing the extension on Windows](../README.md#on-windows). The commands below are for Mac.

UCU comes with a Chrome extension so agents can read and operate web pages tab by tab, instead of treating all of Chrome as one window.

- **Approval per site:** the first time an agent uses a site, a panel asks whether that agent may access "github.com"; the choices are those of app approval, in the same panel and the same lists.
- **The tab list:** tabs on approved sites are listed with their address. Once you let an agent see the titles of all windows, the others are listed by title and site; until then they are only counted. Incognito tabs are never listed.
- **Pages you have open:** an agent goes on in your tab, where what you filled in stays, and leaves it open. Pages it opens itself go into a background tab.
- **Embedded pages:** they are read along with the page. Clicking or typing in a page embedded from another site needs your approval of that site as well, and a site you always refuse is neither read nor operated there. While a page shows one, `browser_show` does not turn to the window, which would show it too.
- **Dialogs:** in the tab its window shows, the agent reads a page's alert, confirm, prompt or leave question and answers it from the background; Chrome comes forward for it, and UCU gives your app back. In any other tab Chrome dismisses alerts, confirms and prompts by itself, which the agent is told.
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
4. To check that it works, ask an agent to list your Chrome tabs. The first time the agent needs one of them, UCU asks you.

- Nothing else needs configuring: each time UCU starts, it registers itself with Chrome as the extension's native messaging host.
- When UCU is updated, it copies the new extension files into the same folder, and the extension normally reloads within half a minute. If the update notice persists, open the extensions page, enable Developer mode, switch UCU on and reload it.
- Only Google Chrome is supported for now.

## Known limitations

The first four items apply to Mac. See [Windows](windows.md) for platform details (in Chinese).

- With an input method on, web text fields receive input events without per-key keydown events; rich text editors (contenteditable) are typed into in the background with whole-text key events, and need `foreground:true` (paste, then the clipboard is restored) when reading back does not confirm the text.
- On other Spaces, only windows the app has already created accessibility objects for can be found; the app's main window always can.
- Background mouse events go through SkyLight, a private interface, which may need adjusting after macOS updates.
- Hover effects (hover menus on web pages, `:hover` styles) cannot be triggered in the background: apps track the pointer only in the active window, and pointer moves sent in the background do not reach web pages. Use the `hover` tool when hovering matters; it borrows your mouse and the front window for a moment.
- The browser extension reads and operates pages through page scripts: a few sites ignore clicks made by scripts, and dragging works within one embedded page only; it cannot operate other extensions' pages or the browser's internal pages. Mac supports Chrome. Windows supports Chrome and Edge. Several profiles with the extension all work, told apart in the list of tabs by the names you gave them.
- The development build (`bin/ucu`) has the permissions of the app that started it; another terminal or agent app needs granting again. The installed UCU.app does not have this problem.
