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
	linkExtension(t, "modern-profile", "--headless=new", pageURL("127.0.0.1", "index", "modern-start"))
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
}
