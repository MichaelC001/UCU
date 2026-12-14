# How UCU works

English | [简体中文](how-it-works.zh-CN.md)

Mac and Windows share the tools, approvals and one daemon per user. Agents start `ucu mcp`. The command line can use `ucu call` and `ucu script`. On Windows, `UCU.exe` runs the daemon and `bin\ucu.exe` connects agents. See [Windows](windows.md) for the system tray, window reading and input (in Chinese).

The diagram and system techniques below describe the Mac. Its daemon runs as UCU.app, which holds the macOS permissions.

Everything below happens only in apps and sites you have approved, with the agent cursor showing where, and stops when you pause; see [Safety and privacy](../README.md#safety-and-privacy).

## Architecture

```
Claude Code / Codex / Antigravity / pi ──stdio MCP──▶  ucu mcp ─┐
scripts                                ──command───▶  ucu call ─┤ unix socket
                                                                ▼
                       ucu daemon (one per user, started on demand)
                       ├─ control: app approval, pause, confirming risky actions, handing steps to the user, menu bar settings
                       ├─ engine: tool logic, resolving apps and windows, yielding to the user
                       └─ platform (on macOS: cgo + Objective-C)
                          ├─ accessibility tree snapshots and actions
                          ├─ window capture (read straight from WindowServer, ScreenCaptureKit as fallback)
                          ├─ mouse events routed through SkyLight, keyboard events sent per process
                          ├─ keyboard layout and input method detection
                          ├─ prompt panels that do not take focus, the menu bar icon, the pause shortcut
                          └─ virtual cursor (a small window per session that follows the cursor, on the target window's Space)
```

What each file does is in [DETAILS.md](../DETAILS.md) (in Chinese).

## Techniques

- **Accessibility first:** buttons, checkboxes, menus and native text fields are operated through accessibility, without sending any input events. A click at a coordinate first finds the element there and acts on it.
- **Background events go to the target window only:** where there is no element to act on (custom-drawn canvases, web content), mouse events are delivered to the target window alone through SkyLight. The app you are using keeps its focus, keyboard and input method. Chromium passes a click to the page only in its key window, so for clicks on web content the target window is set as its app's key window while the agent works on it; otherwise drop-down lists that depend on focus would also close at once. Menu commands work the same way: a background app carries out Select All, Copy or Bold only in its key window, and keeps them disabled while it has none, so for a shortcut with Command and for `invoke_menu` the target window is made its app's key window for that time (the app still is not brought forward).
- **Typing that respects input methods:**
  - with no input method on, text is typed as real key events, so web pages receive full keydown and input events;
  - with an input method on (such as Pinyin), native text fields get the text inserted at the caret through accessibility;
  - web text fields get the text spliced in at the caret and written back whole, so the page receives a trusted input event;
  - rich text editors do not accept that, so the text is sent whole in key events and read back to check;
  - the input method is never involved, and the clipboard is never touched;
  - before any key is sent, UCU checks that the named field has the focus; if not, it types nothing and tells the agent where the focus is, so a password cannot end up in the user name.
- **Stable element numbers:** an element keeps its number while it exists. After a daemon restart, numbering starts from a new point, so an old number fails instead of pointing at another element.
- **One coordinate system:** the screenshot scale depends only on the window size, and screenshots from reading state and from actions share the same pixel coordinates.
- **Yields to you:** if the app you are using is the target, the action waits until you pause; while you work in another app, agents carry on.
- **Focus protection:** some apps jump to the front after an action (to ask whether to save, for example). For 3 seconds after each background action, if the target app takes the keyboard, ucu gives it straight back to your app; if you touched the keyboard or mouse in that time, the switch is taken as yours and left alone. The same watch follows a foreground step, and the result says so when the app stays in front.
- **Checked results:** the element tree is compared before and after each action; for actions the tree cannot show (scrolls, drags, clicks at a coordinate) the screenshots are compared too. The result says "took effect, N elements changed", "the picture changed" or "no visible change", and lists the windows the action opened or closed. A window, sheet or popover the action opened comes with its elements, and when the window closed, the one that is left does.
- **Fewer tokens:** after an action only the elements that changed are returned, and the other elements' numbers and positions stay valid; a screenshot comes along only when the elements show no change. Measured on Calculator, one read and six clicks went from 8098 to 2256 characters of text, from 7 screenshots to 1, and from about 2.9 to about 1 second.
- **Web pages:** the Chrome extension reads and operates tabs in the background, page by page: a page embedded from another site is checked against the approval of its own site. Chrome shows a page's dialogs outside the page, so UCU reads and answers them in Chrome's window. What the extension cannot do goes on through that window, in the same tab.
- **Windows on other Spaces:** windows behind a full-screen app or on another desktop can be read, captured and operated just the same.
- **Foreground fallback (opt-in):** a few interfaces only take foreground input (games, some rich text editors, menu items unavailable in the background). With `foreground:true`, ucu waits for you to pause, brings the target forward for a moment, does the step with real input, then restores your app, mouse position and clipboard. Before sending anything it makes sure the target has the keyboard and the click lands in the target window; otherwise it sends nothing.
- **Virtual cursor:** a small tailless arrow, a translucent body with a white edge, in a translucent blue haze. The haze looks darker on white, a blue glow on dark interfaces, and keeps the underlying color on colored backgrounds. It moves along a Bézier arc with spring-driven speed, turns toward where it is heading, and the haze trails behind; clicks ripple; while the agent thinks, the arrow turns back and forth in place. The cursor sits just above the target window: when your window covers the target, the cursor is under your window too; when the target is on another desktop or full-screen app, so is the cursor, and you see it when you switch there. It flies to web page elements as well when an agent uses the browser. Each session's cursor has its own haze color.
- **One shared daemon, calls in parallel:** all sessions share one process. Calls on the same app take turns, so events never interleave; calls on different apps run in parallel. A client that finds a daemon of another version replaces it; with no agent connected, the daemon exits after 30 idle minutes.

Where each technique comes from, what was measured and the trade-offs are in [design.md](design.md) (in Chinese).
