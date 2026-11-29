# 开源前准备清单（2026-11-30）

用户 2026-11-30 决定开源。逐项做完勾选；全部检查做完、用户确认之前不推送、不公开仓库、不创建发布。

2026-11-30 用户确认后已发布：主线推到 GitHub 的 `main`，仓库公开，简介和主题标签已填，标签 `v0.1.0`，发布页 https://github.com/aha-duoduoduo/UCU/releases/tag/v0.1.0 （压缩包和磁盘映像，发布说明用下面这份）。磁盘映像不签名，用户当作下载来的文件试过，双击直接打开、没有警告。

这个仓库的提交历史从 2026-11-30 的第一个提交开始。文档里在这之前写下的提交号（如审计清单里的）指的是开源前的内部历史，在这里查不到。

## 提交历史

- [x] O1 原历史完整打包备份到仓库外（全部分支和引用，校验通过），备份不推送
- [x] O2 确认没有别的工作区和分支在用主线：只有主线一个工作区
- [x] O3 改成从当前版本开始的全新历史，不逐个改写旧提交。理由：旧历史里有后来删掉的计划文档（写着本机主目录路径和工作区布置）、旧版测试里的本机用户名、用户已决定不再公开的光标对照图、旧版计划里这台 Mac 的开发记录；333 个提交、约 1600 份历史文件内容，正则扫描查得到名字和路径，查不出叙述里的私事，逐份人工核对做不到可靠
- [x] O4 作者和提交者是 aha-duoduoduo 和 GitHub 匿名邮箱
- [x] O5 新历史的提交说明只写版本内容，没有个人信息、对话编号和本机路径
- [x] O6 仓库自己的配置设成 aha-duoduoduo 的身份，以后的提交都用它

## 隐私检查（范围：要推送的全部历史，即新历史）

- [x] P1 推送前检查对整段新历史跑通（测试里一个示例路径改成检查放行的写法）；另把新历史的全部文件按全部字节、加上真名、账号、机器名、群名和任务编号再扫描一遍，没有命中
- [x] P2 真名、邮箱、QQ 号、手机号：当前文件里没有
- [x] P3 用户名和主目录路径、机器名：当前文件里没有（只出现在旧历史，已随旧历史去掉）
- [x] P4 证书名、个人团队编号：只有公司的名字和团队编号
- [x] P5 钥匙串内容、私钥、令牌、密码：没有
- [x] P6 用户真实的应用名单、网站、聊天内容、笔记：去掉了一个真实的微信群名、用户本人的设置数据和安全设置、私人口吻的原话
- [x] P7 截图和录屏里的真实数据：全部是演示数据（虚构的文档、演示账户名、示例网址）
- [x] P8 图片和视频的元数据：两张窗口截图带着显示器型号的色彩配置和截图标记，已转成通用色彩、去掉元数据；其余图片没有拍摄设备、地点、作者
- [x] P9 测试夹具和文档里的真实账号：没有，测试里的用户名是虚构的
- [x] P10 对话编号、内部设计记录里的私事：去掉了任务编号、精确到分钟的时间、内部工作区和测试进程的情况、桌面和显示器布置、本机备份文件名、旧版的开机启动配置、用户的快捷键工具
- [x] P11 旧提交里出现过、后来删掉的内容：随旧历史一起去掉（见 O3）

## 仓库

- [x] R1 首页里 OrZen 的链接保留原样
- [x] R2 用 aha-duoduoduo 建私有空仓库 aha-duoduoduo/UCU，没有推送
- [x] R3 远程地址走 github-aha-duoduoduo 这个主机名，连接验证是 aha-duoduoduo
- [x] R4 推送前检查的钩子已装好

## 公证和安装包

- [x] N1 按发布脚本跑了一遍（不带上传参数，约一分半）：开发者身份签名、隐私检查、公证、装订、打包，生成 `dist/UCU.zip` 和 `dist/UCU.dmg`
- [x] N2 两次提交公证都是“通过”。压缩包和磁盘映像里的程序，系统检查都是“已公证的开发者身份”，签名者是公司，带加固运行时和时间戳，公证凭证已附上；苹果的分发检查对程序全部通过。磁盘映像本身没有签名（本机没有开发者身份的私钥），苹果的分发检查把它标为不合格，见下面“待用户定”
- [x] N3 压缩包和磁盘映像里的程序按全部字节过了隐私检查，通过
- [x] N4 发布页放两个文件：`UCU.dmg`（给人手动下载，里面是程序和“应用程序”文件夹的快捷方式）、`UCU.zip`（只有程序，给 OrZen 和脚本安装用，地址固定）；GitHub 另外自动附上源码的两个压缩包

正式发布时在最后一个提交上打标签、推送标签，再运行 `scripts/release.sh --publish`：它会重新构建、公证，并核对标签指向当前提交。

## 要给用户看、暂不发出的东西

- [x] G1 版本标签 `v0.1.0`，打在推送时的最后一个提交上；现在没有创建
- [x] G2 发布说明（英文），标题 `UCU 0.1.0`，正文见下
- [x] G3 仓库简介和主题标签，见下；仓库现在没有简介

仓库简介：

> Background computer use for macOS, shared by every agent you use. An MCP server for Claude Code, Codex, Cursor, Pi and any MCP client.

主题标签：`macos` `computer-use` `mcp` `mcp-server` `ai-agents` `claude-code` `codex` `accessibility` `automation` `chrome-extension`

发布说明：

```markdown
The first public release of UCU: background computer use for macOS, shared by every agent you use.

UCU runs as an MCP server, so Claude Code, Codex, Cursor, Pi, Antigravity and any other MCP client can read windows, click, type and scroll in Mac apps in the background, without taking over your mouse or keyboard.

## Highlights

- **Background operation.** Apps are not brought forward; your pointer, keyboard focus, input method and clipboard are left alone. Windows behind a full-screen app or on another desktop work too.
- **One set of approvals for every agent.** Each app and website needs your approval once; the UCU window lists what is always allowed or denied. Esc three times pauses every agent.
- **An agent cursor** shows where each session is working.
- **System prompts forwarded.** Password, Touch ID and privacy prompts can be sent to a connected app and answered from anywhere.
- **The real mouse when needed.** `hover`, and `foreground: true` for apps that ignore background input.
- **Chrome extension** for working in your own signed-in Chrome, on approved sites only.

## Install

Download **UCU.dmg**, drag UCU into Applications and open it. Requires macOS 14 or later on Apple silicon. Signed with a Developer ID and notarized by Apple.

- `UCU.dmg`: for installing by hand.
- `UCU.zip`: the same app, for scripts and other apps that install UCU.

See the [README](https://github.com/aha-duoduoduo/UCU#quick-start) for permissions and connecting agents.
```

## 当时待用户定的（已确认）

- 磁盘映像没有签名：要签它需要一张私钥在本机的“开发者身份应用”证书，只能由团队的账户持有人在 Xcode 里创建。不签的话，里面的程序照样是公证过的；下载后双击打开映像时系统怎样提示，要在真机上走一次下载安装才能确定。
- 推送：主线推到 GitHub 的 `main`（`git push -u origin master:main`），推送前钩子会再检查一遍；推送后把仓库改成公开，填简介和主题标签，再按上面的步骤发布。
