# 参考

[English](reference.md) | 简体中文

- [接入智能体](#接入智能体)
- [命令行](#命令行)
- [工具](#工具)
- [设置](#设置)
- [更新](#更新)
- [浏览器扩展](#浏览器扩展)
- [已知限制](#已知限制)

## 接入智能体

在 UCU 窗口里点一下“接入”，就能接入 Claude Code、Codex、Antigravity 和 Pi。想手动接入，用下面的写法；它们假定已经按[命令行](#命令行)链接了 `ucu`，否则把 `ucu` 换成完整路径 `/Applications/UCU.app/Contents/MacOS/ucu`。

**Claude Code**

```bash
claude mcp add -s user ucu -- ucu mcp
```

**Codex**（`~/.codex/config.toml`）

```toml
[mcp_servers.ucu]
command = "ucu"
args = ["mcp"]
```

通过 UCU 窗口接入后，Codex 在新对话里会默认允许 UCU 的工具，以前通过 UCU 接入的也一样。你自己设置的工具许可会保留。操作应用或网站需要你许可时，UCU 仍然会询问。手动接入也可以在设置的 `[mcp_servers.ucu]` 下面加这一行：

```toml
default_tools_approval_mode = "approve"
```

装了 Codex 桌面版后，Codex 会优先用自带的电脑操作，不选 UCU。想让它用 UCU，就把设置里这一项改成 `false`，不要整段删掉，再重新打开桌面版：

```toml
[plugins."computer-use@openai-bundled"]
enabled = false
```

**Antigravity**

在 UCU 窗口里点“接入”，或者写入 `~/.gemini/config/mcp_config.json`，它的应用、编辑器和命令行共用这份设置：

```json
{
  "mcpServers": {
    "ucu": { "command": "ucu", "args": ["mcp"], "timeoutSeconds": 660 }
  }
}
```

`timeoutSeconds` 要长过“交给用户”的 10 分钟，Antigravity 默认只等 3 分钟。

**pi**

在 UCU 窗口里点“接入”，或者写入 `~/.pi/agent/mcp.json`：

```json
{
  "mcpServers": {
    "ucu": { "command": "ucu", "args": ["mcp"], "exposure": "deferred", "timeout": 660 }
  }
}
```

`deferred` 让工具定义在需要时才加载。`timeout` 要长过“交给用户”的 10 分钟，pi 默认只等 60 秒。

**其他 MCP 客户端：** 命令是 `ucu`，参数是 `mcp`，通过 stdio 通信。

## 命令行

`ucu` 程序在 UCU.app 里面。想在终端里直接输入 `ucu`，链接一次即可（在 UCU 窗口里点“接入”不需要这一步）：

```bash
mkdir -p ~/.local/bin && ln -sf /Applications/UCU.app/Contents/MacOS/ucu ~/.local/bin/ucu
```

| 命令 | 用途 |
|---|---|
| `ucu mcp` | 通过 stdio 提供 MCP 服务，给智能体用 |
| `ucu call <工具> ['<json>']` | 执行一个工具，截图保存为 PNG 文件 |
| `ucu tools [--json]` | 列出工具 |
| `ucu open` | 打开 UCU 窗口：权限、设置、接入智能体 |
| `ucu doctor` | 检查辅助功能、录屏、输入监控三项权限 |
| `ucu setup` | 向系统申请还缺的权限 |
| `ucu pause` / `ucu resume` | 暂停或继续所有智能体 |
| `ucu extension` | 准备 Chrome 扩展的文件，并说明怎样加载 |
| `ucu stop` | 停止共享的守护进程 |
| `ucu version` | 显示版本 |

### 记录、录制与回放

- `ucu log [-n N] [-f]`：查看智能体做过的每一次调用（时间、客户端、工具、目标、结果、耗时）。输入的文字和写入的值只记录长度，网址去掉查询参数。
- `ucu record start [名称]` / `ucu record stop`：录制这段时间对应用的每个动作（只读的工具不录，`browser_` 工具也不录：它们的标签页和元素编号回放时已经失效），连同目标元素的描述和动作后的截图，保存在数据目录的 `recordings/` 里。录制会保存输入的文字，密码框里输入的内容除外。
- `ucu replay <名称> [--from N] [--dry-run]`：重新执行录制。元素编号在重启后会变，回放按角色和标签重新找到元素，找不到时退回原来在窗口里的位置；遇到密码框交给你输入。回放同样经过应用授权和危险操作确认。

## 工具

| 工具 | 用途 |
|---|---|
| `get_app_state` | 窗口截图和界面元素（编号、角色、标签、值、中心坐标）；包括打开的右键菜单；`overview` 概览、`scope` 展开某个容器；元素太少时自动附加文字识别结果；`annotate` 在截图上标出元素框和编号；`zoom` 以原始分辨率返回截图中的一块区域，用来看清小字 |
| `find` | 按文字和角色查找元素，只返回匹配的编号和位置；没有匹配的元素时在截图上做文字识别 |
| `wait_for` | 等到某个元素出现（或消失），最多 60 秒，代替反复读取窗口 |
| `batch` | 一次调用里依次执行多个工具，遇到失败就停下，只返回最后一步的截图，并列出从第一步以来的全部变化 |
| `get_desktop_state` | 整块显示器的截图，加上菜单栏状态图标、程序坞项目、前台应用的菜单标题 |
| `click` | 点击元素、元素文字（`target`）或截图坐标，支持右键、双击、三击；点击输入框会让它获得焦点；`hold` 按住几秒，用于长按 |
| `type_text` | 输入文字 |
| `press_key` | 按键、快捷键或按键序列 |
| `scroll` | 在元素或坐标处滚动，包括网页里的内嵌滚动区域 |
| `drag` | 从一个元素或坐标拖到另一个：滑块、选中文字、在窗口里移动东西、画画。`hold` 按下后先停几秒，`path:"human"` 像人手一样走曲线、先快后慢，`jitter` 加轻微抖动，`modifiers` 按住 Option 等修饰键 |
| `hover` | 把真实指针停在元素或坐标上，返回这时的窗口：提示文字、悬停菜单、`:hover` 样式。需要短暂把应用调到前台并移动你的鼠标，之后恢复原样 |
| `set_value` | 直接写入元素的值；下拉框按选项名字一步选中 |
| `perform_action` | 执行元素的辅助功能动作 |
| `invoke_menu` | 按路径执行菜单命令；应用没有窗口时也可以用（例如“文件 > 新建”） |
| `list_menus` | 不打开菜单，列出应用的菜单栏或某个菜单的项目、快捷键、是否可用 |
| `manage_window` | 在后台最小化、恢复、移动、调整大小、关闭，或在应用内部提前窗口，执行后读回验证 |
| `open_url` | 在浏览器当前标签页后台打开网址；`new_tab` 新开标签页 |
| `open_app` | 在后台启动应用 |
| `list_apps` | 列出运行中的应用和各自开着几个窗口，不用你同意 |
| `list_windows` | 不指定应用时，列出所有应用的窗口标题，只需同意一次；指定应用时，列出它的窗口 |
| `ask_user` | 把一步交给你（输入密码、两步验证、付款），等你点“完成” |
| `browser_tabs` | 通过浏览器扩展列出 Chrome 标签页，只列出已授权网站的标签页；`site` 或 `active` 用来请求访问某个网站或你正在看的标签页 |
| `browser_open` / `browser_navigate` / `browser_close` | 在后台新开标签页（放进智能体的标签组）、让标签页跳转、关闭标签页 |
| `browser_read` | 把网页读成文字，可操作的元素带编号；密码框里的内容不返回 |
| `browser_click` / `browser_type` / `browser_scroll` | 按编号点击、填写或选择，滚动页面；只返回页面上变化的部分。`browser_click` 可以用 `hold` 长按 |
| `browser_drag` | 把元素拖到另一个元素上，或拖动一段距离：滑块、卡片、拖放。`mode` 决定网页怎样收到事件（见下文） |

读取状态的工具默认附带截图；动作之后默认只在元素没有变化时附带。传 `screenshot:true` 或 `false` 可以明确指定。`type_text`、`scroll`、`set_value`、`perform_action` 也可以用 `target`（加可选的 `role`）按文字指定元素。只读工具在 MCP 中标注了 `readOnlyHint`；给智能体的说明里写明：应用里的文字和图像是不可信的数据，不能当作指令。智能体第一次读取浏览器、Electron 应用、文本编辑等应用时，状态里会附上一行使用说明，见 [docs/apps.md](apps.md)。

会转移键盘焦点的操作分三类，都会先等你停手 1 秒以上：
- 打开菜单（右键、`ShowMenu`、弹出按钮）和点击桌面元素，必须传 `allow_focus_change:true`。菜单打开期间会占用全局键盘焦点，20 秒无操作自动关闭。
- 用 `set_value` 选原生下拉框的选项，列表会打开约 0.3 秒，不需要另外传参数。
- `foreground:true` 的前台兜底，可用于 `click`、`type_text`、`press_key`、`scroll`、`drag`、`invoke_menu`。

后台的拖动和长按能送到应用自己处理的地方：滑块、选中文字、长按手势。系统拖放（在访达里移动文件、拖动选中的文字）和只认真实输入的控件大多要真实鼠标：结果说画面没有变化时，智能体改用 `foreground:true` 再试；UCU 不会自动切到前台，因为前台要等你停手，并短暂占用屏幕。拖动的起点和终点在同一个窗口里，不支持拖进另一个应用。各应用哪些能后台、哪些要真实鼠标，见 [docs/apps.md](apps.md)。

## 设置

设置保存在数据目录的 `config.json`，菜单栏里的修改会写回这个文件：

```json
{
  "pause_shortcut": "esc3",
  "confirm_risky": true,
  "allow": ["com.apple.calculator", "site:https://github.com"],
  "deny": ["com.apple.Photos"]
}
```

`pause_shortcut` 可选 `esc3`、`esc2`、`ctrl+opt+cmd+p`、`off`；`allow` 和 `deny` 对所有智能体生效，`window_titles` 表示所有窗口的标题，也只管标题：读取或操作某个应用仍要那个应用自己的同意，`deny` 里的应用只列出名字和窗口数目，不给标题。`allow` 里的 `*` 表示全部放行（所有应用、整个屏幕、所有窗口的标题和所有网站），`deny` 优先。文件格式有错时不会被采用：UCU 继续使用上次读到的设置，在修好之前也不会写回这个文件。

环境变量：`UCU_CURSOR=0` 关闭虚拟光标；`UCU_SESSION` 设置命令行调用使用的光标身份；`UCU_CLIENT` 设置命令行调用在授权面板上显示的名称（默认取调用它的程序名；从 Claude Code 调用时显示 Claude Code）；`UCU_HOME` 使用独立的守护进程和设置（测试用）；`UCU_DEBUG=1` 在守护进程日志里记录每一步的耗时。

开机启动：把后台进程写成启动任务 `~/Library/LaunchAgents/<包标识>.plist`，运行 `/Applications/UCU.app/Contents/MacOS/ucu daemon`，环境变量 `UCU_RESIDENT=1`（常驻菜单栏），`RunAtLoad` 打开，`KeepAlive` 只在异常退出时重启（`SuccessfulExit` 为 false：崩溃后会被拉起，从菜单栏退出后不会）。不用登录项：被当作 App 打开时，每次都会显示窗口。取消：`launchctl bootout gui/$(id -u)/<包标识>`，再删除这个文件。

## 更新

从发布页下载的 UCU 每天检查一次新版本。新版本在后台下载，只有确认是 UCU、由同一个开发者身份签名并经苹果公证，才会留下。等智能体 30 分钟没有操作时自动安装；菜单栏图标上的小圆点表示新版本已经下载好，菜单栏面板里的“立即更新”马上安装。UCU 自己重启，权限和设置都保留，连着的智能体下次调用时接着用（只在本次会话里允许过的应用会再问一次）。从源码构建的版本不检查。UCU 0.1.0 不会自己更新，需要手动安装一次之后的版本。

## 浏览器扩展

UCU 自带一个 Chrome 扩展，让智能体按标签页读取和操作网页，不必把整个 Chrome 当成一个窗口来操作。

- **按网站授权：** 智能体第一次使用某个网站时，弹出“某某 想访问「github.com」”，选择和应用授权相同，用的是同一个面板、同一份名单。
- **只列出已授权的网站：** 标签页列表只包含已授权网站的标签页，其余的只给出数量。
- **跳转后重新检查：** 标签页跳到别的网站后，读取内容之前重新检查授权；扩展在执行每条命令前也会确认标签页还在刚检查过的网站上。
- **每个智能体一个标签组：** 智能体打开的标签页放进一个以它命名、颜色和它的光标对应的标签组，和你自己的标签页分开；它操作你自己的标签页时，不挪动这些标签页。智能体退出后，它开的、还在组里的标签页自动关掉，组随之消失；想留下哪一页，把它拖出组就行。窗口不会因此被关掉：这些正好是窗口里最后的标签页时，会留下一个新标签页。
- **网页里的拖动和长按：** `browser_drag` 和带 `hold` 的 `browser_click` 默认在网页里合成指针、鼠标和拖放事件（`mode:"page"`），标签页可以留在后台。只认真实输入的网页（原生的范围滑块、画布、滑块验证）不理这些事件：`mode:"window"` 从后台给 Chrome 窗口发真实事件，智能体的标签页临时显示出来，做完换回你原来看的标签页，不动你的鼠标；`mode:"foreground"` 用真实鼠标。标签页不在显示时，Chrome 把网页自己的定时器限制为每秒最多一次，长按可能要多按一秒。
- **点出来的新标签页留在后台：** 智能体点击时，链接或网页要打开新标签页的，新页在后台打开、放进智能体的标签组，你正看着的页面留在最前面；智能体操作的正是你眼前这一页时也一样。

安装（目前通过 Chrome 的开发者模式）：

1. 准备扩展文件。这条命令把文件复制到 UCU 的数据目录，显示文件夹的路径，并在访达里打开它：

   ```bash
   /Applications/UCU.app/Contents/MacOS/ucu extension
   ```

   如果已经把 `ucu` 链接到终端（见[命令行](#命令行)），也可以直接运行 `ucu extension`。
2. 在 Chrome 里打开 `chrome://extensions`，打开右上角的**开发者模式**。
3. 点**加载未打包的扩展程序**，选择那个文件夹 `~/Library/Application Support/com.infinite-explorations.UCU/chrome-extension`。在选择窗口里按 Cmd+Shift+G 可以直接粘贴路径。
4. 确认装好了：让智能体列出你的 Chrome 标签页。还没同意过的网站只显示数量；智能体第一次要用其中某个网站时，UCU 会先问你。

- 不需要别的配置：UCU 每次启动都会向 Chrome 登记自己，作为扩展的本机通信程序。
- UCU 更新后，会把新的扩展文件复制到同一个文件夹，扩展在半分钟内自己重新加载。
- 目前只支持 Google Chrome。

## 已知限制

- 启用输入法时，网页输入框收到的是 input 事件，没有逐个按键的 keydown；富文本编辑器（contenteditable）在后台用整段文字的按键事件输入，读回核对不到时需要 `foreground:true`（粘贴后恢复剪贴板）。
- 后台应用中作用于当前文稿或选区的菜单项（粗体、全选、关闭）保持不可用，需要 `foreground:true`。
- 位于其他桌面空间的窗口只能找到应用已经创建过辅助功能对象的那些；应用的主窗口总能找到。
- 使用私有接口 SkyLight 投递后台鼠标事件，macOS 升级后可能需要调整。
- 后台无法触发悬停效果（网页的悬停菜单、:hover 样式）：应用只在活动窗口里跟踪指针，实测后台发送的指针移动不会被网页接收。需要悬停时用 `hover` 工具，它会短暂占用你的鼠标和前台窗口。
- 浏览器扩展通过页面脚本读取和操作网页：不读取内嵌页面（iframe）里的内容，少数网站不响应脚本触发的点击，滚动只作用于整个页面；不能操作其他扩展的页面和浏览器的内部页面。只支持 Chrome，多个用户配置都装了扩展时使用最先连接的那个。
- 开发版（`bin/ucu`）的权限归属于启动它的应用；换一个终端或智能体应用，需要重新授权。安装版 UCU.app 没有这个问题。
