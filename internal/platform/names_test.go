package platform

import "testing"

// Agents name a program as they know it, in English or Chinese, which is not always how the
// system lists it: Codex got no app for "WeChat" on Windows, where WeChat is "Weixin"
// (2026-12-12). One program's name does not stand for another's.
func TestCalledAs(t *testing.T) {
	for _, c := range []struct {
		asked string
		names []string
		want  bool
	}{
		{"WeChat", []string{"Weixin", "Weixin.exe"}, true},
		{"微信", []string{"Weixin", "Weixin.exe"}, true},
		{"weixin", []string{"微信", "WeChat.app"}, true},
		{"微信", []string{"企业微信", "WXWork.exe"}, false},
		{"WeCom", []string{"企业微信", "WXWork.exe"}, true},
		{"QQ Music", []string{"QQMusic.exe"}, true},
		{"Settings", []string{"设置"}, true},
		{"Settings", []string{"WSL Settings"}, false},
		{"Weather Pro", []string{"weather-pro.exe"}, true}, // in no list
		{"...", []string{"---"}, false},
	} {
		if called, _ := CalledAs(c.asked); called(c.names) != c.want {
			t.Errorf("%q for %v: %v", c.asked, c.names, !c.want)
		}
	}
}
