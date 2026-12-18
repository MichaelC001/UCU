# 第三方说明

[English](THIRD_PARTY_NOTICES.md) | 简体中文

ucu 的代码是重新编写的，没有复制以下项目的源代码，但参考了它们的做法。这些项目都使用 MIT 许可。

| 项目 | 参考的内容 |
|---|---|
| [mac-computer-use](https://github.com/iamngoni/mac-computer-use)（Copyright (c) iamngoni） | SkyLight 后台点击、滚动、拖动的事件字段与时序；按键盘布局输入字符 |
| [Cua Driver](https://github.com/trycua/cua)（Copyright (c) Cua AI, Inc.） | SkyLight 路由字段、Chromium 的 (-1,-1) 预点击、移动事件预热；网页输入框用坐标点击聚焦 |
| [computer-use-mcp](https://github.com/minghinmatthewlam/computer-use-mcp)（Copyright (c) Matthew Lam） | 共享守护进程、每块显示器一层光标、通过 HID 状态判断用户是否在操作、坐标命中后转辅助功能 |

窗口里“接入智能体”一栏的 Claude Code 星芒、Codex 和 Antigravity 标志，用的是 [MonoCode](https://github.com/hardbeat920/monocode)（Copyright (c) 2026 Nick，MIT 许可）`src/assets/providers` 里的矢量路径，见 `internal/platform/harness_icon.m` 和 `internal/platform/ui_marks_windows.go`。首页最上面的横幅（`docs/images/banner.webp`）用了 MonoCode 同一目录里的 Claude Code、Codex、Cursor、Antigravity 四个标志（Copyright (c) 2026 Nick，MIT 许可）；其中 Pi 的标志是给 UCU 窗口画的点阵。这些标志是各自所有者的商标，只用来指明对应的产品。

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

UCU 用 Go 团队的 [golang.org/x/net/idna](https://pkg.go.dev/golang.org/x/net/idna) 规范化国际化域名，用 [golang.org/x/net/publicsuffix](https://pkg.go.dev/golang.org/x/net/publicsuffix) 判断网站的主域名（docs.github.com 的主域名是 github.com，alice.github.io 则自成一个），它们都编译在程序里。其中的公共后缀表来自 [publicsuffix.org](https://publicsuffix.org)，使用 Mozilla 公共许可 2.0。这个包的许可原文：

```
Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

UCU 用 [github.com/tailscale/hujson](https://github.com/tailscale/hujson) 改智能体的 JSON 设置而不丢掉其中的注释，它编译在程序里。它的许可原文：

```
Copyright (c) 2019 Tailscale Inc. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google Inc. nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

UCU 用 [QuickJS](https://bellard.org/quickjs/) 运行智能体写的程序，用的是转成 Go 的 [modernc.org/quickjs](https://pkg.go.dev/modernc.org/quickjs)，它和它需要的包都编译在程序里。按上面的 MIT 许可使用的：

```
QuickJS: Copyright (c) 2017-2021 Fabrice Bellard
         Copyright (c) 2017-2021 Charlie Gordon
github.com/dustin/go-humanize: Copyright (c) 2005-2008 Dustin Sallings <dustin@spy.net>
github.com/mattn/go-isatty: Copyright (c) Yasuhiro MATSUMOTO <mattn.jp@gmail.com>
github.com/ncruces/go-strftime: Copyright (c) 2022 Nuno Cruces
libc, in part: Copyright (c) 2012 Dominik Honnef
               Copyright (c) 2003-2025 Eelco Dolstra and the Nixpkgs/NixOS contributors
```

按下面的许可使用的（第三条里的名字各是自己的作者）：

```
quickjs: Copyright (c) 2024 The quickjs-go Authors. All rights reserved.
libquickjs: Copyright (c) 2024 The libquickjs-go Authors. All rights reserved.
libc: Copyright (c) 2017 The Libc Authors. All rights reserved.
      Copyright (c) 2009 The Go Authors. All rights reserved.
mathutil: Copyright (c) 2014 The mathutil Authors. All rights reserved.
memory: Copyright (c) 2017 The Memory Authors. All rights reserved.
        Copyright (c) 2009 The Go Authors. All rights reserved.
        Copyright (c) 2011, Evan Shaw <edsrzf@gmail.com>
github.com/remyoudompheng/bigfft: Copyright (c) 2012 The Go Authors. All rights reserved.
github.com/google/uuid: Copyright (c) 2009,2014 Google Inc. All rights reserved.
golang.org/x/sys: Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google Inc. nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```
