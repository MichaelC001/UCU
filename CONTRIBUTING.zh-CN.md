# 参与开发

[English](CONTRIBUTING.md) | 简体中文

## 从源码编译

需要 Xcode 26 或更新版本的命令行工具，以及 Go。界面用到“液态玻璃”，编译需要 macOS 26 的开发包；编出的应用在 macOS 14 及以上都能运行，macOS 26 之前显示为磨砂玻璃。

```bash
make build      # 生成 bin/ucu，开发用
make test       # 单元测试，不操作界面
make vet
make install    # 生成并签名 UCU.app，放到“应用程序”文件夹，命令行链接到 ~/.local/bin/ucu
```

开发时用 `bin/ucu`，它的守护进程沿用启动它的应用（终端等）的权限；换一个终端或智能体应用，需要重新授权。

`make install` 会替换掉下载版。它用团队的开发者身份给 UCU.app 签名，和下载版的签名相同，所以每次安装后授予 UCU 的权限都保留。这需要钥匙串里有团队的开发证书，并在 Xcode 里登录团队的苹果账号：开发者身份证书由苹果保管，联网由苹果代签（`scripts/devid.sh`）。没有这些时，`make app` 用临时签名，每次编译后都要重新授权。

UCU 的设置、日志和录制放在 `~/Library/Application Support/com.infinite-explorations.UCU`。包标识（也是数据目录的名字）、浏览器通信名、扩展公钥和命令名都在 `internal/identity/identity.env`。

发布：`scripts/release.sh` 用同样的方式签名、交苹果公证，生成 Mac 的 `dist/UCU.zip`、`dist/UCU.dmg` 和未签名的 Windows 安装包 `dist/UCU-Setup-amd64.exe`。只编译并扫描 Windows 发布包用 `make windows-release`。

## 测试

```bash
make test                 # 单元测试，不操作界面
test/e2e/setup.sh         # 下载 Chrome for Testing 和 Electron（只需一次）
make e2e                  # 端到端测试：会在屏幕上打开测试窗口
```

改动时只跑它涉及的测试：`make test PKG=./internal/engine/ RUN=TestParseKey`、`make e2e RUN='TestAppKit|TestSwiftUI'`；完整测试在发布前跑一次。构建和测试都带 `-trimpath`，同一仓库的各个工作目录共用 Go 的编译缓存；端到端测试的测试程序只编译一次，按源码的摘要存在 `~/Library/Caches/ucu-e2e-fixtures`。

Windows 版在 Mac 上交叉编译：`make windows` 生成 `bin/windows`，`make windows-test PKG=...` 编出 Windows 的测试程序；在 Windows 电脑上怎么测见 [docs/windows.md](docs/windows.md)。

端到端测试会驱动以下几类真实应用：
- AppKit 测试程序，包含一块没有辅助功能信息的自绘画布；
- SwiftUI 测试程序，验证文字确实写进了数据模型；
- Chrome for Testing、Electron 和 WebKit（内嵌 WKWebView 的测试程序）中的网页。

结果只以测试程序自己记录的状态和网页上报的事件为准。同时有一个监视进程检查四件事：
- 测试应用没有被激活；
- 键盘焦点没有转移；
- 输入源没有切换；
- 真实鼠标没有被移动。

端到端测试使用自己的守护进程和设置（`UCU_HOME`），不影响你的授权列表；授权、倒计时确认、交给用户、暂停的测试通过辅助功能点击 ucu 的面板完成。

默认只运行不转移焦点的测试，可以边用电脑边跑。`UCU_E2E_BIN` 可以指定要测试的程序，比如已安装的 `/Applications/UCU.app/Contents/MacOS/ucu`。会转移焦点的测试（前台兜底、打开菜单、新标签页、启动会自己切到前台的 Chrome）需要 `UCU_E2E_FOCUS=1`，请在不使用电脑时运行。`UCU_E2E_RECORD=1` 会额外录制光标运动，生成 `bin/cursor-motion.png`。有第二块显示器时测试窗口放在那块上；在那里读不出网页时（2026-12-17 在 MacBook 内置屏幕接着主显示器时遇到过），用 `UCU_E2E_ORIGIN="x,y"` 指向主显示器上的一点，比如 `10,40`。

## 约定

- 每个提交只做一件事，说明写清楚改了什么、为什么。界面改动附上截图。
- 提交的内容不要带个人信息（名字、邮箱、本机路径、证书名）；`scripts/check-public.sh install` 装好推送前的检查。
- 界面跟随系统语言，没有翻译时用英文。加一种语言：复制 `packaging/l10n/zh-Hans.lproj`，翻译每一行右边的文字，再运行 `go test ./internal/l10n/`，不用改代码。详见 [docs/localization.md](docs/localization.md)。
- 每个文件的职责见 [DETAILS.md](DETAILS.md)，计划见 [TODO.md](TODO.md)，设计取舍见 [docs/design.md](docs/design.md)。
- 提交的代码按 MIT 许可证发布。
