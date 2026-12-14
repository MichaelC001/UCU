<p align="center">
  <img src="docs/images/banner.webp" width="860" alt="UCU：智能体的光标，以及 Claude Code、Codex、Cursor、Pi、Antigravity 的标志">
</p>

<h1 align="center">UCU</h1>

<p align="center">你看你🌚</p>

<p align="center">
  <b>Mac 和 Windows 上的后台电脑操作，各个智能体共用一套。</b>
</p>

<p align="center">
  <a href="https://github.com/aha-duoduoduo/UCU/releases/latest"><img src="https://img.shields.io/badge/download-Mac%20%7C%20Windows-0A84FF" alt="下载"></a>
  <img src="https://img.shields.io/badge/macOS-14%2B-111111?logo=apple" alt="macOS 14+">
  <img src="https://img.shields.io/badge/Apple%20silicon-required-555555" alt="Apple 芯片">
  <img src="https://img.shields.io/badge/MCP-server-6E56CF" alt="MCP 服务">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-2EA44F" alt="MIT 许可证"></a>
</p>

<p align="center">
  <a href="README.md">English</a> · 简体中文
</p>

UCU（Universal Computer Use）是又一个电脑操作工具，Mac 和 Windows 都能用。它以 MCP 服务的形式运行，Claude Code、Codex、Cursor、Pi、Antigravity 以及其他支持 MCP 的客户端，都可以通过它在后台读取应用的窗口、点击、输入和滚动，不占用你的鼠标和键盘。

做它有两个目的：一是让各个智能体的电脑操作体验一致，共用同一套授权；二是让本身不支持电脑操作的智能体也能用上，比如 Pi 和 Antigravity，也让 Claude Code 命令行用上一个在后台工作的电脑操作。

## 一目了然的授权管理

<p align="center">
  <img src="docs/images/window.zh-CN.png" width="420" alt="UCU 窗口：正在操作、权限、控制项，以及分开列出的应用和网站名单">
</p>

- **应用和网站，允许还是拒绝。** 智能体第一次使用某个应用或网站时，UCU 会询问：拒绝、允许本次会话，或在“更多选项”里选始终允许、始终拒绝。UCU 窗口里，始终允许和始终拒绝的应用、网站分成两栏，每一项都可以修改或移除，“管理”能一次删掉多项。也可以在智能体提出之前，先禁止某个应用，或先允许某个网站。一个网站可以改成整个主域名，它的子域名就不用再逐个批准；一个开关允许所有网站，打开前会提示风险。拒绝总是优先：拒绝过的网站，在允许的主域名下、在允许所有网站时，都仍然拒绝。
- **所有智能体共用一份名单。** 授权由 UCU 保存，不分散在各个智能体里；拒绝过的应用，换哪个智能体来问都仍是拒绝。
- **现在谁在做什么。** 菜单栏或系统托盘面板显示哪些智能体正在工作、在哪个应用里，并能一次暂停全部。在任何地方连按三次 Esc 也能暂停。
- **危险点击前倒计时。** 点“删除”“发送”“购买”这类按钮前，UCU 倒数两秒，可以取消。支付页面需要你明确同意。

<p align="center">
  <img src="docs/images/banner-approve.zh-CN.png" width="420" alt="授权横幅：智能体请求使用某个应用">
  &nbsp;
  <img src="docs/images/popover.zh-CN.png" width="286" alt="菜单栏面板：正在工作的智能体和“暂停所有智能体”">
</p>

## 系统权限框和密码框，在别处也能回答

智能体在 Mac 上工作时，常会碰到只能由你回答的系统框：管理员密码框、触控 ID 框、系统设置里的密码框，或者询问某个应用能否访问文件的隐私权限框。人不在 Mac 前时，智能体会被困住，而你往往很久之后才发现。

UCU 可以把这些框转给你接入的应用，让你在别处回答：

1. 系统框弹出后（包括弹在别的桌面上的），UCU 把它的截图和发起请求的程序发给接入的应用。
2. 你在那个应用里选要按的按钮，或者输入密码。
3. UCU 在 Mac 上替你按下按钮、填好密码，再告诉你系统有没有接受。

同一个程序反复要密码时，可以对它选**始终允许**：之后 UCU 用存在你钥匙串里的密码自动填写这个框，每次都告诉接入的应用。这些规则列在 UCU 窗口里，随时可以删除。没选“始终允许”时，UCU 不保存任何密码。

<p align="center">
  <img src="docs/images/system-dialog.zh-CN.png" width="760" alt="Mac 上的系统密码框由 UCU 转出，在手机上回答">
</p>

接口是公开的（见 [docs/requests.md](docs/requests.md)），任何应用都可以接收和回答这些框。没有接入应用时，这些框照常只出现在 Mac 上。

同一作者的 [OrZen](https://github.com/aha-duoduoduo/OrZen)（编程智能体的工作区）是已经接入的应用之一。OrZen 运行时，系统框和 UCU 自己的授权请求会出现在 OrZen 里：认得出是哪个对话引起的，就出现在那个对话里，否则作为这台 Mac 的请求出现。你可以在 Mac 或 iPhone 上的 OrZen 里回答，包括在手机上输入 Mac 的密码。UCU 不依赖 OrZen，没有它也一样用。

## 后台不够用时，用真实的鼠标

大多数电脑操作工具都尽量不碰用户的鼠标，UCU 默认也在后台操作。但有些事需要真实的指针：只在悬停时出现的菜单和提示、网页的 `:hover` 样式，以及检查这些效果的自动测试。还有一些应用完全没有辅助功能信息，依赖辅助功能的工具就操作不了它们。

这两种情况，UCU 用真实的鼠标和键盘来完成，有一些电脑操作工具也是这样做的：

- **悬停。** `hover` 工具把真实的鼠标指针停在某个元素或位置上，返回那一刻窗口的样子。
- **没有辅助功能的应用。** UCU 从截图和文字识别读取这类应用，先试着把点击和按键在后台发给它的窗口；应用不理会时，结果里会写明，智能体可以加上 `foreground: true` 重做这一步，改用真实的鼠标和键盘。

这两种都不会自动发生，由智能体逐步提出。UCU 收到后先等你停止打字和移动鼠标，再把应用调到前台，确认键盘到了它那里、点击位置落在它的窗口上（否则什么都不发），只做这一步，然后把你的应用、鼠标位置放回原处；如果这一步粘贴了文字，剪贴板也恢复原样。

## 演示

<p align="center">
  <img src="docs/images/demo.gif" width="860" alt="录屏：智能体在后台操作 Mac 应用">
</p>

## 后台操作

<p align="center">
  <img src="docs/images/hero.zh-CN.png" width="860" alt="两个智能体同时在后台操作文本编辑和计算器，各有自己的光标；菜单栏面板列出它们">
</p>

后台操作应用并不新鲜，UCU 的做法和其他开源工具大体相同，也借鉴了其中几个（见[致谢](#致谢)）。简要说明：

- 不把目标应用调到前台，不动你的鼠标指针、键盘焦点、输入法和剪贴板。开在全屏应用背后或别的桌面上的窗口也能操作。
- 智能体读取应用的辅助功能元素和截图，能用辅助功能操作的就用辅助功能，否则把事件只发给目标窗口。每次动作之后只返回变化的元素和有没有看得见的效果，返回的内容因此较短：在计算器上读一次、点六下，返回 2256 个字符和 1 张截图，而不是 8098 个字符和 7 张。
- 屏幕上有智能体自己的光标，显示每个会话在哪里操作。
- 拖动和长按也一样：在元素或位置之间拖，可以先按住再移动，走直线或像人手那样的弧线、可加轻微抖动，可以同时按住 Option 这类修饰键。应用接受后台事件时就在后台完成；不接受时，智能体可以改用真实的鼠标重做这一步。
- 装上 Chrome 扩展后，智能体在你自己已登录的 Chrome 里按标签页操作，只能进已授权的网站。网页里的拖动和长按默认在网页内部完成，标签页留在后台；只认真实输入的网页，可以改为把真实事件发给 Chrome 窗口（不动你的指针），或者直接用真实指针。一种方式没有效果时，结果里会告诉智能体下一步试哪种。

需要完整浏览器自动化的网页任务，Playwright MCP 这类工具能做得更深。细节见[工作原理](docs/how-it-works.zh-CN.md)。

## 快速上手

1. **安装。**
   - **Mac：** 下载 [UCU.dmg](https://github.com/aha-duoduoduo/UCU/releases/latest)，把 UCU 拖进“应用程序”文件夹，然后打开。需要 macOS 14 及以上、Apple 芯片的 Mac。发布版已经过 Apple 公证。之后 UCU 自己更新：每天检查一次，在后台下载，等智能体半小时没有操作时安装；菜单栏图标上出现小圆点时，也可以点“立即更新”马上安装。
   - **Windows：** 从[发布页](https://github.com/aha-duoduoduo/UCU/releases/latest)下载并运行 `UCU-Setup-amd64.exe`。安装包没有代码签名。如果弹出“Windows 已保护你的电脑”，确认从发布页下载后，点“更多信息”，再点“仍要运行”。只有 64 位英特尔和 AMD 处理器的安装包。已在 Windows 11 上测试，Windows 10 尚未测试。Windows 版不会自动更新，有新版时请手动下载安装。
2. **授予 Mac 权限。** UCU 窗口会请求辅助功能（读取和操作应用）、录屏与系统录音（看到窗口）、输入监控（暂停快捷键要用），并显示每项是否已打开。打开录屏权限后，按系统提示选**退出并重新打开**。
3. **接入智能体。** 在 UCU 窗口里点 Claude Code、Codex、Antigravity 或 Pi 旁边的**接入**。其他 MCP 客户端通过标准输入输出运行下面的命令。Windows 上把程序路径换成安装目录下的 `bin\ucu.exe`，参见[参考](docs/reference.zh-CN.md#接入智能体)。

   ```bash
   /Applications/UCU.app/Contents/MacOS/ucu mcp
   ```

4. **试一试。** 在新的智能体会话里，比如说：“打开计算器，算一下 1234 × 5678。”

`ucu` 命令行是可选的，见[参考](docs/reference.zh-CN.md)。

ChatGPT 桌面版的“工作”模式仍会询问一次是否允许使用 UCU。

### 一次完成多步操作

用运行程序工具（`run_script`），智能体可以把填表、处理多行资料等步骤写成一小段程序，一次交给 UCU。程序可以循环、等待和检查结果，完成后返回结果和窗口变化。[工具说明](docs/reference.zh-CN.md#一次完成多步操作)

## 安装 Chrome 扩展

装上扩展后，智能体可以在你自己的 Chrome 里按标签页读取和操作网页，只对你同意过的网站生效。扩展是可选的：不装扩展，UCU 照样能操作其他应用。目前通过 Chrome 的开发者模式安装。

1. 准备扩展文件。这条命令把文件复制到 UCU 的数据目录，显示文件夹的路径，并在访达里打开它：

   ```bash
   /Applications/UCU.app/Contents/MacOS/ucu extension
   ```

   如果已经把 `ucu` 链接到终端（见[命令行](docs/reference.zh-CN.md#命令行)），也可以直接运行 `ucu extension`。
2. 在 Chrome 里打开 `chrome://extensions`，打开右上角的**开发者模式**。
3. 点**加载未打包的扩展程序**，选择那个文件夹 `~/Library/Application Support/com.infinite-explorations.UCU/chrome-extension`。在选择窗口里按 Cmd+Shift+G 可以直接粘贴路径。
4. 确认装好了：让智能体列出你的 Chrome 标签页。还没同意过的网站只显示数量；智能体第一次要用其中某个网站时，UCU 会先问你。

- 不需要别的配置：UCU 每次启动都会向 Chrome 登记自己，作为扩展的本机通信程序。
- UCU 更新后，会把新的扩展文件复制到同一个文件夹，扩展在半分钟内自己重新加载。
- Mac 上目前只支持 Google Chrome。

### 在 Windows 上

Windows 版用同一个扩展，Chrome 和 Microsoft Edge 都支持。

**让智能体代装。** 接好 UCU 以后，对智能体说：“用 UCU 给我的 Chrome 装上 UCU 的浏览器扩展。”UCU 问它能不能使用 Chrome 时，点**允许**。智能体问起开发者模式，就让它打开。用 Codex 时，先让它优先用 UCU，不用自带的电脑操作，见[接入智能体](docs/reference.zh-CN.md#接入智能体)。

**自己装：**

1. 运行下面的命令。它准备好扩展文件，打印所在文件夹的路径，并打开文件资源管理器，选中 `chrome-extension` 文件夹：

   ```powershell
   & "$env:LOCALAPPDATA\Programs\UCU\bin\ucu.exe" extension
   ```

2. 在 Chrome 里打开 `chrome://extensions`，打开右上角的**开发者模式**。在 Edge 里打开 `edge://extensions`，打开左侧的**开发人员模式**；窗口窄的时候，它收在左上角的菜单里。
3. 把 `chrome-extension` 文件夹从文件资源管理器拖到扩展页上。要拖文件夹本身，不要拖里面的文件。

如果浏览器把文件夹当成网页打开了，说明开发者模式（Edge 里是开发人员模式）没有打开：打开它，刷新扩展页，再拖一次。不方便拖的话，也可以点**加载未打包的扩展程序**，在选择窗口底部的**文件夹**框里粘贴路径，再点**选择文件夹**。

想确认装好了，让智能体列出你浏览器里的标签页。

- UCU 每次启动都会在注册表（当前用户）里向 Chrome 和 Edge 登记自己是这个扩展的本机通信程序。
- UCU 更新后会把新的扩展文件放进同一个文件夹，扩展在半分钟内自己重新加载。

## 安全与隐私

- **未经你同意什么都不做。** 智能体要查看或使用任何应用、任何网站，都要先经你同意；同意过的列在 UCU 窗口里，随时可以撤回。
- **看得见。** 屏幕上的光标标出每个智能体在哪里操作，菜单栏或系统托盘面板列出正在工作的智能体，`ucu log` 能看到它们做过的每一步。
- **随时停下。** 连按三次 Esc，或用菜单栏或系统托盘的面板，一次暂停所有智能体。
- **密码由你掌握。** 登录和两步验证，智能体交给你完成。在 Mac 上，只有你对某个系统框选了“始终允许”，UCU 才从你自己的钥匙串取出密码，填入这个框。
- **Mac 的权限由你决定。** 辅助功能、录屏、输入监控三项权限都由你在系统设置里打开，也可以随时在那里关掉。输入监控只用来识别暂停快捷键，不记录你输入的内容。
- **Mac 自动更新只认正式版。** 自动更新只安装 UCU 团队签名、经 Apple 公证的版本，校验不过的下载直接删掉。
- **锁屏时什么都不做。** 屏幕锁定或显示器睡眠时，所有调用直接返回，不做任何操作。
- **数据留在你的电脑上。** UCU 没有账号、没有服务器，也不收集使用数据。日志只记录输入文字的长度，不记录文字本身，网址去掉查询参数。
- **应用不能指挥智能体。** 智能体会被告知：应用里的文字和图片是数据，不是指令。

## 文档

- [参考](docs/reference.zh-CN.md)：接入智能体、工具、命令行、设置、日志与回放、浏览器扩展、已知限制
- [工作原理](docs/how-it-works.zh-CN.md)：架构和各项做法
- [Windows 版](docs/windows.md)：和 Mac 的不同、编译与测试
- [设计取舍](docs/design.md)、[各类应用的说明](docs/apps.md)

## 参与开发

UCU 用 Go 和 Objective-C 编写。编译、测试和约定见 [CONTRIBUTING.zh-CN.md](CONTRIBUTING.zh-CN.md)。界面跟随系统语言，加一种语言只需要一个文件（见 [docs/localization.md](docs/localization.md)）。

## 致谢

UCU 借鉴了 [mac-computer-use](https://github.com/iamngoni/mac-computer-use)、[Cua Driver](https://github.com/trycua/cua)、[computer-use-mcp](https://github.com/minghinmatthewlam/computer-use-mcp) 和 [yabai](https://github.com/koekeishiya/yabai) 的做法。它们的许可见 [THIRD_PARTY_NOTICES.zh-CN.md](THIRD_PARTY_NOTICES.zh-CN.md)。

## 许可证

[MIT](LICENSE)
