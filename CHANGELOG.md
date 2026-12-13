# Changelog

Each release's notes, newest first. `scripts/release.sh --publish` uses the section of the version it publishes. The format is described (in Chinese) in [docs/release.md](docs/release.md).

## 0.2.5

- Improved connecting to Codex: in new conversations, Codex allows UCU tools by default after connecting through UCU. Your own tool settings and UCU’s app and website permission prompts still apply.
- Improved speed: an agent sees what each step changed, and the windows it opened, without reading the app again, so the same work takes fewer steps.
- Improved drop-down lists in Mac apps: an agent chooses an option by its name in one step.
- Improved opening apps that start without a window, such as TextEdit: about 3 seconds instead of 8.
- Fixed apps left in front of yours after a step that needed the real keyboard or pointer.
- Fixed steps that did nothing in the background: shortcuts and typed paths in save and open dialogs, and, in Finder, clicking files, selecting several, renaming and switching views.
- Fixed Safari opening another page than the address an agent typed.
- Fixed numbers typed into a form in Safari's kind of web page landing in another field.

- 提升了 Codex 的接入体验：通过 UCU 接入后，Codex 在新对话里默认允许 UCU 的工具。你自己设置的工具许可和 UCU 对应用、网站的授权询问照常生效。
- 提升了操作速度：每一步改变了什么、打开了什么窗口，智能体当场就能看到，不用重新读取应用，同样的事步骤更少。
- 提升了 Mac 应用里的下拉框操作：智能体可以按名称一步选中选项。
- 提升了打开应用的速度：文本编辑这类启动后没有窗口的应用，从约 8 秒减到约 3 秒。
- 修复了需要真实键盘或鼠标的步骤做完后，应用留在你的窗口前面的问题。
- 修复了一些步骤在后台不起作用的问题：存储和打开窗口里的快捷键和路径输入，以及在访达里点选文件、选择多个文件、改名和切换显示方式。
- 修复了 Safari 打开的网页和智能体输入的网址不一致的问题。
- 修复了在 Safari 这类网页的表单里填数字时，数字写进另一个输入框的问题。

## 0.2.4

- Added drop-down lists and date and time fields on web pages: an agent can choose an option or fill in a date in the background.
- Added clicks with a key held, such as ⌘, so an agent can select several items of a list in the background.
- Added showing you a window: when you ask to see one, the agent can bring it to the front and leave it there.
- Added apps by any of their names: an agent finds Calculator as 计算器 and WeChat as 微信 or Weixin, whatever language your Mac uses.
- Fixed typing with the real keyboard, for apps that take nothing else: it was slow on a busy Mac, could go on into a second copy of the same app, and a letter or two could land in the window you switched to.
- Fixed system password dialogs on a busy Mac: one that was still open could be taken for closed, so you were not asked again or the password was filled in twice.
- Fixed lost input in windows that had just opened: the first click in Safari's kind of web page, and the first drag in Chrome.
- Fixed typing into web editors that showed the text while the page never received it, typing after a click in VS Code's editor, and text that was added to what was selected instead of replacing it.
- Fixed clicks that landed on the wrong row of a web page when the row was out of sight, and text that went into the address field after a click in the page.
- Fixed your front window being disturbed: UCU no longer fights an app that keeps coming forward, and no longer sends back a window you opened with Return.
- Fixed approval banners that ended up off the screen when many were open: they now wait for room.
- Fixed a step handed to you being lost when it took longer than the agent waits: the panel stays, and the agent gets your answer when it asks again.
- Fixed approvals for apps with the same name: UCU finds out which one is meant before it asks, and the banner shows its folder. If opening an app starts a different program, you are asked about that one too.
- Fixed save dialogs whose fields and buttons an agent could not read.
- Fixed waits with nothing to wait for: web tools without the browser extension, and pages that had already loaded.
- Improved what agents are told after each action: dragging, opening an address and typing are no longer reported as done when that could not be seen, so agents check or try again.
- Improved installing the browser extension: its folder is selected for you in Finder, and an agent can do the steps if you ask it to.

- 添加了网页下拉框和日期、时间框的填写：智能体可以在后台选一个选项或填日期。
- 添加了按住 ⌘ 这类键再点击：智能体可以在后台选中列表里的多个项目。
- 添加了把窗口拿给你看：你想看某个窗口时，智能体可以把它放到最前面并留在那里。
- 添加了用任何一种名字找应用：不管 Mac 用什么语言，说“计算器”或 Calculator、“微信”或 Weixin 都能找到。
- 修复了用真实键盘打字的几个问题（只用于不接受后台输入的应用）：电脑忙时很慢，同一个应用开着两份时字会接着打进另一份，你切换窗口时会有一两个字进到你的窗口。
- 修复了电脑忙时处理系统密码框的问题：还开着的密码框可能被当成已经关闭，结果没有再问你，或者密码填了两遍。
- 修复了刚打开的窗口里操作丢失的问题：Safari 这类网页的第一次点击，以及 Chrome 里的第一次拖动。
- 修复了网页编辑框显示了文字、网页却没有收到的问题，点击 VS Code 编辑区后不能打字的问题，以及打字没有替换选中内容、反而加在旁边的问题。
- 修复了网页里看不见的行被点错位置的问题，以及点击网页后文字却进了地址栏的问题。
- 修复了打扰你前台窗口的问题：某个应用反复跳到前面时，UCU 不再和它争抢；你按回车打开的窗口也不会再被送回后面。
- 修复了授权横幅太多时跑到屏幕外的问题：放不下的会排队等候。
- 修复了交给你做的步骤超过智能体的等待时间后丢失的问题：面板会留着，智能体再问时就能得到你的回答。
- 修复了同名应用的授权问题：先弄清是哪一个再问你，横幅上会写出它所在的文件夹。打开应用时实际启动的是另一个程序，也会再问你一次。
- 修复了智能体读不到“存储”面板里的输入框和按钮的问题。
- 修复了没有必要的等待：没有安装浏览器扩展时的网页工具，以及已经加载完的网页。
- 提升了每次操作后告诉智能体的结果：拖动、打开网址和打字在看不出是否成功时，不再报告为已完成，智能体会检查或重试。
- 提升了浏览器扩展的安装：会在访达里替你选中扩展的文件夹，你也可以让智能体代做这些步骤。

## 0.2.3

- Fixed your app not coming back to the front: with Chrome in front, an agent that had to bring another app forward for a moment could leave that app there.
- Fixed text lost in Chrome password fields: in the background, with an input method enabled, characters typed after the ones already there, and keys sent to a page that had not been clicked yet, could fail to arrive.

- 修复了你正在用的应用没有回到最前面的问题：你在用 Chrome 时，智能体需要短暂切到另一个应用，用完后那个应用可能留在最前面。
- 修复了 Chrome 密码框丢字的问题：启用了输入法时，在后台接着已有内容打的字可能没有进去；在还没有点击过的网页里，后台的按键也可能没有进去。

## 0.2.2

- Fixed text going into the wrong field: when the click on a field had no effect, a password could end up in the user name, in the clear. UCU now types only when the field it was given has the focus; otherwise it types nothing and tells the agent where the focus is.
- Fixed text meant for one window of an app going into another window of the same app.
- Fixed text reported as typed that never arrived: passwords in native apps and Safari while an input method is enabled, and text for a page where no field has the focus.
- Fixed background clicks on web pages reaching the page twice, which broke up double clicks.
- Fixed approval requests that stayed on the screen after the agent had stopped waiting; a request already waiting now follows a rule you change in the meantime.
- Added Antigravity to the agents that connect with one click in the main window.
- Improved approvals: an agent asked which windows are open now needs one approval for all window titles instead of one for each app, and none to count the windows. The contents of each app still need their own.

- 修复了文字打进别的输入框的问题：点击输入框没有生效时，密码可能以明文打进账号框。现在只有焦点确实在指定的框里才会打字，否则一个字也不打，并告诉智能体焦点在哪里。
- 修复了同一个应用开着几个窗口时，文字打进另一个窗口的问题。
- 修复了文字没有打进去却报告成功的问题：启用了输入法时在原生应用和 Safari 里填密码，以及网页里没有输入框获得焦点时打字。
- 修复了后台点击网页时网页收到两次点击、双击因此被打断的问题。
- 修复了智能体不再等待后授权请求仍留在屏幕上的问题；正在等待的请求会按你新改的规则处理。
- 添加了 Antigravity：在主窗口里点一下就能接入。
- 提升了授权：智能体要知道开着哪些窗口时，所有窗口的标题只问一次，不再每个应用各问一次；只数窗口数目时不用问。查看和操作每个应用的内容仍然要单独授权。

## 0.2.1

- Improved the Apps and Websites list in the main window: apps and websites are now on two lists you switch between.
- Added whole domains: a website can be changed to its whole domain, from its menu or from a button that appears when the pointer is over it, so its subdomains need no approval of their own. Shared suffixes such as github.io and co.uk are never allowed as a whole.
- Added Allow All Websites, which warns before turning on; websites you denied stay denied, and turning it off leaves the websites you allowed one by one.
- Added websites by hand: + under the websites asks for an address or a domain and allows it; a website already in the list is selected instead of added twice.

- 提升了主窗口的“应用和网站”列表：应用和网站分成两栏，可以切换。
- 添加了整个主域名：网站可以改成整个主域名，在下拉菜单里改，或点鼠标移上去时出现的按钮，之后它的子域名不用再逐个批准。github.io、co.uk 这类公共后缀不能整个允许。
- 添加了“允许所有网站”，打开前会提示风险；拒绝过的网站仍然拒绝，关掉后原来逐个允许的网站都还在。
- 添加了手动添加网站：网站列表下面的 + 可以填网址或域名，直接允许；已经在列表里的网站不会重复，直接选中原来那一条。

## 0.2.0

UCU 0.1.0 cannot update itself: download this release once by hand. From this release on, UCU updates itself.

- Added automatic updates: UCU checks for a new release once a day, downloads it in the background and installs it once no agent has worked for 30 minutes. A dot on the menu bar icon shows that one is ready, and Update Now installs it at once.
- Added: the Chrome extension reloads itself when UCU updates it, with no trip to the Extensions page.
- Added drags and long presses: drag between elements or points, wait before moving, a straight or human-like path, optional jitter, modifier keys held; click can hold for a set time. Both work in the background where the app accepts it, and with the real pointer where it does not.
- Added drags and long presses in Chrome pages: events made in the page (the tab can stay in the background), real events sent to the Chrome window without moving your pointer, or the real pointer. When the background way has no effect, the result tells the agent which way to try next.
- Added Manage to the Apps and Websites list in the main window: select several entries and remove them at once.
- Fixed foreground clicks and drags in Chrome, which always reported that Chrome did not come forward.
- Fixed selecting text by dragging in the background after the same app had been used in the foreground.

UCU 0.1.0 不会自己更新：请手动下载安装一次这个版本，之后的版本会自动更新。

- 添加了自动更新：UCU 每天检查一次新版本，在后台下载，等智能体 30 分钟没有操作时自动安装。菜单栏图标上的小圆点表示新版本已经下载好，点“立即更新”马上安装。
- 添加了 Chrome 扩展自动重新加载：UCU 更新后扩展自己重新加载，不用再去扩展管理页刷新。
- 添加了拖动和长按：可以在元素或坐标之间拖动，按下后先停一会儿，走直线或像人手一样的路径，可选轻微抖动，可按住修饰键；点击可以按住一段时间。应用接受后台操作时在后台完成，不接受时改用真实鼠标。
- 添加了 Chrome 网页里的拖动和长按：在网页里模拟事件（标签页可以留在后台）、不动鼠标地给 Chrome 窗口发真实事件，或用真实鼠标。后台方式没有效果时，结果会告诉智能体下一步换哪种方式。
- 添加了主窗口“应用和网站”列表的“管理”：可以多选，一次删除多条授权。
- 修复了 Chrome 上前台点击和拖动总是报告“Chrome 没有切到前面”的问题。
- 修复了同一个应用用过前台方式后，后台拖选文字不起作用的问题。

## 0.1.0

- Added background computer use for macOS, shared by every agent you use, as an MCP server.

- 添加了 macOS 的后台电脑操作，以 MCP 服务的形式供各家智能体共用。
