<p align="center">
  <img src="docs/images/banner.webp" width="860" alt="UCU: an agent cursor, with the marks of Claude Code, Codex, Cursor, Pi and Antigravity">
</p>

<h1 align="center">UCU</h1>

<p align="center">
  <b>Background computer use for macOS, shared by every agent you use.</b>
</p>

<p align="center">
  <a href="https://github.com/aha-duoduoduo/UCU/releases/latest"><img src="https://img.shields.io/badge/download-UCU.dmg-0A84FF" alt="Download"></a>
  <img src="https://img.shields.io/badge/macOS-14%2B-111111?logo=apple" alt="macOS 14+">
  <img src="https://img.shields.io/badge/Apple%20silicon-required-555555" alt="Apple silicon">
  <img src="https://img.shields.io/badge/MCP-server-6E56CF" alt="MCP server">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-2EA44F" alt="MIT license"></a>
</p>

<p align="center">
  English · <a href="README.zh-CN.md">简体中文</a>
</p>

UCU (Universal Computer Use) is another computer-use tool for the Mac. It runs as an MCP server, so Claude Code, Codex, Cursor, Pi, Antigravity and any other MCP client can read windows, click, type and scroll in Mac apps in the background, without taking over your mouse or keyboard.

It was written for two reasons: to give every agent the same computer-use experience, with one set of approvals, and to bring computer use to agents that have none of their own, such as Pi and Antigravity, or a background one to the Claude Code command line.

## Approvals you can see at a glance

<p align="center">
  <img src="docs/images/window.png" width="420" alt="The UCU window: permissions, controls, and the apps and websites that are always allowed or always denied">
</p>

- **Apps and websites, allowed or denied.** The first time an agent uses an app or a website, UCU asks: don't allow, allow for this session, or, under more options, always allow or always deny. The UCU window lists every app and site that is always allowed or always denied, and lets you change or remove each one, or deny an app before any agent asks for it.
- **One list for every agent.** Approvals are kept by UCU, not by each agent, so an app you denied stays denied whichever agent asks next.
- **What is happening now.** The menu bar panel shows which agents are working and in which app, and pauses all of them at once. Pressing Esc three times does the same from anywhere.
- **A countdown before risky clicks.** Before Delete, Send, Buy and similar buttons, UCU counts down two seconds so you can cancel. Payment pages need your explicit approval.

<p align="center">
  <img src="docs/images/banner-approve.png" width="420" alt="The approval banner: an agent asks to use an app">
  &nbsp;
  <img src="docs/images/popover.png" width="286" alt="The menu bar panel: agents working now and Pause All Agents">
</p>

## System prompts, answered from anywhere

Agents working on a Mac regularly run into system prompts that only you can answer: an administrator password dialog, a Touch ID prompt, a password sheet in System Settings, or a privacy prompt asking whether an app may access your files. When you are away from the Mac, the agent is stuck there, and you often find out only much later.

When you connect an app to receive them, UCU forwards these prompts to it, including ones left on another desktop, each with a screenshot and, where macOS reports it, the program that asked. You decide how to answer, wherever you are, and UCU carries out your answer on the Mac: it presses the button you chose, or enters the password you typed into that prompt, and reports whether macOS accepted it. If the same program keeps asking, you can choose **Always Allow** for that prompt; only then does UCU store the password in your own keychain and enter it for that prompt, telling the connected app each time. These rules are listed in the UCU window, where you can remove them at any time.

<p align="center">
  <img src="docs/images/system-dialog.png" width="760" alt="A system password prompt on the Mac, forwarded by UCU and answered from a phone">
</p>

[OrZen](https://github.com/aha-duoduoduo/OrZen), a workspace for coding agents by the same author, is one app that connects to UCU this way. With OrZen running, these prompts, and UCU's own approvals, appear in the OrZen conversation that caused them, or as a request from that Mac, and you can answer them in OrZen on the Mac or on your iPhone, including typing the Mac's password from the phone. The interface is open: any app can receive and answer the same requests ([docs/requests.md](docs/requests.md), in Chinese). Without a connected app, the prompts stay on the Mac as usual, and UCU itself works the same with or without OrZen.

<sub>OrZen for iPhone is in TestFlight. Notifications while the app is not open need a subscription.</sub>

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
- With the Chrome extension, agents work in your own signed-in Chrome, tab by tab, on approved sites only.

For pages that need a full browser automation stack, tools such as Playwright MCP go further. [How it works](docs/how-it-works.md) has the details.

## Quick start

1. **Install.** Download [UCU.dmg](https://github.com/aha-duoduoduo/UCU/releases/latest), drag UCU into Applications and open it. Requires macOS 14 or later on Apple silicon. Releases are notarized by Apple.
2. **Grant permissions.** The UCU window asks for Accessibility (to read and operate apps), Screen & System Audio Recording (to see windows) and Input Monitoring (for the pause shortcut), and shows whether each is on. After turning on screen recording, choose **Quit & Reopen** when macOS asks.
3. **Connect an agent.** Click **Connect** next to Claude Code, Codex or Pi in the UCU window. Other MCP clients run this command over stdio:

   ```bash
   /Applications/UCU.app/Contents/MacOS/ucu mcp
   ```

4. **Try it.** In a new agent session, ask for example: "Open Calculator and work out 1234 × 5678."

The `ucu` command line is optional; see the [Reference](docs/reference.md).

## Installing the Chrome extension

The extension lets agents read and operate web pages in your own Chrome, tab by tab, and only on sites you have approved. It is optional: without it, UCU works with your other apps just the same. For now it is installed in Chrome's Developer mode.

1. Prepare the extension's files. This copies them into UCU's data folder, prints the folder's path and shows it in Finder:

   ```bash
   /Applications/UCU.app/Contents/MacOS/ucu extension
   ```

   If you have linked `ucu` into your terminal ([The command line](docs/reference.md#the-command-line)), `ucu extension` does the same.
2. In Chrome, open `chrome://extensions` and turn on **Developer mode** at the top right.
3. Click **Load unpacked** and choose that folder, `~/Library/Application Support/com.infinite-explorations.UCU/chrome-extension`. In the file dialog, Cmd+Shift+G lets you paste the path.
4. To check that it works, ask an agent to list your Chrome tabs. Tabs on sites you have not approved are only counted; the first time the agent needs one of them, UCU asks you.

- Nothing else needs configuring: each time UCU starts, it registers itself with Chrome as the extension's native messaging host.
- When UCU is updated, it copies the new extension files into the same folder. If Chrome still shows the old version, click the reload button on UCU's card in `chrome://extensions`.
- Only Google Chrome is supported for now.

## Safety and privacy

- **Nothing without your approval.** Every app and every website needs your approval before an agent can see or use it, and the approvals are listed in the UCU window, where you can withdraw them.
- **Always visible.** An agent cursor marks where each agent is working, the menu bar panel lists which agents are active, and `ucu log` shows every step they took.
- **Stop at any time.** Press Esc three times, or use the menu bar panel, to pause every agent at once.
- **Your passwords stay yours.** Agents hand sign-ins and two-factor codes to you. UCU enters a system password only for a prompt you set to Always Allow, from your own keychain.
- **Permissions you control.** Accessibility, Screen Recording and Input Monitoring are granted by you in System Settings and can be turned off there. Input Monitoring is used only to notice the pause shortcut; what you type is not recorded.
- **Nothing on a locked Mac.** While the screen is locked or the display sleeps, every call returns without acting.
- **Nothing leaves your Mac.** UCU has no account, no server and no telemetry. Its log keeps the length of typed text rather than the text, and drops the query strings of URLs.
- **Apps cannot instruct agents.** Agents are told that text and images from apps are data, never instructions.

## Documentation

- [Reference](docs/reference.md): connecting agents, tools, the command line, settings, logs and replay, the browser extension, known limitations
- [How it works](docs/how-it-works.md): architecture and techniques
- [Design notes](docs/design.md) and [app notes](docs/apps.md) (in Chinese)

## Contributing

UCU is written in Go and Objective-C. Building, testing and conventions are in [CONTRIBUTING.md](CONTRIBUTING.md). The interface follows the system language; a new language takes one file ([docs/localization.md](docs/localization.md), in Chinese).

## Acknowledgements

UCU builds on techniques from [mac-computer-use](https://github.com/iamngoni/mac-computer-use), [Cua Driver](https://github.com/trycua/cua), [computer-use-mcp](https://github.com/minghinmatthewlam/computer-use-mcp) and [yabai](https://github.com/koekeishiya/yabai). Their licenses are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## License

[MIT](LICENSE)
