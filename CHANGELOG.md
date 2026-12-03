# Changelog

Each release's notes, newest first. `scripts/release.sh --publish` uses the section of the version it publishes. The format is described (in Chinese) in [docs/release.md](docs/release.md).

## 0.2.0

UCU 0.1.0 cannot update itself: download this release once by hand. From this release on, UCU updates itself.

- Added automatic updates: UCU checks for a new release once a day, downloads it in the background and installs it once no agent has worked for 30 minutes. A dot on the menu bar icon shows that one is ready, and Update Now installs it at once.
- Added: the Chrome extension reloads itself when UCU updates it, with no trip to the Extensions page.
- Added drags and long presses: drag between elements or points, wait before moving, a straight or human-like path, optional jitter, modifier keys held; click can hold for a set time. Both work in the background where the app accepts it, and with the real pointer where it does not.
- Added drags and long presses in Chrome pages: events made in the page (the tab can stay in the background), real events sent to the Chrome window without moving your pointer, or the real pointer. When the background way has no effect, the result tells the agent which way to try next.
- Added Manage to the Apps and Websites list in the main window: select several entries and remove them at once.
- Fixed foreground clicks and drags in Chrome, which always reported that Chrome did not come forward.
- Fixed selecting text by dragging in the background after the same app had been used in the foreground.
- Improved build and test times: worktrees share the build cache and test apps are built once.

UCU 0.1.0 不会自己更新：请手动下载安装一次这个版本，之后的版本会自动更新。

- 添加了自动更新：UCU 每天检查一次新版本，在后台下载，等智能体 30 分钟没有操作时自动安装。菜单栏图标上的小圆点表示新版本已经下载好，点“立即更新”马上安装。
- 添加了 Chrome 扩展自动重新加载：UCU 更新后扩展自己重新加载，不用再去扩展管理页刷新。
- 添加了拖动和长按：可以在元素或坐标之间拖动，按下后先停一会儿，走直线或像人手一样的路径，可选轻微抖动，可按住修饰键；点击可以按住一段时间。应用接受后台操作时在后台完成，不接受时改用真实鼠标。
- 添加了 Chrome 网页里的拖动和长按：在网页里模拟事件（标签页可以留在后台）、不动鼠标地给 Chrome 窗口发真实事件，或用真实鼠标。后台方式没有效果时，结果会告诉智能体下一步换哪种方式。
- 添加了主窗口“应用和网站”列表的“管理”：可以多选，一次删除多条授权。
- 修复了 Chrome 上前台点击和拖动总是报告“Chrome 没有切到前面”的问题。
- 修复了同一个应用用过前台方式后，后台拖选文字不起作用的问题。
- 提升了编译和测试速度：各工作目录共用编译缓存，测试用的小应用只编译一次。

## 0.1.0

- Added background computer use for macOS, shared by every agent you use, as an MCP server.

- 添加了 macOS 的后台电脑操作，以 MCP 服务的形式供各家智能体共用。
