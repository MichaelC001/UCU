# Changelog

Each release's notes, newest first. `scripts/release.sh --publish` uses the section of the version it publishes. The format is described (in Chinese) in [docs/release.md](docs/release.md).

## 0.5.0

On Windows, the UCU window offers this version: click to install it.

- Improved speed: UCU waits less after each step, goes straight to the tab the agent names, and leads the agent to do several steps in one call.
- Improved usage: the descriptions agents read at the start are a third shorter.
- Improved handing over: when you take over the window the agent is typing in, it stops.
- Added finding text anywhere in a long web page without scrolling through it.
- Added a permission guide on the Mac that stays below System Settings and shows what to turn on.
- Added choosing from pop-up menus and showing what appears on hover in the background on the Mac.
- Added reading the tooltips of Windows apps.
- Fixed a dialog on a page in a background tab closing without saving.
- Fixed the agent acting on the wrong page when several tabs have the same name: it now chooses by number.
- Fixed lists that load more as they are scrolled being collected only in part when the next rows came slowly.
- Fixed documents the agent edited on the Mac not being marked as edited, which could lose the change when closing, and values in some single-line fields not taking effect.
- Fixed the address bar of File Explorer losing the first characters in the background, which could open the default browser.
- Fixed hidden windows of Chromium apps on Windows coming to the front during background work.

Windows 版会在 UCU 窗口里提醒这个新版，点一下就能安装。

- 提升了速度：每一步之后等得更短，智能体指名的标签页直接就能找到，并引导智能体一次做完几步。
- 提升了用量：智能体开始时要读的说明少了三分之一。
- 提升了接手：智能体正在打字的窗口被你接过去用时，它会停下。
- 添加了在长网页里直接查找文字，不用一屏一屏地滚动。
- 添加了 Mac 上的权限引导：停在“系统设置”下方，告诉你要打开哪一项。
- 添加了 Mac 上在后台选择弹出菜单，以及在后台显示悬停后才出现的内容。
- 添加了读取 Windows 应用的悬停提示。
- 修复了后台标签页里的对话框关上了却没有保存的问题。
- 修复了几个标签页同名时智能体可能操作错网页的问题，现在会按编号选定。
- 修复了边滚动边加载的列表，后面的内容来得慢时只收集到一部分的问题。
- 修复了 Mac 上智能体改过的文稿没有标为“已编辑”、关闭时可能丢失改动的问题，以及某些单行输入框填的值不生效的问题。
- 修复了在后台操作 Windows 文件资源管理器时，地址栏丢掉开头几个字、可能打开默认浏览器的问题。
- 修复了 Windows 上在后台操作时，Chromium 应用的隐藏窗口跑到前面的问题。

## 0.4.7

On Windows, the UCU window offers this version: click to install it.

- Improved clicking in web pages: when several targets share a name, UCU picks the one that can be used; it waits out a loading cover that goes away by itself; and on a page that has settled, it reports a missing target in about a second instead of three.
- Improved reading web pages: cards and labels made clickable by the page get a number the agent can click, parts of web components are read in the order shown, and an open dialog is marked.
- Improved reading long pages: by default the agent gets the part near what is shown, with a line on how much is below; the whole page can still be read.
- Added pictures, real key presses and hover to web pages in a program, and a line on its tabs at the end.
- Fixed code and rich text editors showing new text while keeping the old.
- Fixed a form not being sent when the page redrew its button.
- Fixed pictures of web pages failing when taken in quick succession.

Windows 版会在 UCU 窗口里提醒这个新版，点一下就能安装。

- 提升了网页点击：几个目标同名时，UCU 会挑能用的那个；会等自己消失的加载遮罩过去再点；页面已经静止时，找不到目标约一秒就报告，不再等三秒。
- 提升了网页读取：网页自己做成可点的卡片和标签也有编号，智能体能点到；网页组件里的内容按显示顺序读；打开着的弹窗会标出来。
- 提升了长网页的读取：默认给看得见的部分附近，并说明下面还有多少；仍然可以读全页。
- 添加了小程序里对网页截图、按真实按键和悬停，小程序结束时附一行标签页的情况。
- 修复了代码编辑器和富文本编辑器显示了新内容、里面仍是旧内容的问题。
- 修复了网页重画提交按钮后表单发不出去的问题。
- 修复了连续给网页截图时失败的问题。

## 0.4.6

On Windows, the UCU window offers this version: click to install it.

- Fixed the cursor not showing, or showing over your own window, when the agent worked in a page in its own browser window.

Windows 版会在 UCU 窗口里提醒这个新版，点一下就能安装。

- 修复了智能体在自己的浏览器窗口里操作网页时，光标不出现或出现在你自己窗口上的问题。

## 0.4.5

On Windows, the UCU window offers this version: click to install it.

- Fixed real key presses and clicks in the agent's browser window when every screen shows an app full screen.
- Fixed a click or drag in a page the agent opened switching your own Chrome window.
- Fixed the agent's browser window being taken for the window you were looking at.

Windows 版会在 UCU 窗口里提醒这个新版，点一下就能安装。

- 修复了每块屏幕都在显示全屏应用时，智能体的浏览器窗口收不到真实按键和点击的问题。
- 修复了在智能体打开的网页里点击或拖动时，会切换你自己的 Chrome 窗口的问题。
- 修复了把智能体的浏览器窗口当成你正在看的窗口的问题。

## 0.4.4

On Windows, the UCU window offers this version: click to install it.

- Fixed pictures of web pages failing when every screen shows an app full screen.
- Fixed a page the agent opened going into the agent's window for another tab.

Windows 版会在 UCU 窗口里提醒这个新版，点一下就能安装。

- 修复了每块屏幕都在显示全屏应用时，网页截图失败的问题。
- 修复了智能体新开的网页跑进另一个标签的智能体窗口的问题。

## 0.4.3

On Windows, the UCU window offers this version: click to install it.

- Fixed working in Chrome when its windows are on another desktop: showing a tab in the agent's window, pressing keys and taking pictures of the page failed and asked you to move the window.
- Fixed a click that sent a form being followed by advice to click again when the page did not change. The agent is now told the content may already have been sent.

Windows 版会在 UCU 窗口里提醒这个新版，点一下就能安装。

- 修复了 Chrome 窗口在别的桌面上时，在智能体窗口里显示标签页、按键和网页截图都会失败，还要你去挪窗口的问题。
- 修复了点击提交表单后页面没变化时，提示智能体再点一次的问题。现在会提醒内容可能已经发出去了。

## 0.4.2

On Windows, install this version by hand from the releases page. From this version on, the UCU window tells you when a new version is out.

- Added update notices on Windows: when a new version is out, the UCU window shows it, and one click downloads, checks and installs it. Nothing is installed without your click.
- Improved updates on Windows: if a step of installing fails, the previous version is put back whole.
- Fixed an interrupted update download on Mac leaving its partial file behind.

Windows 版请从发布页手动安装这个版本。从这一版起，有新版时 UCU 窗口会提醒。

- 添加了 Windows 上的新版提醒：有新版时 UCU 窗口里会显示，点一下就下载、核对并安装，不点不会安装。
- 提升了 Windows 上更新的可靠性：安装中有一步失败时，会把原来的版本完整还原。
- 修复了 Mac 上更新下载中断后留下未下载完的文件的问题。

## 0.4.1

Windows updates are installed by hand: download and run the new installer from the releases page.

- Fixed text typed into a web page being typed a second time when the browser window was behind others, such as in a web terminal that empties its field after taking the text.
- Fixed setting a value in a web page reporting that it was not taken when the page had taken it.
- Fixed text going to a button with the same name as the field it was meant for.
- Fixed Chrome's extensions page naming 0.3.1 for the extension of UCU 0.4.0.

Windows 版需要手动更新，请从发布页下载并运行新版安装包。

- 修复了浏览器窗口在其他窗口后面时，打进网页的文字被再打一遍的问题，例如收下文字后会清空输入框的网页终端。
- 修复了网页已经收下设置的值，却报告没有接受的问题。
- 修复了文字打到和目标输入框同名的按钮上的问题。
- 修复了 Chrome 扩展页把 UCU 0.4.0 的扩展显示成 0.3.1 的问题。

## 0.4.0

Windows updates are installed by hand: download and run the new installer from the releases page.

- Added dragging between windows and between apps on Mac and Windows, such as a file from Finder or File Explorer into another app. UCU checks the target right before letting go and stops if you take over the mouse.
- Added pictures of web pages and real key presses in the agent's tabs, for charts, maps, online documents and pages that respond to keys. The tab is shown in a window of the agent's own behind yours.
- Added the names you gave your Chrome profiles. A new page opens in the profile you name, else in the one already open on that site.
- Added the browser extension's status to the UCU window, with a button that has your connected agent install or refresh it.
- Improved saving passwords from system password prompts: a password is kept only when the system clearly accepted it. When the result is unclear, nothing is saved or removed and you are asked to check the prompt.
- Improved one-time approvals: an approval covers only the action it was given for, and refusing an app or site withdraws its open requests.
- Fixed a password being filled in again after reconnecting to a system password prompt.
- Fixed opening a page that was already open in the tab you were looking at, which let the agent work in your tab.
- Fixed recordings being cut off by an update or by starting a second recording.
- Fixed the agent's browser window coming in front of yours when pressing keys on Windows, and Edge windows staying raised.
- Fixed File Explorer, the taskbar, Paint and system flyouts on Windows, and typing into Chrome with an input method.
- Fixed the Windows installer leaving UCU half replaced when a step failed, and uninstalling reporting success while folders were still left.

Windows 版需要手动更新，请从发布页下载并运行新版安装包。

- 添加了 Mac 和 Windows 上在窗口之间、应用之间拖动，例如把访达或资源管理器里的文件拖进另一个应用。松开前 UCU 会再核对一次目标，你接过鼠标时就停下。
- 添加了智能体标签页里的网页截图和真实按键，适用于图表、地图、在线文档和靠按键操作的网页。这个标签页放在你窗口后面、智能体自己的窗口里。
- 添加了 Chrome 用户资料的名字，就是你自己起的名字。新网页在你点名的资料里打开，没点名时在已经打开那个网站的资料里打开。
- 添加了 UCU 窗口里的浏览器扩展状态，以及让已接入的智能体安装或刷新扩展的按钮。
- 提升了系统密码框的密码保存：只有系统明确接受了密码才保存。结果不明时不保存也不删除，并请你核对弹框。
- 提升了一次性的同意：只对当时同意的那个操作有效；拒绝某个应用或网站时，它还没回答的请求一并撤回。
- 修复了重新连接后系统密码框被再次填入密码的问题。
- 修复了打开的网页正好是你正在看的标签页时，智能体在你的标签页里操作的问题。
- 修复了录制被更新或第二次录制打断的问题。
- 修复了 Windows 上按键时智能体的浏览器窗口跑到你窗口前面，以及 Edge 窗口一直留在前面的问题。
- 修复了 Windows 上资源管理器、任务栏、画图和系统弹出面板里的操作问题，以及用输入法在 Chrome 里打字的问题。
- 修复了 Windows 安装中途失败时 UCU 只换了一半，以及卸载后仍有文件夹没删掉却报告成功的问题。

## 0.3.1

Windows updates are installed by hand: download and run the new installer from the releases page.

- Added opening mail, phone, settings and other app links, such as `mailto:` and `tel:`, with the app registered for them. You are asked about that app.
- Improved opening local files: a web page or PDF on your computer opens only in a browser the agent names and you approved.
- Fixed replay acting on another document, folder or web page with the same title. Replay checks the document, the folder in File Explorer and the site and path of the page, and stops when it cannot tell.
- Fixed replay running a step twice when it had been retried during recording, and going on after a step whose result was uncertain.
- Fixed text added at the end of a long field being written twice on Mac.
- Fixed waiting for an element to disappear in a large window reporting it gone while it was still there.
- Fixed clicks by element number reaching another window of the same app on Windows.
- Fixed clicks landing beside the button in zoomed or nested embedded pages.
- Fixed links that open apps such as VS Code or Zoom on Windows being asked about as the default browser. You are now asked about the app that opens them.
- Fixed addresses with hidden control characters, `javascript:` or `file:` being opened by `open_url` without the right approval.
- Fixed two programs in one conversation overwriting each other's saved progress.
- Fixed the browser extension staying on an old version after an update. It now reloads, and UCU tells you when Chrome has turned it off.
- Fixed automatic updates on Mac stopping for good after one failed.
- Fixed a refusal for all apps being overridden by an earlier permission for one app.
- Fixed connecting Codex on Windows reporting success when its settings file could not be written, and replacing linked settings files instead of editing them.
- Fixed uninstalling on Windows stopping when settings could not be restored.
- Fixed text typed into a web page after a pause being kept in logs.

Windows 版需要手动更新，请从发布页下载并运行新版安装包。

- 添加了打开邮件、电话、系统设置和其他应用链接（例如 `mailto:`、`tel:`）的支持，由系统登记的应用打开，询问的也是那个应用。
- 提升了打开本机文件：电脑上的网页或 PDF 只在智能体指定、并且你同意过的浏览器里打开。
- 修复了回放作用到同名的另一份文稿、另一个文件夹或另一个网页的问题。回放会核对文稿、资源管理器里的文件夹和网页的网站与路径，无法确认时停下。
- 修复了录制时重试过的步骤在回放时执行两次，以及结果不明的步骤之后回放仍继续的问题。
- 修复了 Mac 上在长文本框末尾追加的文字被写入两次的问题。
- 修复了在大窗口里等待元素消失时，元素还在却报告已消失的问题。
- 修复了 Windows 上按编号点击时点到同一应用另一个窗口的问题。
- 修复了在缩放过或嵌套的嵌入页面里点偏到旁边的问题。
- 修复了 Windows 上打开 VS Code、Zoom 这类应用的链接时，询问的却是默认浏览器的问题。现在询问的是实际打开链接的应用。
- 修复了带隐藏控制字符、`javascript:` 或 `file:` 的地址未经正确授权就被打开的问题。
- 修复了同一对话里两段程序互相覆盖已保存进度的问题。
- 修复了浏览器扩展更新后仍停在旧版本的问题。现在会自动重新加载，Chrome 停用扩展时 UCU 会告诉你。
- 修复了 Mac 上一次更新失败后自动更新永久停止的问题。
- 修复了拒绝所有应用的设置被之前对单个应用的允许盖过的问题。
- 修复了 Windows 上接入 Codex 时设置文件写入失败仍报告成功，以及链接形式的设置文件被替换而不是修改的问题。
- 修复了 Windows 上无法还原设置时卸载中途停下的问题。
- 修复了网页里停顿后继续输入的文字被记进日志的问题。

## 0.3.0

Windows updates are installed by hand: download and run the new installer from the releases page.

- Added Windows support, with an installer for 64-bit Intel and AMD PCs. Tested on Windows 11.
- Added `run_script` on Mac and Windows. Agents can run several steps in one call, with loops, waits and checks.
- Added web pages to `run_script`. A program works in a tab you already have open, with what you filled in, or in a new one in the background.
- Added pages embedded from other sites. An agent reads them with the page, and asks you for their site before it clicks or types there.
- Added alerts, confirmations, prompts and leave questions of web pages: an agent reads them and answers from the background.
- Added `browser_show`, which goes on in Chrome's window where the page tools cannot, such as in a file panel.
- Improved the tab list: the tab you are looking at comes first, then the ones you used last.
- Improved work with several browsers: the tabs of every browser and profile with the extension are listed together, each with its browser, and a new page opens in the one you used last.
- Improved clicks in web pages: an agent is told what covers a button instead of clicking through it, and scrolls regions inside a page.
- Improved confirmation in web pages: Return in a form whose button sends or deletes asks like a click on it, and what changed while you were asked is left alone. A form is sent only if its field holds what was written.
- Improved speed on Mac and Windows: an agent opens the app you named in its first step, and UCU waits less between the steps of a program.
- Fixed disabled input fields being reported as filled when they had refused the input.
- Fixed single letter keys being intercepted by a Chinese input method on Mac.
- Fixed agent keys interrupting a word you are composing with Pinyin on Mac.
- Fixed clicks and text being sent again when a Mac app did not answer in time.
- Fixed an agent being able to reach an app set to Always Deny through permission for the whole screen.
- Fixed passwords that went on being typed after the focus left the password field, and characters pressed one key at a time being kept in the action log.
- Fixed double clicks and text with the real pointer and keyboard that went on after the window or the user's pointer had moved.
- Fixed clicks that hit another row when a list sorted itself just then, such as after renaming a folder in Finder.
- Fixed clicks and drags being reported as confirmed when they selected another row than the one meant, only moved the focus, or left dragged files where they were.
- Fixed opening a folder in Finder being reported as failed after it had opened.
- Fixed shortcuts that did nothing in a window on Mac about 30 seconds after the agent had left another window of the same app.
- Fixed send and delete buttons pressed by a later key of one series without the countdown.
- Fixed a misspelled key name, which may be a password, being repeated in the answer, the action log and recordings.
- Fixed typed keys, possibly a password, staying in action logs and recordings made by earlier versions. The first start removes them; a replay asks you to press them yourself.
- Fixed the name of an app you did not approve being told to an agent that looked for it by a window's title.
- Fixed operations that kept waiting after you set the app to Always Deny. They now stop as soon as the denial takes effect.
- Improved setting a control's value. UCU reads it back and reports when the app did not take it.
- Improved key press results. UCU reports which element had focus, or says that the app did not report one.

Windows 版需要手动更新，请从发布页下载并运行新版安装包。

- 添加了 Windows 版，提供适用于 64 位英特尔和 AMD 电脑的安装包。已在 Windows 11 上测试。
- 添加了运行程序工具。智能体能在 Mac 和 Windows 上一次执行多步操作，可以循环、等待和核对结果。
- 添加了在程序里操作网页。程序可以在你已经打开的标签页里接着做，保留你填好的内容，也可以在后台新开一个。
- 添加了对嵌入页面的支持。智能体能把它们和网页一起读取，要在里面点击、填写时，会先为那个网站询问你。
- 添加了对网页提示框、确认框、输入框和离开确认的支持，智能体能在后台读取并回答。
- 添加了换到 Chrome 窗口继续操作的工具，用于网页工具做不了的部分，例如选择文件的面板。
- 提升了标签页列表：你正在看的排第一，其余按你最近使用的时间排列。
- 提升了多个浏览器同时使用：所有装了扩展的浏览器和用户资料的标签页一起列出，并写明在哪个浏览器；新网页在你最近用的浏览器里打开。
- 提升了网页里的点击：按钮被挡住时，智能体会得知挡住的是什么，不会直接点过去；也能滚动网页里的一块区域。
- 提升了网页操作的确认：表单的按钮是发送、删除时，按回车提交也会像点击一样询问；等待期间有变化就不再操作。输入框里的内容和填入的一致才会提交。
- 提升了 Mac 和 Windows 上的操作速度：智能体第一步就能读取你说的应用，程序各步之间等待更短。
- 修复了停用的输入框拒绝输入时，仍报告已填入的问题。
- 修复了 Mac 上开着中文输入法时，按单个字母被输入法截住的问题。
- 修复了 Mac 上你正在打拼音时，智能体的按键插进组字的问题。
- 修复了 Mac 应用没有及时回应时，重复点击或输入的问题。
- 修复了智能体能借整个屏幕的授权操作已设为始终拒绝的应用的问题。
- 修复了焦点离开密码框后仍继续输入密码，以及逐个按下的字符记进操作记录的问题。
- 修复了使用真实鼠标和键盘时，窗口变了或你移动了鼠标，双击和打字仍继续的问题。
- 修复了列表正好在重新排序时点到别的行的问题，例如刚在访达里给文件夹改名之后。
- 修复了点击选中了别的行、拖动后只有焦点变化或文件仍在原处时，仍报告操作成功的问题。
- 修复了访达里文件夹已经打开，却报告打开失败的问题。
- 修复了 Mac 上智能体换到同一应用的另一个窗口约 30 秒后，快捷键失效的问题。
- 修复了一串按键里靠后的一次按下发送、删除按钮时，没有倒计时的问题。
- 修复了按键名写错时，回答、操作记录和录制里重复原文的问题；原文可能是密码。
- 修复了旧版本的操作记录和录制里留有逐个按下的字符的问题，其中可能有密码。新版第一次启动时会去掉；回放到这些步骤时，会请你自己按。
- 修复了智能体按窗口标题寻找应用时，你没有同意，回答仍说出应用名称的问题。
- 修复了把应用设为始终拒绝后，正在等待的操作仍继续等待的问题。拒绝生效后会立即停下。
- 提升了设值结果的准确性。UCU 会读回核对，并在应用没有接受新值时说明。
- 提升了按键反馈。UCU 会说明当时哪个元素有焦点，或说明应用没有报告焦点。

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
