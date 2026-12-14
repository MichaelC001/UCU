// Checks by program what an agent seldom runs into: dialogs in the tab that shows and in one
// that does not, and an embedded page through the window. Open the index page of test/pages
// (go run ./test/pages) in the browser with the extension, then: ucu script test/pages/check.js
const index = tabs().find((t) => t.title === "测试网页" && t.url);
assert(index, "open the index page of test/pages first");
const base = index.url.replace(/(index\.html)?(\?.*)?$/, "");
const run = "check" + Date.now();
// Printed as it goes: a program has two minutes, and what it got to by then stays told.
const check = (name, ok, got) => print(`${ok ? "通过" : "没通过"}  ${name}${ok ? "" : "：" + JSON.stringify(got)}`);
// Each has a tab of its own, closed after it: one that does not get on leaves the next alone.
const attempt = (name, f, page = "drafts") => {
  let t;
  try { f((t = openTab(`${base}${page}.html?run=${run}`))); } catch (e) { check(name, false, String(e)); }
  try { t?.close(); } catch (e) { print(`${name}：标签页没有关上`); }
};
// What the pages report, whatever the tools say.
const last = (type) => {
  const t = openTab(`${base}log?run=${run}`), all = t.read().split(/(?={"at":)/).filter((l) => l.includes(`"type":"${type}"`));
  t.close();
  return all.length ? JSON.parse(all[all.length - 1]).event : null;
};

attempt("后台标签页的确认框", (behind) => {
  const r = behind.click("整理旧草稿"), got = last("clean");
  check("后台标签页的确认框被浏览器取消，并告诉智能体", got?.yes === false && /旧的会议记录/.test(r.text), { r, got });
});
attempt("后台标签页的输入框", (behind) => {
  const r = behind.click("改名"), got = last("rename");
  check("后台标签页的输入框被浏览器取消，并告诉智能体", got && got.name === null && /新的名字/.test(r.text), { r, got });
});

attempt("提示框", (t) => {
  t.window(); // the tab shows in its window from here on
  const r = t.click("同步");
  check("提示框的内容能读到", /已同步 2 篇草稿/.test(JSON.stringify(r.dialog)), r);
  t.accept();
  t.waitFor("同步完成");
  check("提示框按确定后网页继续", !!last("sync"), null);
});
attempt("确认框选取消", (t) => {
  t.window();
  t.click("整理旧草稿"); t.dismiss();
  t.waitFor("没有归档");
  check("确认框选取消", last("clean")?.yes === false, last("clean"));
});
attempt("确认框选确定", (t) => {
  t.window();
  t.click("整理旧草稿"); t.accept();
  t.waitFor("已归档");
  check("确认框选确定", last("clean")?.yes === true, last("clean"));
});
attempt("输入框", (t) => {
  t.window();
  t.click("改名"); t.accept("端午计划");
  t.waitFor("已改名为 端午计划");
  check("输入框写字后确定", last("rename")?.name === "端午计划", last("rename"));
});
for (const leave of [false, true]) attempt(leave ? "离开" : "留下", (t) => {
  const w = t.window();
  w.click("正在写"); w.type("没写完"); // the question comes only after input like the user's
  const r = t.goto(index.url), at = () => tabs().find((x) => x.id === t.id).url;
  check("离开前的询问能读到", r?.dialog?.kind === "leave", r);
  if (leave) t.accept(); else t.dismiss();
  check(leave ? "选离开后到了新页面" : "选留下后还在原来的页面", at().includes("drafts") !== leave, at());
  if (!leave) t.fill("正在写", ""); // or closing the tab asks again
});
attempt("窗口方式", (t) => {
  const w = t.window();
  w.select("排除的区域", "侧栏");
  w.click("应用到网站");
  w.waitFor(/已应用/);
  w.click("保存");
  w.waitFor(/已保存/);
  check("用窗口方式在嵌入页面里选择，再到外层保存", last("save")?.applied === "侧栏", last("save"));
}, "ads");
