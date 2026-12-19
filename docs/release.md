# 身份、签名与发布

这份说明记录身份设置、签名、打包和发布方法。改动发布产物、更新方式或发布脚本时一起更新。

## 定下的事

- 公证、开源，许可证 MIT。开源仓库是 GitHub 上 aha-duoduoduo 账号下的 UCU，2026-11-30 公开并发布 0.1.0。
- 开源文档英文放默认位置，中文另留一份（文件名带 zh-CN），两份互相链接。内部的设计记录（文件职责、计划、设计取舍、各类应用的说明、等用户处理的事的接口、本文件）只留中文。
- 光标的样子不改；文档和注释里不说它对照别家光标复刻，实测数值写成 UCU 光标自己的规格。接入 Codex 作为支持的智能体之一照旧。
- UCU 是开源的个人项目，公开的文字、许可证和程序里的发布者都写 UCU contributors，不写公司名（2026-12-14 定）。只有签名借用公司的开发者账号：包标识以 `com.infinite-explorations` 开头，团队编号 29596WB83U。

## 身份

全部在 `internal/identity/identity.env`：程序编译时嵌入，`Makefile` 和脚本（`scripts/identity.sh`）也从这里读。

| 项 | 值 |
|---|---|
| 包标识 `UCU_BUNDLE_ID`；也是数据目录（`~/Library/Application Support/` 下：设置、锁、通信文件、日志、录制、扩展文件）的名字和钥匙串条目（自动填入密码的规则和密码）的前缀 | com.infinite-explorations.UCU |
| 浏览器本机通信名 `UCU_BROWSER_HOST`（只能用小写字母、数字、下划线和点） | com.infinite_explorations.ucu.browser |
| 扩展公钥 `UCU_EXTENSION_KEY`，扩展编号由它算出 | 编号 fbbgibojgolanonekplcolgaacgnlkom |
| 命令和接入名 `UCU_COMMAND`（命令行链接 `~/.local/bin/<名>`，智能体里登记的服务名） | ucu |
| 团队编号 `UCU_TEAM_ID` | 29596WB83U |
| 证书名 `UCU_COMPANY`（开发者身份证书上的公司名，只给推送前检查用：放行它和公司域名，域名由包标识倒过来得到；不写进程序） | infinite Explorations LLC |
| 发布地址 `UCU_RELEASES` | aha-duoduoduo/UCU |
| 公证凭据在钥匙串里的名字 `UCU_NOTARY_PROFILE`（团队的其他应用共用） | orzen-notary |

## 签名

macOS 把三项权限（辅助功能、录屏与系统录音、输入监控）记在签名要求上。下载版的签名要求是“苹果签发、包标识是 UCU 的、团队 29596WB83U 的开发者身份”，所以本机装的也必须用开发者身份签名，否则每装一次权限就丢一次。

公司的开发者身份证书由苹果云端管理，本机没有私钥。做法：
1. `scripts/sign.sh`：用团队的开发证书签名，开启加固运行时。`make app` 用它。证书按主题里的团队编号认（用 RFC 2253 格式读，系统自带的和另装的证书工具结果一样），按指纹签名，续期后新旧两张同名证书并存也不会认错。没有团队证书的机器改为临时签名，权限每次都要重新授予。
2. `scripts/devid.sh`：把签好的 UCU.app 装进一个手工生成的 Xcode 归档，让 Xcode 按“开发者身份”方式导出，由 Xcode 里登录的苹果账号请苹果代签（要联网）；导出后核对签名者、加固运行时和时间戳，先复制到旁边再替换原来的 UCU.app。
3. `make install`：`make app`，再 `scripts/devid.sh`，装到“应用程序”文件夹（先复制到旁边、校验签名，再换下旧版，中途失败旧版还在），命令链接到 `~/.local/bin/ucu`。本机一次约 30 秒。装出来的和下载版签名要求相同，只是没有公证（本机装的不带下载标记，用不着）。
4. Mac 发布包去掉本机路径编译，写入检查更新的地址（GitHub“最新版”接口，见 [updates.md](updates.md)），`scripts/devid.sh` 签名，对签好的程序扫描个人信息（读全部字节，签名块也在内），交苹果公证、装订，打成 `dist/UCU.zip` 和 `dist/UCU.dmg`（磁盘映像已公证装订，映像本身没有签名，没有私钥）。公证没通过时打印苹果的结果和日志。发布脚本带 `--publish` 才上传到 GitHub 发布页，发布说明取 `CHANGELOG.md` 里这个版本的一节（没有就拒绝发布），并且在构建前先核对 GitHub 上的标签 `v<版本>` 指向当前提交；其他参数一律报错。

## Windows 安装包和自动更新

Mac 和 Windows 共用 `internal/version/version.go` 里的版本号。发布脚本把同一个版本号交给两边的程序和安装包。Mac 上安装 NSIS（`brew install makensis`）后，可以只编译 Windows 发布包：

```sh
"$HOME/Library/Application Support/BuildQueue/bin/buildqueue" run --release -- make windows-release
```

这个目标生成 `bin/UCU-Setup-amd64.exe`。Go 编译去掉本机路径并写入检查更新的地址（GitHub“最新版”接口，见 [updates.md](updates.md)），检查脚本会扫描压缩前的程序和资源，也会扫描最终安装包。安装包的压缩数据有时会随机拼出像邮箱的字串，通用邮箱规则用于压缩前的文件；安装包仍检查本机路径、明确列出的个人信息和密钥。Windows 安装包没有代码签名，有新版时只提醒，由用户点击后下载、按 GitHub 附件的 SHA-256 摘要核对再覆盖安装，不自动安装。

发布脚本把 `UCU-Setup-amd64.exe` 和 Mac 的 `UCU.zip`、`UCU.dmg` 放进 `dist/`。发布时，三个文件放在同一版的发布页。

Mac 已发布的 0.2.0 至 0.2.5 都把 `UCU.zip` 写成固定附件名。更新程序逐个检查附件名，完全相同才下载，所以多出 Windows 安装包也会继续取 Mac 的压缩包。依据是 [附件名](https://github.com/aha-duoduoduo/UCU/blob/v0.2.5/internal/update/update.go#L40-L44)和 [挑选附件的代码](https://github.com/aha-duoduoduo/UCU/blob/v0.2.5/internal/update/update.go#L126-L139)。签名、公证和版本校验照常进行，见 [自动更新](updates.md)。

## 发布说明

写在仓库根目录的 `CHANGELOG.md`，一个版本一节，标题是 `## <版本>`（不带 v），最新的在最前。发版脚本把这一节原样作为 GitHub 发布页的说明，装着的旧版本读的是 GitHub 接口里的版本号和附件，不读说明。

格式（2026-12-04 定）：

- 先英文，后中文，两段内容一一对应，中间空一行，不加小标题。
- 每条一行，用 `- ` 开头。英文条目以 `Added`、`Fixed`、`Improved` 开头，中文条目以“添加了”“修复了”“提升了”开头，写用户能看到的变化，不写内部改动。
- 需要用户自己动手的事（例如手动安装一次），写在列表前面的一句话里，英文和中文各一句。

例子：

```markdown
## 0.2.0

UCU 0.1.0 cannot update itself: download this release once by hand.

- Added automatic updates: ...
- Fixed ...

UCU 0.1.0 不会自己更新：请手动下载安装一次这个版本。

- 添加了自动更新：……
- 修复了……
```

发版前把这一节写好、合进主线，再打标签。

## 浏览器扩展的权限

上架 Chrome 应用商店时要逐项说明用途。安装时 Chrome 会把有提示的几项列给用户（据 Chrome 扩展文档的权限清单，2026-11-29 查）。

| 权限 | 用途 | 安装时的提示 |
|---|---|---|
| `nativeMessaging` | 和本机的 UCU 通信：收标签页命令、回结果 | “与协作的本机应用通信” |
| `tabs` | 列出标签页的标题和地址，判断每个标签页在哪个网站上，网站要先经用户允许 | “读取浏览记录”；同时申请了所有网站的访问时不单列 |
| 所有网站（`<all_urls>`） | 在用户允许的网站上读取和操作网页；不允许的网站一律不读 | 访问所有网站上的数据 |
| `scripting` | 把读取和操作网页的脚本放进标签页 | 没有 |
| `alarms` | UCU 没在运行时每 30 秒重试连接 | 没有 |
| `tabGroups`（2026-11-29 加） | 把智能体打开的标签页放进一个以智能体命名的分组，和用户自己的标签页分开；会话结束时解散这个组 | “查看和管理标签页分组” |
| `webNavigation`（2026-11-29 加） | 认出智能体点击的网页自己弹出的新标签页，把它留在后台、放进智能体的组，不换掉用户正看着的页面 | “读取浏览记录”，和 `tabs` 相同，不多出提示 |

以后已上架的版本再加带提示的权限，Chrome 会先停用扩展，等用户同意新权限后才恢复；没有提示的权限不受影响。`tabGroups` 和 `webNavigation` 在上架之前加入，不涉及这一点。解压加载的扩展（现在的安装方式）重新加载即可，不需要用户再同意。

## 推送前的个人信息检查

`scripts/check-public.sh`：推送前的钩子装在仓库公共的 `.git/hooks/pre-push`（`scripts/check-public.sh install`），扫描要推送的提交（文件内容和作者信息），扫到个人的名字、邮箱、路径、证书名、密钥就拒绝推送。个人的字符串列在 `.git/info/personal-patterns`，不进仓库，没有这个文件就拒绝推送。发布时也用它扫描编出的程序。第三方许可证原样保留的公开联系地址列入精确例外。

## 给 OrZen 的 Mac 安装约定

- 发布产物：`UCU.zip`（顶层就是 `UCU.app`，已签名、公证并装订公证结果）和给人手动下载的 `UCU.dmg`。
- 下载地址：最新版 https://github.com/aha-duoduoduo/UCU/releases/latest/download/UCU.zip ，指定版本 `https://github.com/aha-duoduoduo/UCU/releases/download/v<版本>/UCU.zip`。文件名固定不带版本号。
- 判断装没装：按包标识 `com.infinite-explorations.UCU` 向系统查应用位置；不认文件名。
- 安装：用 `ditto -x -k UCU.zip <临时目录>` 解压（保留签名和公证结果），再把 `UCU.app` 放到 `/Applications`（当前用户能写入时），否则放到 `~/Applications`（没有就建），已有的 `UCU.app` 直接替换。不需要管理员密码。
- 打开：`open -b com.infinite-explorations.UCU`。UCU 的窗口会依次请求三项系统权限，并实时显示每项状态；录屏权限打开后按系统提示“退出并重新打开”。之后 UCU 常驻菜单栏。
- 查权限是否齐了：运行 `<安装位置>/UCU.app/Contents/MacOS/ucu doctor`，看“Daemon”下面各项是不是 `granted`。
- 接入智能体：命令是 `<安装位置>/UCU.app/Contents/MacOS/ucu`，参数 `mcp`，登记名 `ucu`。下载版没有 `~/.local/bin/ucu`，OrZen 调 `ucu requests` 等命令也要用这个完整路径。
- 更新：0.2.0 起 UCU 自己更新（见 [updates.md](updates.md)），OrZen 不用管。0.1.0 要手动装一次：同样下载、解压、替换；签名要求不变，权限保留；正在运行的旧后台进程会在下一次调用时被新版本接替。
