package platform

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// alsoCalled are the names programs go by that neither the program nor the system gives:
// Codex, asked about 微信, looked for "WeChat", and on Windows it is "Weixin" in its own
// file and "微信" in the Start menu (2026-12-12). On macOS an app carries its name in each
// language, and only the odd one is missing.
var alsoCalled = [][]string{
	{"微信", "WeChat", "Weixin"},
	{"企业微信", "WeCom", "WeChat Work", "WXWork"},
	{"钉钉", "DingTalk"},
	{"飞书", "Feishu", "Lark"},
	{"腾讯会议", "Tencent Meeting", "VooV Meeting", "WeMeet", "wemeetapp"},
	{"腾讯文档", "Tencent Docs", "TDAppDesktop"},
	{"腾讯视频", "Tencent Video", "QQLive"},
	{"QQ音乐", "QQ Music"},
	{"网易云音乐", "NetEase Cloud Music", "CloudMusic", "NeteaseMusic"},
	{"酷狗音乐", "KuGou", "KuGou Music"},
	{"百度网盘", "Baidu Netdisk", "BaiduNetdisk", "Baidu Pan"},
	{"阿里云盘", "Aliyun Drive", "aDrive"},
	{"夸克", "夸克浏览器", "Quark", "Quark Browser"},
	{"迅雷", "Xunlei", "Thunder"},
	{"哔哩哔哩", "bilibili"},
	{"抖音", "Douyin"},
	{"小红书", "Xiaohongshu", "RedNote"},
	{"爱奇艺", "iQIYI"},
	{"优酷", "Youku"},
	{"豆包", "Doubao"},
	{"剪映", "剪映专业版", "Jianying", "JianyingPro", "CapCut"},
	{"有道词典", "网易有道词典", "Youdao Dictionary", "YoudaoDict"},

	// Windows' own, where its files do not give the English name.
	{"文件资源管理器", "资源管理器", "Windows 资源管理器", "File Explorer", "Windows Explorer", "Explorer"},
	{"设置", "Settings", "Windows Settings", "SystemSettings"},
	{"任务管理器", "Task Manager", "taskmgr"},
	{"控制面板", "Control Panel"},
	{"命令提示符", "Command Prompt", "cmd"},
	{"终端", "Terminal", "Windows Terminal"},
	{"记事本", "Notepad"},
	{"画图", "Paint", "mspaint"},
	{"计算器", "Calculator", "calc"},
	{"截图工具", "Snipping Tool", "SnippingTool", "ScreenSketch"},
	{"照片", "Photos", "Microsoft Photos"},
	{"时钟", "Clock", "WindowsAlarms"},
	{"日历", "Calendar"},
	{"邮件", "Mail"},
	{"相机", "Camera", "WindowsCamera"},
	{"录音机", "Sound Recorder", "Voice Recorder"},
	{"媒体播放器", "Media Player"},
	{"便笺", "Sticky Notes"},
	{"微软商店", "应用商店", "Microsoft Store"},
	{"注册表编辑器", "Registry Editor", "regedit"},
	{"放大镜", "Magnifier", "magnify"},
}

// nameKey is a name as it is compared: lower case, letters and digits only ("QQ Music" is
// QQMusic.exe), without the ending of a program file.
func nameKey(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, ext := range []string{".app", ".exe"} {
		name = strings.TrimSuffix(name, ext)
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			return r
		}
		return -1
	}, name)
}

// CalledAs gives a test for the names of an app that goes by name, or by another name of
// the same program, for when name matches no app as written. known says name is the whole
// name of a program: "微信" is not part of 企业微信, another one.
func CalledAs(name string) (test func(names []string) bool, known bool) {
	keys := map[string]bool{nameKey(name): true}
	for _, group := range alsoCalled {
		if slices.ContainsFunc(group, func(n string) bool { return nameKey(n) == nameKey(name) }) {
			known = true
			for _, n := range group {
				keys[nameKey(n)] = true
			}
		}
	}
	delete(keys, "")
	return func(names []string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return keys[nameKey(n)] })
	}, known
}

// NamesOf are the names a running app goes by: what it is listed as, its file's, and the
// ones the system has for it.
func NamesOf(a App) []string {
	return append(programNames(a.Path), a.Name, filepath.Base(a.Path))
}
