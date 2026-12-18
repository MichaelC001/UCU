# Third-party notices

English | [简体中文](THIRD_PARTY_NOTICES.zh-CN.md)

ucu's code is written from scratch. It copies no source code from the projects below, but follows some of their techniques. All of them are MIT licensed.

| Project | What ucu learned from it |
|---|---|
| [mac-computer-use](https://github.com/iamngoni/mac-computer-use) (Copyright (c) iamngoni) | Event fields and timing for background clicks, scrolls and drags through SkyLight; typing characters through the keyboard layout |
| [Cua Driver](https://github.com/trycua/cua) (Copyright (c) Cua AI, Inc.) | SkyLight routing fields, Chromium's (-1,-1) pre-click, warming up with a move event; focusing web text fields with a coordinate click |
| [computer-use-mcp](https://github.com/minghinmatthewlam/computer-use-mcp) (Copyright (c) Matthew Lam) | A shared daemon, one cursor layer per display, telling from HID state whether the user is active, turning a coordinate hit into an accessibility action |

The Claude Code spark and the Codex and Antigravity marks in the window's "Connect agents" section use the vector paths in `src/assets/providers` of [MonoCode](https://github.com/hardbeat920/monocode) (Copyright (c) 2026 Nick, MIT license); see `internal/platform/harness_icon.m` and `internal/platform/ui_marks_windows.go`. The banner at the top of the README (`docs/images/banner.webp`) uses the Claude Code, Codex, Cursor and Antigravity marks from the same folder of MonoCode (Copyright (c) 2026 Nick, MIT license); the Pi mark there is the dot pattern drawn for the UCU window. These marks are trademarks of their owners and only name the products they stand for.

The MIT license text:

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

UCU normalizes internationalized website hostnames and tells a website's registrable domain (github.com for docs.github.com, while alice.github.io stays its own) with the Go team's [golang.org/x/net/idna](https://pkg.go.dev/golang.org/x/net/idna) and [golang.org/x/net/publicsuffix](https://pkg.go.dev/golang.org/x/net/publicsuffix), which are compiled into the app. Its public suffix table comes from [publicsuffix.org](https://publicsuffix.org) under the Mozilla Public License 2.0. The package's license:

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

UCU edits agents' JSON settings without losing their comments with [github.com/tailscale/hujson](https://github.com/tailscale/hujson), which is compiled into the app. Its license:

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

UCU runs the programs agents write with [QuickJS](https://bellard.org/quickjs/), in the Go translation [modernc.org/quickjs](https://pkg.go.dev/modernc.org/quickjs), which is compiled into the app together with the packages it needs. Under the MIT license above:

```
QuickJS: Copyright (c) 2017-2021 Fabrice Bellard
         Copyright (c) 2017-2021 Charlie Gordon
github.com/dustin/go-humanize: Copyright (c) 2005-2008 Dustin Sallings <dustin@spy.net>
github.com/mattn/go-isatty: Copyright (c) Yasuhiro MATSUMOTO <mattn.jp@gmail.com>
github.com/ncruces/go-strftime: Copyright (c) 2022 Nuno Cruces
libc, in part: Copyright (c) 2012 Dominik Honnef
               Copyright (c) 2003-2025 Eelco Dolstra and the Nixpkgs/NixOS contributors
```

Under this license, each with its own authors in place of the name in its third condition:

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
