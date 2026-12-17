//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

// pageURL is the address of one of test/pages, run naming what it reports (common.js).
// host is 127.0.0.1 or localhost, two sites to Chrome.
func pageURL(host, page, run string) string {
	base := strings.TrimSuffix(strings.Replace(webURL, "127.0.0.1", host, 1), "index.html")
	return base + "pages/" + page + ".html?run=" + run
}

// program runs a script, as an agent does, with the address of a page as PAGE.
func program(t *testing.T, url, code string) string {
	t.Helper()
	return call(t, "run_script", map[string]any{"code": fmt.Sprintf("const PAGE = %q;\n", url) + code})
}

// reported is the last event of one type a page reported, nil without one.
func reported(run, typ string) map[string]any {
	events.mu.Lock()
	defer events.mu.Unlock()
	for i := len(events.list) - 1; i >= 0; i-- {
		if ev := events.list[i]; ev["host"] == run && ev["type"] == typ {
			return ev
		}
	}
	return nil
}

// openedTab reads the number off a result that shows a tab.
func openedTab(t *testing.T, out string) int {
	t.Helper()
	var tab int
	i := strings.Index(out, "Tab ")
	if i < 0 {
		t.Fatalf("no tab in:\n%s", out)
	}
	_, _ = fmt.Sscanf(out[i:], "Tab %d:", &tab)
	return tab
}

// userTab opens an address as the user does, shown in the window, and returns its number.
func userTab(t *testing.T, user *devtools, url, run string) int {
	t.Helper()
	var tab int
	user.eval(t, fmt.Sprintf(`chrome.tabs.create({ url: %q }).then((tab) => tab.id)`, url), &tab)
	eventually(t, "the user's page", func() bool { return events.count(run, "load") == 1 })
	return tab
}

// inPage runs an expression in the page itself, as the page's own script or the user would.
func inPage(t *testing.T, user *devtools, tab int, expr string, into any) {
	t.Helper()
	user.eval(t, fmt.Sprintf(`chrome.scripting.executeScript({ target: { tabId: %d }, world: "MAIN", func: () => (%s) }).then((r) => r[0].result ?? null)`, tab, expr), into)
}

// Work in web pages from a program and by single steps, in a headless browser.
func TestPages(t *testing.T) {
	user := linkExtension(t, "pages-profile", "--headless=new", pageURL("127.0.0.1", "index", "start"))
	eventually(t, "the user's page", func() bool { return events.count("start", "load") == 1 })

	// The page shows a page of another site, where something is chosen before saving outside.
	t.Run("EmbeddedPage", func(t *testing.T) {
		program(t, pageURL("127.0.0.1", "ads", "ads-program"), `
			const t = openTab(PAGE);
			t.select("排除的区域", "侧栏");
			t.check("手机上也排除");
			t.click("应用到网站");
			t.waitFor(/已应用/);
			t.click("保存");
			t.close();`)
		if ev := reported("ads-program", "apply"); ev["region"] != "侧栏" || ev["phones"] != true {
			t.Errorf("applied in the embedded page: %v", ev)
		}
		if ev := reported("ads-program", "save"); ev["applied"] != "侧栏" {
			t.Errorf("saved outside it: %v", ev)
		}

		page := call(t, "browser_open", map[string]any{"url": pageURL("localhost", "ads", "ads-steps")})
		tab := openedTab(t, page)
		call(t, "browser_type", map[string]any{"tab_id": tab, "element": webElement(t, page, "popup", "排除的区域"), "text": "页脚"})
		call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "应用到网站")})
		call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "保存")})
		if ev := reported("ads-steps", "save"); ev["applied"] != "页脚" {
			t.Errorf("saved by single steps: %v", ev)
		}
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})

	// A site the user keeps agents out of is not read where another page embeds it.
	t.Run("RefusedSiteStaysOut", func(t *testing.T) {
		config := filepath.Join(home, "config.json")
		site := strings.TrimSuffix(strings.Replace(webURL, "127.0.0.1", "localhost", 1), "/index.html")
		rules, _ := json.Marshal(map[string]any{"allow": []string{"*"}, "deny": []string{"site:" + site}})
		if err := os.WriteFile(config, rules, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.WriteFile(config, []byte(allowAll), 0o600) })
		page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "ads", "ads-refused")})
		if !strings.Contains(page, `button "保存"`) || strings.Contains(page, "排除的区域") || strings.Contains(page, "应用到网站") {
			t.Errorf("only the page around it is read:\n%s", page)
		}
		if out, ok := callMaybe(t, "browser_open", map[string]any{"url": pageURL("localhost", "library", "refused")}); ok || events.count("refused", "load") != 0 {
			t.Errorf("a refused site is not opened:\n%s", out)
		}
		if out, ok := callMaybe(t, "open_url", map[string]any{"url": pageURL("localhost", "library", "refused")}); ok || events.count("refused", "load") != 0 {
			t.Errorf("nor by open_url:\n%s", out)
		}
		call(t, "browser_close", map[string]any{"tab_id": openedTab(t, page)})
	})

	// The user filled in half of a form and hands it over: it is gone on with where it is, found
	// in the list of tabs (browser_open leaves the tab they are looking at alone).
	t.Run("HalfFilledForm", func(t *testing.T) {
		tab := userTab(t, user, pageURL("127.0.0.1", "signup", "half"), "half")
		inPage(t, user, tab, `(document.querySelector("[name=name]").value = "周宁", document.querySelector("[name=diet]").value = "不吃花生")`, nil)
		var before, after int
		user.eval(t, "chrome.tabs.query({}).then((tabs) => tabs.length)", &before)
		if list := call(t, "browser_tabs", map[string]any{}); !strings.HasPrefix(list[strings.Index(list, "tab "):], fmt.Sprintf("tab %d:", tab)) {
			t.Errorf("the tab the user is looking at comes first:\n%s", list)
		}
		program(t, "", `
			const t = tab("报名表");
			t.fill("年龄", 9); t.fill("出发日期", "2027-07-03"); t.select("营地", "森林营");
			t.fill("家长电话", "13800001111"); t.fill("邮箱", "a@example.com"); t.check("需要接送");
			t.click("提交报名");`)
		got, _ := json.Marshal(reported("half", "signup")["data"])
		if want := `{"age":"9","bus":"on","camp":"森林营","date":"2027-07-03","diet":"不吃花生","email":"a@example.com","name":"周宁","phone":"13800001111"}`; string(got) != want {
			t.Errorf("sent %s\nwant %s", got, want)
		}
		user.eval(t, "chrome.tabs.query({}).then((tabs) => tabs.length)", &after)
		if n := events.count("half", "load"); n != 1 || after != before {
			t.Errorf("the page loaded %d times and the tabs went from %d to %d", n, before, after)
		}
	})

	// A page to look something up in opens behind the one the user is looking at.
	t.Run("OpenURLStaysBehind", func(t *testing.T) {
		looking := userTab(t, user, pageURL("127.0.0.1", "signup", "looking"), "looking")
		out := call(t, "open_url", map[string]any{"url": pageURL("127.0.0.1", "library", "lookup")})
		eventually(t, "the page opened", func() bool { return events.count("lookup", "load") == 1 })
		var active struct{ ID int }
		user.eval(t, "chrome.tabs.query({ active: true }).then((tabs) => ({ ID: tabs[0].id }))", &active)
		if active.ID != looking {
			t.Errorf("the user looks at tab %d, not at %d:\n%s", active.ID, looking, out)
		}
		if found := program(t, "", `const t = tab("图书馆"); t.fill("查找图书", "灯塔", {submit: true}); return t.find(/海边的灯塔/).name;`); !strings.Contains(found, "6 月 18 日") {
			t.Errorf("found %s", found)
		}
	})

	// An agent asked to open an address the user has open does not get the tab they are looking
	// at: one that only meant to look scrolled and clicked in it (2026-12-18). One they are not
	// looking at comes back with what they filled in, said to be theirs.
	t.Run("OpenLeavesTheUsersTab", func(t *testing.T) {
		other := userTab(t, user, pageURL("127.0.0.1", "signup", "other"), "other")
		looking := userTab(t, user, pageURL("127.0.0.1", "library", "front"), "front")
		inPage(t, user, other, `document.querySelector("input").value = "周宁"`, nil)
		out := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "library", "front")})
		if strings.Contains(out, fmt.Sprintf("Tab %d:", looking)) || !strings.Contains(out, fmt.Sprintf("open in tab %d", looking)) || events.count("front", "load") != 2 {
			t.Errorf("the tab the user looks at was handed over:\n%s", out)
		}
		out = call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "signup", "other")})
		if !strings.Contains(out, fmt.Sprintf("Tab %d:", other)) || !strings.Contains(out, "one of the user's tabs") || !strings.Contains(out, "周宁") || events.count("other", "load") != 1 {
			t.Errorf("the user's other tab is not returned as theirs:\n%s", out)
		}
	})

	// A list that loads as it is scrolled, inside a page that does not scroll.
	t.Run("ScrolledRegion", func(t *testing.T) {
		out := program(t, pageURL("127.0.0.1", "orders", "orders"), `
			const t = openTab(PAGE);
			for (let i = 0; i < 30 && t.scroll("down", 3, {role: "scrollarea"}).down; i++);
			const want = t.rows().filter(r => r.cells[4] === "缺货" && r.cells[2] === "青岛");
			t.click(t.elements({name: "标记"}).find(e => e.row === want[0].id));
			return [t.rows().length, want.length, want[0].cells[0]].join(" ");`)
		ev := reported("orders", "mark")
		if !strings.Contains(out, "241 7 ") && !strings.Contains(out, "240 ") || ev == nil || !strings.Contains(out, ev["id"].(string)) {
			t.Errorf("marked %v:\n%s", ev, out)
		}
	})

	// The numbers an agent has of a page name nothing on the page that comes after it, nor once
	// the extension has started anew: "cancel the order" of the one would be that of the other.
	t.Run("OldNumbers", func(t *testing.T) {
		first := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "ads", "numbers")})
		tab := openedTab(t, first)
		old := []int{webElement(t, first, "button", "保存"), webElement(t, first, "button", "应用到网站")}
		gone := func(when string) {
			t.Helper()
			for _, n := range old {
				if out, ok := callMaybe(t, "browser_click", map[string]any{"tab_id": tab, "element": n}); ok {
					t.Errorf("element %d was clicked %s:\n%s", n, when, out)
				}
			}
			if events.count("numbers", "save")+events.count("numbers", "apply") != 0 {
				t.Errorf("something was clicked %s", when)
			}
		}
		again := call(t, "browser_navigate", map[string]any{"tab_id": tab, "url": pageURL("127.0.0.1", "ads", "numbers")})
		gone("after the page was loaded anew")
		old = []int{webElement(t, again, "button", "保存"), webElement(t, again, "button", "应用到网站")}
		user.restartWorker(t)
		inPage(t, user, tab, `location.reload()`, nil)
		eventually(t, "the page loaded again", func() bool { return events.count("numbers", "load") >= 6 })
		call(t, "browser_read", map[string]any{"tab_id": tab})
		gone("after the extension had forgotten the page")
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})

	t.Run("ExistingPassword", func(t *testing.T) {
		tab := openedTab(t, call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "library", "reveal")}))
		defer call(t, "browser_close", map[string]any{"tab_id": tab})
		inPage(t, user, tab, `(document.body.innerHTML='<input type=password aria-label="Pass" value="private567">',0)`, nil)
		read := func() string { return call(t, "browser_read", map[string]any{"tab_id": tab}) }
		webElement(t, read(), "securefield", "Pass")
		inPage(t, user, tab, `(document.body.innerHTML='<input aria-label="Visible" value="private567">',0)`, nil)
		out := read()
		if strings.Contains(out, "private567") || !strings.Contains(out, "Visible") {
			t.Fatalf("replacement field: %s", out)
		}
	})

	// A button that is another one by the time it would be clicked is not clicked: what the
	// user is asked about is what is done.
	t.Run("ChangedButton", func(t *testing.T) {
		page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "library", "changed")})
		tab := openedTab(t, page)
		inPage(t, user, tab, `(() => {
			const button = document.body.appendChild(document.createElement("button"));
			button.textContent = "下一步";
			button.onclick = () => { button.dataset.clicked = button.textContent; };
			const { port1, port2 } = new MessageChannel();
			let n = 0;
			port1.onmessage = () => { button.textContent = `+"`第 ${n++} 步`"+`; port2.postMessage(0); };
			window.turn = () => port2.postMessage(0);
			return 0;
		})()`, nil)
		page = call(t, "browser_read", map[string]any{"tab_id": tab})
		inPage(t, user, tab, `(turn(), 0)`, nil)
		out, ok := callMaybe(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "下一步")})
		var clicked string
		inPage(t, user, tab, `[...document.querySelectorAll("button")].at(-1).dataset.clicked ?? ""`, &clicked)
		if ok || clicked != "" {
			t.Errorf("clicked %q:\n%s", clicked, out)
		}
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})

	// Return sends a form only with what was written in it, by the button that was judged: a
	// field may write a number its own way, not make another of it.
	t.Run("SentAsWritten", func(t *testing.T) {
		page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "library", "sent")})
		tab := openedTab(t, page)
		inPage(t, user, tab, `(() => {
			window.sent = [];
			document.body.insertAdjacentHTML("beforeend", "<form id=pay action='/publish'><input aria-label=金额><input aria-label=整数><input aria-label=口令><input aria-label=税额><input aria-label=密码 type=password>" +
				"<select aria-label=地址><option value=a>公司</option><option value=b>公司</option></select>" +
				"<button formaction='/draft'>保存草稿</button><button>发布</button></form>" +
				"<form id=mail><input aria-label=主题><input aria-label=收件人 required><button>寄出</button></form>");
			for (const form of document.querySelectorAll("#pay,#mail")) form.onsubmit = (event) => { event.preventDefault(); sent.push(event.submitter?.textContent ?? ""); };
			const at = (name) => document.querySelector("[aria-label=" + name + "]");
			at("金额").onchange = ({ target }) => { target.value = Number(target.value).toFixed(2); };
			at("整数").oninput = ({ target }) => { target.value = target.value.replace(/\D/g, ""); };
			at("口令").oninput = ({ target }) => { target.type = "password"; };
			at("税额").onkeydown = ({ target }) => { target.value = "1234"; };
			at("密码").oninput = ({ target }) => { target.type = "text"; };
			at("地址").onchange = ({ target }) => { target.value = "a"; };
			return 0;
		})()`, nil)
		page = call(t, "browser_read", map[string]any{"tab_id": tab})
		for _, c := range []struct {
			role, name, text string
			sent             string // what the submit event names, "" when nothing is to be sent
		}{
			{"textfield", "金额", "12", "保存草稿"},
			{"textfield", "整数", "12.34", ""},
			{"textfield", "口令", "tulip-77", ""},
			{"textfield", "税额", "12.34", ""},
			{"securefield", "密码", "tulip-78", ""},
			{"popup", "地址", "b", ""},
			{"textfield", "主题", "你好", ""},
		} {
			inPage(t, user, tab, `(sent.length = 0)`, nil)
			out, ok := callMaybe(t, "browser_type", map[string]any{"tab_id": tab, "element": webElement(t, page, c.role, c.name), "text": c.text, "submit": true})
			var sent []string
			inPage(t, user, tab, `sent`, &sent)
			if ok != (c.sent != "") || strings.Join(sent, ",") != c.sent || strings.Contains(out, "tulip") {
				t.Errorf("%s: sent %q:\n%s", c.name, sent, out)
			}
		}
		// Nor is a password quoted once the page shows it plainly.
		if out := call(t, "browser_read", map[string]any{"tab_id": tab}); strings.Contains(out, "tulip") {
			t.Errorf("a password is read back:\n%s", out)
		}
		if out := program(t, "", fmt.Sprintf(`return tab(%d).elements()`, tab)); strings.Contains(out, "tulip") {
			t.Errorf("a program gets a password:\n%s", out)
		}
		program(t, "", fmt.Sprintf(`tab(%d).fill("金额", "7", {submit: true})`, tab))
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})

	// A button that turns into another one, or comes to stand in another row, as it is pressed, or a press the user ends by
	// shutting the site, comes to no click.
	t.Run("PressCutShort", func(t *testing.T) {
		page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "library", "cut")})
		tab := openedTab(t, page)
		inPage(t, user, tab, `(() => {
			window.clicked = [];
			for (const name of ["继续", "按住"]) {
				const button = document.body.appendChild(document.createElement("button"));
				button.textContent = name;
				button.onclick = () => clicked.push(button.textContent);
				if (name === "继续") button.onmousedown = () => { button.textContent = "删除记录"; };
			}
			document.body.insertAdjacentHTML("beforeend", "<ul><li><span>东京</span> <button>删除</button></li></ul>");
			const row = document.body.lastElementChild.firstElementChild; // the list is made anew as a field is left
			row.lastElementChild.onmousedown = () => { row.firstElementChild.textContent = "大阪"; };
			row.lastElementChild.onclick = () => clicked.push(row.textContent);
			return 0;
		})()`, nil)
		page = call(t, "browser_read", map[string]any{"tab_id": tab})
		if out, ok := callMaybe(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "继续")}); ok {
			t.Errorf("said to be clicked:\n%s", out)
		}
		if out, ok := callMaybe(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "删除")}); ok {
			t.Errorf("another row is deleted than agreed to:\n%s", out)
		}
		config := filepath.Join(home, "config.json")
		t.Cleanup(func() { _ = os.WriteFile(config, []byte(allowAll), 0o600) })
		shut := time.AfterFunc(time.Second, func() {
			rules, _ := json.Marshal(map[string]any{"allow": []string{"*"}, "deny": []string{"site:" + strings.TrimSuffix(webURL, "/index.html")}})
			_ = os.WriteFile(config, rules, 0o600)
		})
		defer shut.Stop()
		if out, ok := callMaybe(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "按住"), "hold": 3}); ok {
			t.Errorf("said to be held:\n%s", out)
		}
		time.Sleep(3 * time.Second)
		var clicked []string
		inPage(t, user, tab, `clicked`, &clicked)
		if len(clicked) != 0 {
			t.Errorf("clicked %q", clicked)
		}
		_ = os.WriteFile(config, []byte(allowAll), 0o600)
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})

	// What lies over a button is named and keeps it from being clicked through; what lets
	// the click pass, or stands for the control, does not.
	t.Run("CoveredButton", func(t *testing.T) {
		page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "notice", "notice")})
		tab := openedTab(t, page)
		daily := map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "领取今日积分")}
		if out, ok := callMaybe(t, "browser_click", daily); ok || !strings.Contains(out, "隐私说明更新") || events.count("notice", "daily") != 0 {
			t.Errorf("the click says what is in the way:\n%s", out)
		}
		call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "知道了")})
		call(t, "browser_click", daily)
		call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "checkbox", "订阅周报")})
		if events.count("notice", "daily") != 1 || events.count("notice", "news") != 1 {
			t.Errorf("clicks that can be made: %d, %d", events.count("notice", "daily"), events.count("notice", "news"))
		}
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})

	// Chrome answers a dialog of a tab that does not show for the user: the agent is told,
	// and the page's own functions are as they were afterwards.
	t.Run("DialogBehind", func(t *testing.T) {
		page := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "drafts", "drafts")})
		tab := openedTab(t, page)
		inPage(t, user, tab, `(window.before = [alert, confirm, prompt], 0)`, nil)
		out := call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "整理旧草稿")})
		if ev := reported("drafts", "clean"); ev["yes"] != false || !strings.Contains(out, "旧的会议记录") || !strings.Contains(out, "browser_show") {
			t.Errorf("the page got %v:\n%s", ev, out)
		}
		var same bool
		inPage(t, user, tab, `[alert, confirm, prompt].every((f, i) => f === before[i])`, &same)
		if !same {
			t.Error("the page's dialog functions were left changed")
		}
		call(t, "browser_close", map[string]any{"tab_id": tab})
	})
}

// The dialogs Chrome shows, and the way through the window, in a browser on the screen:
// Chrome brings itself to the front for a dialog, so the Mac has to be free.
func TestPagesOnScreen(t *testing.T) {
	needsFocus(t)
	user := linkExtension(t, "screen-profile", "--no-startup-window")
	open := func(page, run string) int { // a window of the user's, behind the others
		t.Helper()
		var tab int
		user.eval(t, fmt.Sprintf(`chrome.windows.create({ url: %q, focused: false, left: %d, top: %d, width: 900, height: 700 }).then((w) => w.tabs[0].id)`,
			pageURL("127.0.0.1", page, run), int(originX)+40, int(originY)+40), &tab)
		eventually(t, "the page", func() bool { return events.count(run, "load") == 1 })
		return tab
	}
	standInForUser(t)
	front := platform.FrontmostPID()
	still := func(t *testing.T) {
		t.Helper()
		eventually(t, "the user's app is in front again", func() bool { return platform.FrontmostPID() == front })
	}

	asks := open("drafts", "shown")
	t.Run("Dialogs", func(t *testing.T) {
		tab := asks
		page := call(t, "browser_read", map[string]any{"tab_id": tab})
		press := func(name string) string {
			t.Helper()
			return call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", name)})
		}
		answer := func(args map[string]any) string {
			t.Helper()
			args["tab_id"] = tab
			return call(t, "browser_dialog", args)
		}
		if out := press("同步"); !strings.Contains(out, "已同步 2 篇草稿") {
			t.Errorf("an alert is told of:\n%s", out)
		}
		still(t)
		answer(map[string]any{"action": "accept"})
		if reported("shown", "sync") == nil {
			t.Error("the page goes on after an alert")
		}
		press("整理旧草稿")
		answer(map[string]any{"action": "dismiss"})
		if ev := reported("shown", "clean"); ev["yes"] != false {
			t.Errorf("dismissed, the page got %v", ev)
		}
		press("整理旧草稿")
		answer(map[string]any{"action": "accept"})
		if ev := reported("shown", "clean"); ev["yes"] != true {
			t.Errorf("accepted, the page got %v", ev)
		}
		press("改名")
		if out := answer(map[string]any{"action": "accept", "text": "端午计划"}); !strings.Contains(out, "端午计划") {
			t.Errorf("the page's answer comes back:\n%s", out)
		}
		if ev := reported("shown", "rename"); ev["name"] != "端午计划" {
			t.Errorf("the prompt gave the page %v", ev)
		}
		still(t)

		out := program(t, "", `
			const t = tab(`+strconv.Itoa(tab)+`);
			const r = t.click("同步"); t.accept();
			t.click("改名"); t.accept("旅行清单");
			return [r.dialog, t.find(/已改名/).name];`)
		if !strings.Contains(out, "已同步") || !strings.Contains(out, "已改名为 旅行清单") {
			t.Errorf("a program answers them:\n%s", out)
		}
	})

	// The embedded page by the window's own elements, from a tab that did not show.
	t.Run("ThroughTheWindow", func(t *testing.T) {
		program(t, pageURL("127.0.0.1", "ads", "window"), `
			const w = openTab(PAGE).window();
			w.select("排除的区域", "侧栏");
			w.click("应用到网站");
			w.waitFor(/已应用/);
			w.click("保存");
			w.waitFor(/已保存/);`)
		if ev := reported("window", "save"); ev["applied"] != "侧栏" {
			t.Errorf("saved %v", ev)
		}
		still(t)
		if ev := reported("shown", "load"); ev != nil {
			var showing string
			user.eval(t, "chrome.tabs.query({ active: true }).then((tabs) => tabs.map((tab) => tab.url).join(' '))", &showing)
			if !strings.Contains(showing, "run=shown") {
				t.Errorf("the window is back at the user's tab, not at %s", showing)
			}
		}
	})

	// Two windows of one site in the same place, one with a question open: it is not the other's.
	// Chrome shows those of the window last active, which the dialogs above have made this one.
	t.Run("TwoWindows", func(t *testing.T) {
		other, answered := open("drafts", "other"), events.count("shown", "clean")
		user.eval(t, fmt.Sprintf(`chrome.tabs.get(%d).then((tab) => chrome.windows.update(tab.windowId, { focused: false, left: %d, top: %d }))`, other, int(originX)+60, int(originY)+60), nil)
		inPage(t, user, asks, `(document.querySelector("#list").append(document.createElement("li")), 0)`, nil) // one to put away
		inPage(t, user, other, `(document.body.appendChild(document.createElement("button")).textContent = "改名字", 0)`, nil)
		page := call(t, "browser_read", map[string]any{"tab_id": asks})
		if out := call(t, "browser_click", map[string]any{"tab_id": asks, "element": webElement(t, page, "button", "整理旧草稿")}); !strings.Contains(out, "browser_dialog") {
			t.Fatalf("no question:\n%s", out)
		}
		still(t)
		if out, ok := callMaybe(t, "browser_click", map[string]any{"tab_id": other, "element": webElement(t, call(t, "browser_read", map[string]any{"tab_id": other}), "button", "改名字"), "hold": 1.5}); !ok || strings.Contains(out, "browser_dialog") {
			t.Errorf("the other window's question is taken for this one's:\n%s", out)
		}
		if out, ok := callMaybe(t, "browser_dialog", map[string]any{"tab_id": other, "action": "accept"}); ok || events.count("shown", "clean") != answered {
			t.Errorf("answered from the wrong tab:\n%s", out)
		}
		call(t, "browser_dialog", map[string]any{"tab_id": asks, "action": "accept"})
		if ev := reported("shown", "clean"); ev["yes"] != true || events.count("shown", "clean") != answered+1 {
			t.Errorf("its own tab still answers it: %v", ev)
		}
		still(t)
	})

	// What floats over the middle of a button does not get the press meant for that.
	t.Run("MiddleCovered", func(t *testing.T) {
		tab := open("library", "middle")
		inPage(t, user, tab, `(() => {
			window.pressed = [];
			document.body.insertAdjacentHTML("beforeend", "<div style='position:relative;width:240px;height:80px'><button id=big style='width:240px;height:80px'>整块</button><button id=dot style='position:absolute;left:106px;top:26px;width:28px;height:28px'>x</button></div>");
			for (const id of ["big", "dot"]) document.getElementById(id).onclick = (event) => pressed.push(id + event.isTrusted);
			return 0;
		})()`, nil)
		page := call(t, "browser_read", map[string]any{"tab_id": tab})
		call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "整块"), "mode": "window"})
		var pressed []string
		eventually(t, "the press", func() bool { inPage(t, user, tab, `pressed`, &pressed); return len(pressed) > 0 })
		if strings.Join(pressed, ",") != "bigtrue" {
			t.Errorf("pressed %q", pressed)
		}
		still(t)
	})
}
