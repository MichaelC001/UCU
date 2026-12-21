//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"
)

// What modern pages do to an agent, on test/pages/modern.html, in a headless browser. Each part
// failed as UCU 0.4.6 stood (measured 2026-12-21 against ego lite 2.3).
func TestModernPage(t *testing.T) {
	user := linkExtension(t, "modern-profile", "--headless=new", pageURL("127.0.0.1", "index", "modern-start"))
	eventually(t, "the user's page", func() bool { return events.count("modern-start", "load") == 1 })

	// Of four buttons of the same name, one hidden, one disabled and one under a lid, the one
	// left is clicked; a veil that goes by itself in 0.6 s is waited out and the button under it
	// clicked once; a target that is not there, on a still page, fails in well under the 3 s an
	// action waits; a modal dialog over the page still fails at once. 0.4.6: "3 elements fit",
	// "lies over element", 3.1 s.
	t.Run("Acting", func(t *testing.T) {
		out := program(t, pageURL("127.0.0.1", "modern", "modern-act"), `
			const t = openTab(PAGE);
			t.click("保存更改");
			t.click("准备提交");
			t.click("确认完成");
			let began = Date.now(), missing = "", modal = "";
			try { t.click("根本不存在的按钮"); } catch (e) { missing = (Date.now() - began) + " " + e.message; }
			t.click("删除这条记录");
			began = Date.now();
			try { t.click("保存更改"); } catch (e) { modal = (Date.now() - began) + " " + e.message; }
			t.click("弹窗内确认");
			t.close();
			return { missing, modal };`)
		if reported("modern-act", "save") == nil || reported("modern-act", "buried") != nil {
			t.Errorf("the one button that can be used is clicked:\n%s", out)
		}
		if ev := reported("modern-act", "finish"); ev == nil || ev["veiled"] != false || events.count("modern-act", "finish") != 1 {
			t.Errorf("the button under the veil is clicked once it went: %v\n%s", ev, out)
		}
		took := func(key string) (int, string) {
			i := strings.Index(out, `"`+key+`":"`)
			if i < 0 {
				t.Fatalf("no %s in:\n%s", key, out)
			}
			rest := out[i+len(key)+4:]
			ms, _ := strconv.Atoi(rest[:strings.IndexByte(rest, ' ')])
			if end := strings.Index(rest, `","`); end > 0 {
				rest = rest[:end]
			}
			return ms, rest
		}
		if ms, msg := took("missing"); ms > 2000 || !strings.Contains(msg, "not changed") {
			t.Errorf("a target that is not there fails soon on a still page: %d ms, %s", ms, msg)
		}
		if ms, msg := took("modal"); ms > 1000 || !strings.Contains(msg, "dialog") {
			t.Errorf("a modal dialog over the page fails at once: %d ms, %s", ms, msg)
		}
		if reported("modern-act", "deleted") == nil {
			t.Errorf("the dialog's own button is clicked:\n%s", out)
		}
	})

	// A card and a tag made clickable by the page alone get numbers, the block of text under a
	// hand pointer does not; a component reads in the order it shows, and an open dialog has its
	// start and end marked. 0.4.6: plain text, the slotted button first, no marks.
	t.Run("Reading", func(t *testing.T) {
		page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "modern", "modern-read")})
		tab := openedTab(t, page)
		call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "打开详情卡片 点开看订单详情")})
		call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "快捷筛选标签")})
		if reported("modern-read", "card") == nil || reported("modern-read", "pill") == nil {
			t.Errorf("the card and the tag are clicked:\n%s", page)
		}
		if strings.Contains(page, `button "这一整块`) || strings.Contains(page, `button "第二段说明`) {
			t.Errorf("the block under a hand pointer is not numbered:\n%s", page)
		}
		panel, inner, slotted := strings.Index(page, "影子节点面板"), strings.Index(page, "影子节点内部按钮"), strings.Index(page, "槽位里的确认按钮")
		if !(panel >= 0 && panel < inner && inner < slotted) {
			t.Errorf("the component reads in the order it shows:\n%s", page)
		}
		page = call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "删除这条记录")})
		read := call(t, "browser_read", map[string]any{"tab_id": tab})
		start, yes, end := strings.Index(read, `--- dialog "确认删除":`), strings.Index(read, `button "弹窗内确认"`), strings.Index(read, "--- end of the dialog")
		if !(start >= 0 && start < yes && yes < end) {
			t.Errorf("the open dialog is marked:\n%s", read)
		}
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})

	// A long page is read around the viewport, its passages cut short, with a line on what is
	// below; full reads it whole; a short page reads whole as before. 0.4.6: 11,237 and 8,273
	// characters for these two.
	t.Run("LongPages", func(t *testing.T) {
		for _, c := range []struct{ page, last string }{{"modern", "页底的按钮"}, {"longpage", "商品60"}} {
			page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", c.page, "long-"+c.page)})
			tab := openedTab(t, page)
			if n := len([]rune(page)); n > 4000 || strings.Contains(page, c.last) || !strings.Contains(page, "more line(s) below") {
				t.Errorf("%s reads around the viewport (%d characters):\n%s", c.page, n, page)
			}
			t.Logf("%s: %d characters", c.page, len([]rune(page)))
			whole := call(t, "browser_read", map[string]any{"tab_id": tab, "full": true})
			if !strings.Contains(whole, c.last) || strings.Contains(whole, "characters)") {
				t.Errorf("%s reads whole with full:\n%s", c.page, whole)
			}
			call(t, "browser_close", map[string]any{"tab_id": tab})
		}
		short := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "signup", "long-short")})
		if strings.Contains(short, "below") || !strings.Contains(short, "提交报名") {
			t.Errorf("a short page reads whole:\n%s", short)
		}
		call(t, "browser_close", map[string]any{"tab_id": openedTab(t, short)})
	})

	// An editor that takes input only once a pointer went down in it, as CodeMirror does, holds
	// what was written, not that before what it had; a mention in a rich editor is not clicked.
	// 0.4.6 said done while the editor still held its old text.
	t.Run("Editors", func(t *testing.T) {
		out := program(t, pageURL("127.0.0.1", "modern", "modern-edit"), `
			const t = openTab(PAGE);
			t.fill("代码编辑器", "replaced_new_code");
			t.fill("富文本编辑器", "新的评论");
			t.click("提交代码");
			t.close();`)
		if ev := reported("modern-edit", "code"); ev == nil || ev["code"] != "replaced_new_code" || ev["rich"] != "新的评论" {
			t.Errorf("the editors hold what was written: %v\n%s", ev, out)
		}
		if reported("modern-edit", "mention") != nil {
			t.Errorf("the mention in the editor was clicked:\n%s", out)
		}
	})

	// A tab in a program is hovered over, and the program ends with a line on the session's
	// tabs, the one a click opened marked. 0.4.6: "a tab has no hover", no such line.
	t.Run("ProgramTabs", func(t *testing.T) {
		out := program(t, pageURL("127.0.0.1", "modern", "modern-tabs"), `
			const t = openTab(PAGE);
			t.hover("悬停看提示");
			t.click("在新标签打开商品列表");`)
		if reported("modern-tabs", "hover") == nil {
			t.Errorf("the page heard the pointer come over the button:\n%s", out)
		}
		if !strings.Contains(out, "Your tabs: ") || !strings.Contains(out, `"商品列表" (new, opened by the page)`) || !strings.Contains(out, `"现代网页" (worked in last)`) {
			t.Errorf("the program ends with the session's tabs:\n%s", out)
		}
	})

	// A form whose button the page draws anew as the field changes, with a new made-up id, is
	// sent all the same. 0.4.6: "another button sends the form now".
	t.Run("MadeUpIDs", func(t *testing.T) {
		tab := openedTab(t, call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "modern", "modern-ids")}))
		page := call(t, "browser_read", map[string]any{"tab_id": tab, "full": true})
		out := call(t, "browser_type", map[string]any{"tab_id": tab, "element": webElement(t, page, "textfield", "搜索词"), "text": "保温杯", "submit": true})
		if ev := reported("modern-ids", "search"); ev == nil || ev["q"] != "保温杯" {
			t.Errorf("the form is sent: %v\n%s", ev, out)
		}
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})

	// A page that saves when its dialog closes hears of that in a tab behind another one, in a
	// component too, and once only: not again when the user comes to the tab. 0.4.7 said the
	// button was clicked, the dialog closed and nothing was saved (three runs of three, 2026-12-21).
	t.Run("DialogCloses", func(t *testing.T) {
		out := program(t, pageURL("127.0.0.1", "calendar", "calendar"), `
			const t = openTab(PAGE);
			t.click("新建日程"); t.fill("标题", "评审"); t.click("取消");
			t.click("新建日程"); t.click("保存");
			t.click("清空日程"); t.click("确定清空");`)
		eventually(t, "the page hears its dialogs close", func() bool {
			return events.count("calendar", "closed") == 2 && events.count("calendar", "cleared") == 1
		})
		if ev := reported("calendar", "closed"); ev["choice"] != "save" || ev["title"] != "评审" || ev["hidden"] != true {
			t.Errorf("the dialog's choice is saved behind another tab: %v\n%s", ev, out)
		}
		show := `(async () => { const [tab] = await chrome.tabs.query({ url: "*://*/pages/calendar.html*" }); await chrome.tabs.update(tab.id, { active: true }); return true; })()`
		user.eval(t, show, nil)
		eventually(t, "the tab is shown", func() bool { return events.count("calendar", "shown") == 1 })
		program(t, "", `const t = tab("日程"); t.click("新建日程"); t.click("取消");`)
		eventually(t, "the page hears the dialog close in front", func() bool { return events.count("calendar", "closed") >= 3 })
		if ev := reported("calendar", "closed"); events.count("calendar", "closed") != 3 || events.count("calendar", "cleared") != 1 || ev["trusted"] != true {
			t.Errorf("each close is heard once, the one in front from Chrome itself: %v", ev)
		}
	})
}
