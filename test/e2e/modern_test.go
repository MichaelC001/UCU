//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"
	"time"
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

	// A page that saves when its dialog closes hears Chrome's own trusted close event once
	// only: in an agent-owned hidden tab via background window paint (covering early document
	// capture listeners, isTrusted-only listeners, open-then-close, and shadow-DOM dialogs),
	// without firing a second time when the user later views the tab. In a user-owned hidden
	// tab, the tab is never moved and UCU reports the deferred close honestly unless the page
	// already handled it inline.
	t.Run("DialogCloses", func(t *testing.T) {
		out := program(t, pageURL("127.0.0.1", "calendar", "calendar"), `
			const t = openTab(PAGE);
			t.click("新建日程"); t.fill("标题", "评审"); t.click("取消");
			t.click("新建日程"); t.click("保存");
			t.click("新建日程"); t.click("异步保存");
			t.click("清空日程"); t.click("确定清空");
			t.click("快捷操作");`)
		eventually(t, "the page hears its dialogs close", func() bool {
			return events.count("calendar", "closed") == 4 && events.count("calendar", "cleared") == 1 &&
				events.count("calendar", "captured") == 4 && events.count("calendar", "trusted_save") == 4
		})
		if ev := reported("calendar", "trusted_save"); ev["choice"] != "quick" || ev["trusted"] != true {
			t.Errorf("open-then-close dialog must fire trusted close: %v\n%s", ev, out)
		}
		// Verify the staged tab returned to its original window (background, inactive).
		var returned struct {
			Active  bool
			Windows int
		}
		user.eval(t, `(async () => { const [tab] = await chrome.tabs.query({ url: "*://*/pages/calendar.html?run=calendar*" }); const wins = await chrome.windows.getAll({ windowTypes: ["normal"] }); return { active: tab.active, windows: wins.length }; })()`, &returned)
		if returned.Active || returned.Windows != 1 {
			t.Errorf("agent tab should return to the original window inactive after flushing close, got %+v", returned)
		}
		shownBefore := events.count("calendar", "shown")
		show := `(async () => { const [tab] = await chrome.tabs.query({ url: "*://*/pages/calendar.html?run=calendar*" }); await chrome.tabs.update(tab.id, { active: true }); return true; })()`
		user.eval(t, show, nil)
		eventually(t, "the tab is shown", func() bool { return events.count("calendar", "shown") > shownBefore })
		// Showing the tab must NOT fire a second close for any of the four already-closed dialogs.
		if events.count("calendar", "closed") != 4 || events.count("calendar", "captured") != 4 || events.count("calendar", "trusted_save") != 4 || events.count("calendar", "cleared") != 1 {
			t.Errorf("showing the tab fired duplicate close events: closed=%d captured=%d trusted=%d cleared=%d",
				events.count("calendar", "closed"), events.count("calendar", "captured"), events.count("calendar", "trusted_save"), events.count("calendar", "cleared"))
		}
		program(t, "", `const t = tab("calendar"); t.click("新建日程"); t.click("取消");`)
		// The page reports each listener by a request of its own.
		eventually(t, "the page hears the dialog close in front", func() bool {
			return events.count("calendar", "closed") >= 5 && events.count("calendar", "captured") >= 5 && events.count("calendar", "trusted_save") >= 5
		})
		if ev := reported("calendar", "closed"); events.count("calendar", "closed") != 5 || events.count("calendar", "captured") != 5 || events.count("calendar", "trusted_save") != 5 || events.count("calendar", "cleared") != 1 || ev["trusted"] != true {
			t.Errorf("each close is heard once from Chrome itself: %v", ev)
		}

		// User-owned hidden tab: never moved out of the user's window; deferred native close
		// is reported when the page did not handle it inline, and silent when handled inline.
		var userInfo struct{ Tab, Window int }
		user.eval(t, `chrome.tabs.create({ url: "`+pageURL("127.0.0.1", "calendar", "cal-user")+`", active: false }).then((t) => ({ tab: t.id, window: t.windowId }))`, &userInfo)
		eventually(t, "user's hidden calendar loads", func() bool { return events.count("cal-user", "load") == 1 })
		page := call(t, "browser_read", map[string]any{"tab_id": userInfo.Tab})
		page = call(t, "browser_click", map[string]any{"tab_id": userInfo.Tab, "element": webElement(t, page, "button", "新建日程")})
		savedOut := call(t, "browser_click", map[string]any{"tab_id": userInfo.Tab, "element": webElement(t, page, "button", "保存")})
		if !strings.Contains(savedOut, "holds back its close event") {
			t.Errorf("user hidden tab with deferred dialog close should warn, got:\n%s", savedOut)
		}
		var stillThere struct {
			Window int
			Active bool
		}
		user.eval(t, `chrome.tabs.get(`+strconv.Itoa(userInfo.Tab)+`).then((t) => ({ window: t.windowId, active: t.active }))`, &stillThere)
		if stillThere.Window != userInfo.Window || stillThere.Active {
			t.Errorf("user hidden tab was moved or activated: %+v (want window %d, active false)", stillThere, userInfo.Window)
		}
		// Inline-handled dialog in user hidden tab must NOT emit the deferred-save warning.
		page = call(t, "browser_read", map[string]any{"tab_id": userInfo.Tab})
		page = call(t, "browser_click", map[string]any{"tab_id": userInfo.Tab, "element": webElement(t, page, "button", "直接更新")})
		inlineOut := call(t, "browser_click", map[string]any{"tab_id": userInfo.Tab, "element": webElement(t, page, "button", "确认更新")})
		if strings.Contains(inlineOut, "holds back its close event") {
			t.Errorf("inline-handled dialog should not warn about deferred close:\n%s", inlineOut)
		}
		if events.count("cal-user", "inline_done") != 1 {
			t.Errorf("inline dialog handler did not run")
		}
		// When the user later activates their tab, Chrome delivers the trusted close once.
		user.eval(t, `chrome.tabs.update(`+strconv.Itoa(userInfo.Tab)+`, { active: true })`, nil)
		eventually(t, "user tab receives trusted close once shown", func() bool {
			return events.count("cal-user", "trusted_save") == 1 && events.count("cal-user", "captured") == 1
		})
		call(t, "browser_close", map[string]any{"tab_id": userInfo.Tab})
	})

	// Reading rows as the very first operation on a fresh single-frame page must initialize
	// the element store so clicking a row immediately succeeds.
	t.Run("RowsFirstClick", func(t *testing.T) {
		out := program(t, pageURL("127.0.0.1", "orders", "orders-rows-first"), `
			const t = openTab(PAGE);
			const rows = t.rows().filter(r => !r.header);
			t.click(rows[0]);
			t.close();
			return rows.length;`)
		if reported("orders-rows-first", "row_click") == nil {
			t.Errorf("clicking a row right after initial rows() failed:\n%s", out)
		}
	})

	// Delayed infinite-scroll lists (350ms per batch) must collect all 240 rows without
	// stopping early, and a stalled loader at the end must report incomplete.
	t.Run("DelayedScrollList", func(t *testing.T) {
		t0 := time.Now()
		fastOut := program(t, pageURL("127.0.0.1", "orders", "orders-fast"), `
			const t = openTab(PAGE);
			const seen = new Map();
			do {
				for (const r of t.rows()) if (!r.header) seen.set(r.id + ":" + r.name, r.name);
			} while (t.scroll("down", 10).moved);
			t.close();
			return seen.size;`)
		t.Logf("non-delayed 240-row list scroll+collect took %v", time.Since(t0).Round(time.Millisecond))
		if !strings.Contains(fastOut, "240") || strings.Contains(fastOut, "incomplete") {
			t.Errorf("non-delayed list with determinate progress bars should collect all 240 rows without incomplete warning, got:\n%s", fastOut)
		}

		// Virtualized list (only ~16 visible rows in DOM, swapped asynchronously on scroll):
		// test in both hidden and visible tabs so mid-scroll settle prevents skipping middle rows.
		tVHidden := time.Now()
		vHidden := program(t, pageURL("127.0.0.1", "orders", "orders-v-hidden")+"&virtual=1", `
			const t = openTab(PAGE);
			const seen = new Map();
			do {
				for (const r of t.rows()) if (!r.header && r.cells.length >= 2) seen.set(r.cells[0], r.name);
			} while (t.scroll("down", 1).moved);
			t.close();
			return seen.size;`)
		t.Logf("virtualized 240-row list (hidden tab) took %v", time.Since(tVHidden).Round(time.Millisecond))
		if !strings.Contains(vHidden, "240") {
			t.Errorf("virtualized list in hidden tab must collect all 240 rows, got:\n%s", vHidden)
		}

		var vTab int
		user.eval(t, `chrome.tabs.create({ url: "`+pageURL("127.0.0.1", "orders", "orders-v-shown")+`&virtual=1", active: true }).then((t) => t.id)`, &vTab)
		eventually(t, "visible virtualized list loads", func() bool { return events.count("orders-v-shown", "load") == 1 })
		tVShown := time.Now()
		vShown := program(t, "", `
			const t = tab(`+strconv.Itoa(vTab)+`);
			const seen = new Map();
			do {
				for (const r of t.rows()) if (!r.header && r.cells.length >= 2) seen.set(r.cells[0], r.name);
			} while (t.scroll("down", 1).moved);
			return seen.size;`)
		t.Logf("virtualized 240-row list (visible tab) took %v", time.Since(tVShown).Round(time.Millisecond))
		if !strings.Contains(vShown, "240") {
			t.Errorf("virtualized list in visible tab must collect all 240 rows, got:\n%s", vShown)
		}
		call(t, "browser_close", map[string]any{"tab_id": vTab})

		t1 := time.Now()
		out := program(t, pageURL("127.0.0.1", "orders", "orders-delayed")+"&delay=350", `
			const t = openTab(PAGE);
			const seen = new Map();
			do {
				for (const r of t.rows()) if (!r.header) seen.set(r.id + ":" + r.name, r.name);
			} while (t.scroll("down", 10).moved);
			t.close();
			return seen.size;`)
		t.Logf("350ms-delayed 240-row list scroll+collect took %v", time.Since(t1).Round(time.Millisecond))
		if !strings.Contains(out, "240") {
			t.Errorf("delayed infinite scroll should collect all 240 rows, got:\n%s", out)
		}

		stallOut := program(t, pageURL("127.0.0.1", "orders", "orders-stalled")+"&delay=200&stall=1", `
			const t = openTab(PAGE);
			let last;
			do {
				last = t.scroll("down", 20);
			} while (last.moved);
			t.close();
			return last;`)
		if !strings.Contains(stallOut, `"incomplete":true`) || !strings.Contains(stallOut, "incomplete") {
			t.Errorf("stalled loader at end must report incomplete, got:\n%s", stallOut)
		}
	})

	// Global regex flag /.../g in browser_find must not skip alternating matching lines.
	t.Run("GlobalRegexFind", func(t *testing.T) {
		page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "orders", "orders-regex")})
		tab := openedTab(t, page)
		out := call(t, "browser_find", map[string]any{"tab_id": tab, "text": "/D100[1-6]/g", "limit": 20})
		if !strings.Contains(out, "Matched 6 of") {
			t.Errorf("global regex /D100[1-6]/g should match all 6 rows, got:\n%s", out)
		}
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})
}
