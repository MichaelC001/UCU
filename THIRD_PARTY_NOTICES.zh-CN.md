# 第三方说明

[English](THIRD_PARTY_NOTICES.md) | 简体中文

ucu 的代码是重新编写的，没有复制以下项目的源代码，但参考了它们的做法。这些项目都使用 MIT 许可。

| 项目 | 参考的内容 |
|---|---|
| [mac-computer-use](https://github.com/iamngoni/mac-computer-use)（Copyright (c) iamngoni） | SkyLight 后台点击、滚动、拖动的事件字段与时序；按键盘布局输入字符 |
| [Cua Driver](https://github.com/trycua/cua)（Copyright (c) Cua AI, Inc.） | SkyLight 路由字段、Chromium 的 (-1,-1) 预点击、移动事件预热；网页输入框用坐标点击聚焦 |
| [computer-use-mcp](https://github.com/minghinmatthewlam/computer-use-mcp)（Copyright (c) Matthew Lam） | 共享守护进程、每块显示器一层光标、通过 HID 状态判断用户是否在操作、坐标命中后转辅助功能 |

窗口里“接入智能体”一栏的 Claude Code 星芒和 Codex 标志，用的是 [MonoCode](https://github.com/hardbeat920/monocode)（Copyright (c) 2026 Nick，MIT 许可）`src/assets/providers` 里的矢量路径，见 `internal/macos/harness_icon.m`。首页最上面的横幅（`docs/images/banner.webp`）用了 MonoCode 同一目录里的 Claude Code、Codex、Cursor、Antigravity 四个标志（Copyright (c) 2026 Nick，MIT 许可）；其中 Pi 的标志是给 UCU 窗口画的点阵。这些标志是各自所有者的商标，只用来指明对应的产品。

MIT 许可原文：

```
Permission is hereby granted, free of charge, to any person obtaining a copy of this
software and associated documentation files (the "Software"), to deal in the Software
without restriction, including without limitation the rights to use, copy, modify, merge,
publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons
to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or
substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED,
INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR
PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE
FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER
DEALINGS IN THE SOFTWARE.
```
