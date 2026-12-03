# Changelog

Each release's notes, newest first. `scripts/release.sh --publish` uses the section of the version it publishes. The format is described (in Chinese) in [docs/release.md](docs/release.md).

## 0.2.0

UCU 0.1.0 cannot update itself: download this release once by hand. From this release on, UCU updates itself.

- Added automatic updates: UCU checks for a new release once a day, downloads it in the background and installs it once no agent has worked for 30 minutes. A dot on the menu bar icon shows that one is ready, and Update Now installs it at once.
- Added: the Chrome extension reloads itself when UCU updates it, with no trip to the Extensions page.

UCU 0.1.0 不会自己更新：请手动下载安装一次这个版本，之后的版本会自动更新。

- 添加了自动更新：UCU 每天检查一次新版本，在后台下载，等智能体 30 分钟没有操作时自动安装。菜单栏图标上的小圆点表示新版本已经下载好，点“立即更新”马上安装。
- 添加了 Chrome 扩展自动重新加载：UCU 更新后扩展自己重新加载，不用再去扩展管理页刷新。

## 0.1.0

- Added background computer use for macOS, shared by every agent you use, as an MCP server.

- 添加了 macOS 的后台电脑操作，以 MCP 服务的形式供各家智能体共用。
