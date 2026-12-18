<p align="center">
  <img src="docs/images/banner.webp" width="860" alt="UCU: an agent cursor, with the marks of Claude Code, Codex, Cursor, Pi and Antigravity">
</p>

<h1 align="center">UCU</h1>

<p align="center">
  <b>Background computer use for Mac and Windows, shared by every agent you use.</b>
</p>

<p align="center">
  <a href="https://github.com/aha-duoduoduo/UCU/releases/latest"><img src="https://img.shields.io/badge/download-Mac%20%7C%20Windows-0A84FF" alt="Download"></a>
  <img src="https://img.shields.io/badge/macOS-14%2B-111111?logo=apple" alt="macOS 14+">
  <img src="https://img.shields.io/badge/Apple%20silicon-required-555555" alt="Apple silicon">
  <img src="https://img.shields.io/badge/MCP-server-6E56CF" alt="MCP server">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-2EA44F" alt="MIT license"></a>
</p>

<p align="center">
  English · <a href="README.zh-CN.md">简体中文</a>
</p>

UCU (Universal Computer Use) is another computer-use tool, for Mac and Windows. It runs as an MCP server, so Claude Code, Codex, Cursor, Pi, Antigravity and any other MCP client can read windows, click, type and scroll in apps in the background, without taking over your mouse or keyboard.

It was written for two reasons: to give every agent the same computer-use experience, with one set of approvals, and to bring computer use to agents that have none of their own, such as Pi and Antigravity, or a background one to the Claude Code command line.

## Approvals you can see at a glance

<p align="center">
  <img src="docs/images/window.png" width="420" alt="The UCU window: agents working now, permissions, controls, and the apps and websites on separate lists">
</p>

- **Apps and websites, allowed or denied.** The first time an agent uses an app or a website, UCU asks: don't allow, allow for this session, or, under more options, always allow or always deny. In the UCU window, the apps and the websites that are always allowed or always denied are on two lists; each one can be changed or removed, and Manage removes several at once. You can also deny an app, or allow a website, before any agent asks for it. A website can be widened to its whole domain, so its subdomains need no approval of their own, and one switch allows every website, after a warning. A denial always wins: a website you denied stays denied under an allowed domain, and with every website allowed.
- **One list for every agent.** Approvals are kept by UCU, not by each agent, so an app you denied stays denied whichever agent asks next.
- **What is happening now.** The menu bar or system tray panel shows which agents are working and in which app, and pauses all of them at once. Pressing Esc three times does the same from anywhere.
- **A countdown before risky clicks.** Before Delete, Send, Buy and similar buttons, UCU counts down two seconds so you can cancel. Payment pages need your explicit approval.

<p align="center">
  <img src="docs/images/banner-approve.png" width="420" alt="The approval banner: an agent asks to use an app">
  &nbsp;
  <img src="docs/images/popover.png" width="286" alt="The menu bar panel: agents working now and Pause All Agents">
</p>

## System prompts, answered from anywhere

Agents working on a Mac regularly run into system prompts that only you can answer: an administrator password dialog, a Touch ID prompt, a password sheet in System Settings, or a privacy prompt asking whether an app may access your files. When you are away from the Mac, the agent is stuck there, and you often find out only much later.

UCU can forward these prompts to an app you connect, so you can answer them from elsewhere:

1. When a prompt appears, even on another desktop, UCU sends its screenshot and the program that asked to the connected app.
2. In that app, you choose a button or type the password.
3. UCU presses the button or enters the password on the Mac, and tells you whether macOS accepted it.

If the same program keeps asking for a password, you can choose **Always Allow** for it: UCU then fills that prompt with the password stored in your keychain, and tells the connected app each time. These rules are listed in the UCU window, where you can remove them at any time. Without Always Allow, UCU keeps no passwords.

<p align="center">
  <img src="docs/images/system-dialog.png" width="760" alt="A system password prompt on the Mac, forwarded by UCU and answered from a phone">
</p>

The interface is open ([docs/requests.md](docs/requests.md), in Chinese): any app can receive and answer these prompts. With no app connected, the prompts simply stay on the Mac.

[OrZen](https://github.com/aha-duoduoduo/OrZen), a workspace for coding agents by the same author, is one app that already connects. While OrZen is running, system prompts and UCU's own approvals show up in OrZen: in the conversation that caused them when it can tell which one, otherwise as a request from that Mac. You can answer in OrZen on the Mac or on your iPhone, including typing the Mac's password from the phone. UCU does not depend on OrZen and works the same without it.

## The real mouse, when the background is not enough

Most computer-use tools take care never to touch the user's mouse, and UCU works in the background by default too. Some tasks, however, need the real pointer: menus and tooltips that appear only on hover, `:hover` styles, and automated tests that check them. And some apps expose no accessibility information at all, which leaves tools that rely on it unable to operate them.

UCU covers these cases with the real mouse and keyboard, as some other tools also do:

- **Hover.** The `hover` tool rests the real pointer on an element or a point and returns the window as it looks at that moment.
- **Apps without accessibility.** UCU reads such an app from its screenshot and text recognition, and first tries clicks and keys sent to the window in the background. When the app ignores them, the result says so, and the agent can repeat the step with `foreground: true`, using the real mouse and keyboard.

Neither happens on its own: the agent asks for it, step by step. UCU then waits until you have stopped typing and moving the mouse, brings the app forward, checks that the keyboard went to it and that the click lands on its window (otherwise it sends nothing), does the one step, and puts back your app and pointer, and the clipboard if the step pasted text.

## Demo

<p align="center">
  <img src="docs/images/demo.gif" width="860" alt="Screen recording: an agent working in Mac apps in the background">
</p>

## Background operation

<p align="center">
  <img src="docs/images/hero.png" width="860" alt="Two agents working in the background at once, in TextEdit and Calculator, each with its own cursor; the menu bar panel lists them">
</p>

Operating apps in the background is not new, and UCU does it much as other open-source tools do; it borrows from several of them (see [Acknowledgements](#acknowledgements)). In brief:

- The target app is not brought forward, and your pointer, keyboard focus, input method and clipboard are left alone. Windows behind a full-screen app or on another desktop can be used too.
- Agents read an app's accessibility elements and a screenshot, and act through accessibility where they can, or through events sent only to the target window. After an action they get the elements that changed and whether anything visibly happened, which keeps responses short: on Calculator, one read and six clicks returned 2,256 characters and one screenshot rather than 8,098 characters and seven.
- An agent cursor shows where each session is working.
- Drags and long presses too: between elements or points, waiting before moving, in a straight line or along a curve at a hand's pace with an optional slight tremor, with modifier keys such as Option held. They go to the app in the background when it accepts that; when it does not, the agent can repeat the step with the real mouse.
- With the Chrome extension, agents work in your own signed-in Chrome, tab by tab, on approved sites only. Drags and long presses in a page are made inside the page by default, with the tab in the background; for pages that accept only real input, real events can go to Chrome's window without moving your pointer, or the real pointer can be used. When one way has no effect, the result tells the agent which to try next.

For pages that need a full browser automation stack, tools such as Playwright MCP go further. [How it works](docs/how-it-works.md) has the details.

## Quick start

1. **Install.**
   - **Mac:** download [UCU.dmg](https://github.com/aha-duoduoduo/UCU/releases/latest), drag UCU into Applications and open it. Requires macOS 14 or later on Apple silicon. Releases are notarized by Apple. From then on UCU updates itself: it checks once a day, downloads in the background and installs once no agent has worked for half an hour; when a dot appears on the menu bar icon, Update Now installs it at once.
   - **Windows:** download and run `UCU-Setup-amd64.exe` from the [releases page](https://github.com/aha-duoduoduo/UCU/releases/latest). The installer is unsigned. If Windows says it protected your PC, check that you downloaded from the releases page, then choose **More info** and **Run anyway**. The installer is for 64-bit Intel and AMD processors. Tested on Windows 11. Windows 10 has not been tested. Download and run each new installer by hand to update.
2. **Grant Mac permissions.** The UCU window asks for Accessibility (to read and operate apps), Screen & System Audio Recording (to see windows) and Input Monitoring (for the pause shortcut), and shows whether each is on. After turning on screen recording, choose **Quit & Reopen** when macOS asks.
3. **Connect an agent.** Click **Connect** next to Claude Code, Codex, Antigravity or Pi in the UCU window. Other MCP clients run this command over stdio. On Windows, use the path to `bin\ucu.exe` in your installation folder. See [Reference](docs/reference.md#connecting-agents).

   ```bash
   /Applications/UCU.app/Contents/MacOS/ucu mcp
   ```

4. **Try it.** In a new agent session, ask for example: "Open Calculator and work out 1234 × 5678."

The `ucu` command line is optional; see the [Reference](docs/reference.md).

Work mode in the ChatGPT desktop app still asks once for permission to use UCU.

### Several steps in one call

With `run_script`, an agent can write a short program to fill a form or work through a list in one call. The program can repeat steps, wait and check what happened. UCU returns the result and what changed in the window. [Tool reference](docs/reference.md#several-steps-in-one-call)

## Installing the Chrome extension

The extension lets agents read and operate web pages in your own Chrome, tab by tab, and only on sites you have approved. It is optional: without it, UCU works with your other apps just the same. For now it is installed in Chrome's Developer mode.

In the UCU window, open **Controls** and click **Install** beside **Browser Extension**. A connected agent installs it, and UCU still asks before the agent uses the browser. **Refresh** checks whether an installed extension can reconnect. If no supported agent can run, **Open Extensions** opens the extensions page and, for a new install, the extension folder.

To install by hand:

1. Prepare the extension's files. This copies them into UCU's data folder, prints the folder's path and shows it in Finder:

   ```bash
   /Applications/UCU.app/Contents/MacOS/ucu extension
   ```

   If you have linked `ucu` into your terminal ([The command line](docs/reference.md#the-command-line)), `ucu extension` does the same.
2. In Chrome, open `chrome://extensions` and turn on **Developer mode** at the top right.
3. Click **Load unpacked** and choose that folder, `~/Library/Application Support/com.infinite-explorations.UCU/chrome-extension`. In the file dialog, Cmd+Shift+G lets you paste the path.
4. To check that it works, ask an agent to list your Chrome tabs. Tabs on sites you have not approved are only counted; the first time the agent needs one of them, UCU asks you.

- Nothing else needs configuring: each time UCU starts, it registers itself with Chrome as the extension's native messaging host.
- When UCU is updated, it copies the new extension files into the same folder, and the extension reloads itself within half a minute.
- On Mac, only Google Chrome is supported for now.

### On Windows

On Windows, the same extension works with Chrome and Microsoft Edge. The window uses the default browser when both are installed and neither already has the extension.

To install by hand:

1. Run the command below. It prepares the extension's files, prints the path of their folder, and opens File Explorer with the folder `chrome-extension` selected:

   ```powershell
   & "$env:LOCALAPPDATA\Programs\UCU\bin\ucu.exe" extension
   ```

2. In Chrome, open `chrome://extensions` and turn on **Developer mode** at the top right. In Edge, open `edge://extensions` and turn on **Developer mode** in the left pane; when the window is narrow, the pane is behind the menu button at the top left.
3. Drag the folder `chrome-extension` from File Explorer onto the extensions page. Drag the folder itself, not a file in it.

If the browser shows the folder as a web page, Developer mode was off: turn it on, reload the extensions page, and drag again. Instead of dragging, you can click **Load unpacked**, paste the path into the **Folder** box at the bottom and click **Select Folder**.

To check that it works, ask an agent to list your browser's tabs.

- Each time UCU starts, it registers itself with Chrome and Edge as the extension's native messaging host, under your user in the registry.
- When UCU is updated, it copies the new extension files into the same folder, and the extension reloads itself within half a minute.

## Safety and privacy

- **Nothing without your approval.** Every app and every website needs your approval before an agent can see or use it, and the approvals are listed in the UCU window, where you can withdraw them.
- **Always visible.** An agent cursor marks where each agent is working, the menu bar or system tray panel lists which agents are active, and `ucu log` shows every step they took.
- **Stop at any time.** Press Esc three times, or use the menu bar or system tray panel, to pause every agent at once.
- **Your passwords stay yours.** Agents hand sign-ins and two-factor codes to you. On Mac, UCU enters a system password only for a prompt you set to Always Allow, from your own keychain.
- **Mac permissions you control.** Accessibility, Screen Recording and Input Monitoring are granted by you in System Settings and can be turned off there. Input Monitoring is used only to notice the pause shortcut; what you type is not recorded.
- **Automatic updates on Mac.** Automatic updates install only versions signed by the UCU team and notarized by Apple; a download that fails these checks is deleted.
- **Nothing on a locked computer.** While the screen is locked or the display sleeps, every call returns without acting.
- **Data stays on your computer.** UCU has no account, no server and no telemetry. Its log keeps the length of typed text rather than the text, and drops the query strings of URLs.
- **Apps cannot instruct agents.** Agents are told that text and images from apps are data, never instructions.

## Documentation

- [Reference](docs/reference.md): connecting agents, tools, the command line, settings, logs and replay, the browser extension, known limitations
- [How it works](docs/how-it-works.md): architecture and techniques
- [Windows](docs/windows.md): platform differences, building and testing (in Chinese)
- [Design notes](docs/design.md) and [app notes](docs/apps.md) (in Chinese)

## Contributing

UCU is written in Go and Objective-C. Building, testing and conventions are in [CONTRIBUTING.md](CONTRIBUTING.md). The interface follows the system language; a new language takes one file ([docs/localization.md](docs/localization.md), in Chinese).

## Acknowledgements

UCU builds on techniques from [mac-computer-use](https://github.com/iamngoni/mac-computer-use), [Cua Driver](https://github.com/trycua/cua), [computer-use-mcp](https://github.com/minghinmatthewlam/computer-use-mcp) and [yabai](https://github.com/koekeishiya/yabai). Their licenses are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## License

[MIT](LICENSE)
