//go:build windows

// Chat shows a window that takes input as WeChat does (see chatwindow). Copied to weixin.exe
// it is read in pictures only, as WeChat is. What it got goes as JSON lines to
// %TEMP%\ucu-<program name>.jsonl.
//
//	weixin.exe [-news 20s] [-viewer]
//	    -news lights its taskbar button each time that long has passed, as a new message
//	    does: UCU must leave it lit.
//	    -viewer opens its picture in another process, not in a window of its own.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"ucu/test/windows/chat/chatwindow"
)

func main() {
	news := flag.Duration("news", 0, "每隔这么久让任务栏图标亮一次，像收到了新消息")
	other := flag.Bool("viewer", false, "图片用另一个进程打开")
	picture := flag.Bool("picture", false, "只显示图片窗口，由 -viewer 使用")
	flag.Parse()
	runtime.LockOSThread()
	if *picture {
		chatwindow.RunPicture()
		return
	}
	exe, _ := os.Executable()
	if *other {
		chatwindow.Viewer = func() { exec.Command(exe, "-picture").Start() }
	}
	out, err := os.Create(filepath.Join(os.TempDir(), "ucu-"+strings.TrimSuffix(filepath.Base(exe), ".exe")+".jsonl"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	chatwindow.Run(func(event string, fields map[string]any) {
		if fields == nil {
			fields = map[string]any{}
		}
		fields["event"], fields["at"] = event, time.Now().Format(time.RFC3339Nano)
		b, _ := json.Marshal(fields)
		out.Write(append(b, '\n'))
	}, *news)
}
