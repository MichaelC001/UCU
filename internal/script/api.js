// What a program can use. The daemon does the work (internal/engine/program*.go); this
// shapes the requests. Requests are answered before the function returns, so a program may
// await a call or not.
(function (send, savedStore) {
  "use strict";
  const { parse, stringify } = JSON;
  const LAST_LINE = 100000; // this file is evaluated below the program's last possible line
  const lineNow = () => {
    for (const m of (new Error().stack || "").matchAll(/:(\d+)(?::\d+)?\)?$/gm)) if (+m[1] < LAST_LINE) return +m[1];
    return 0;
  };
  const ask = (op, args) => {
    const reply = parse(send(stringify({ op, line: lineNow(), args: args ?? {} })));
    if (reply.error) throw new Error(reply.error);
    return reply.value;
  };

  const FIELDS = ["id", "role", "name", "value", "nth"];
  const text = (v) => (v instanceof RegExp ? { re: v.source, i: v.flags.includes("i") } : v === undefined ? v : { is: String(v) });
  const aim = (t) => {
    if (t === undefined) return undefined;
    if (typeof t === "string") return t === "" ? { name: text(t) } : { text: t };
    if (typeof t === "number") return { id: t };
    if (t instanceof RegExp) return { textMatch: text(t) };
    if (Array.isArray(t) && t.length === 2) return { x: +t[0], y: +t[1] };
    if (t && typeof t === "object") {
      if (t.id !== undefined) return { id: t.id, ref: t.ref, role: t.role, name: t.role === undefined ? undefined : text(t.name ?? "") };
      if (typeof t.x === "number" && typeof t.y === "number") return { x: t.x, y: t.y };
      const odd = Object.keys(t).filter((k) => !FIELDS.includes(k));
      if (!odd.length && (t.role || t.name !== undefined || t.value !== undefined)) {
        return { role: t.role, name: text(t.name), value: text(t.value), nth: t.nth };
      }
    }
    throw new TypeError("a target is \"its name\", {role, name, value, nth}, an element, or [x, y]; got " + stringify(t));
  };

  const appFor = (name, win) => {
    if (name && typeof name === "object") name = name.app;
    if (typeof name === "number") name = String(name);
    if (typeof name !== "string" || !name.trim()) throw new TypeError("app(name) takes an app's name");
    const at = { app: name, window: win == null ? "" : String(win) };
    const act = (tool, target, args) => ask("act", { ...at, tool, target: aim(target), args: args ?? {} });
    const look = (target, opts) => ask("find", { ...at, target: aim(target), ...opts });
    return Object.freeze({
      ...at,
      window: (w) => appFor(name, w),
      elements: (target) => ask("elements", { ...at, target: aim(target) }),
      rows: (list) => {
        const rows = [];
        let all = ask("elements", at);
        // The outermost list each element is in. A tree left of a wider list is a sidebar:
        // File Explorer's and Finder's have a selected row of their own, one file too many.
        let top = null;
        const lists = [], within = all.map((e) => {
          if (top && e.depth <= top.depth) top = null;
          if (!top && /^(outline|table|list|browser|grid|collection)$/.test(e.role)) lists.push(top = e);
          return top;
        });
        const left = (e) => e.x - e.w / 2, up = (e) => e.y - e.h / 2;
        const beside = (s, m) => left(m) >= left(s) + s.w - 4 && m.w >= 1.3 * s.w
          && Math.min(up(s) + s.h, up(m) + m.h) - Math.max(up(s), up(m)) >= Math.min(s.h, m.h) / 2;
        const sidebars = list !== undefined ? [] : lists.filter((s) => s.role === "outline" && lists.some((m) => m !== s && beside(s, m)));
        all = all.filter((e, i) => !sidebars.includes(within[i]));
        if (list !== undefined) {
          const lists = ask("elements", { ...at, target: aim(list) }).filter((e) => /^(outline|table|list|browser)$/.test(e.role));
          const { id } = lists.length === 1 ? lists[0] : look(list), from = all.findIndex((e) => e.id === id);
          const to = all.findIndex((e, i) => i > from && e.depth <= all[from].depth);
          all = all.slice(from, to < 0 ? undefined : to);
        }
        for (const e of all) {
          if (e.row) rows.push({ id: e.id, ref: e.ref, role: e.role, name: e.name, selected: !!e.selected, x: e.x, y: e.y, depth: e.depth, cells: e.cells ?? (e.name ? [e.name] : []), ended: !!e.cells });
          else if (rows.length && e.depth > rows.at(-1).depth && !rows.at(-1).ended) {
            const text = e.name || e.value;
            if (text !== undefined && text !== "") rows.at(-1).cells.push(text);
          } else if (rows.length) rows.at(-1).ended = true;
        }
        return rows.map(({ depth, ended, ...row }) => row);
      },
      exists: (target) => ask("exists", { ...at, target: aim(target) }),
      find: look,
      waitFor: (target, opts) => look(target, { timeout: 5000, ...opts, any: true }),
      waitGone: (target, opts) => look(target, { timeout: 5000, ...opts, gone: true }),
      click: (target, opts) => act("click", target, opts),
      type: (what, target, opts) => act("type_text", target, { ...opts, text: String(what) }),
      press: (key, opts) => act("press_key", undefined, { ...opts, key }),
      fill: (target, value, opts) => ask("fill", { ...at, target: aim(target), value: String(value), args: opts ?? {} }),
      select: (target, option, opts) => ask("select", { ...at, target: aim(target), value: String(option), args: opts ?? {} }),
      check: (target, on = true) => ask("check", { ...at, target: aim(target), on: !!on }),
      scroll: (direction, amount, target) => {
        const pages = (v) => v === undefined || typeof v === "number";
        if (!pages(amount) && pages(target)) [amount, target] = [target, amount]; // scroll("down", "Table")
        if (typeof direction !== "string" || !pages(amount)) throw new TypeError('write scroll("down", 2, target): the direction (up, down, left, right), how many pages, and where, the last two optional');
        return act("scroll", target, { direction, amount });
      },
      hover: (target, opts) => act("hover", target, opts),
      action: (target, name, opts) => act("perform_action", target, { ...opts, action: name }),
      drag: (from, to, opts) => ask("drag", { ...at, target: aim(from), to: aim(to), args: opts ?? {} }),
      menu: (path, opts) => act("invoke_menu", undefined, { ...opts, path: Array.isArray(path) ? path.join(" > ") : path }),
      manage: (what, opts) => act("manage_window", undefined, { ...opts, action: what }),
      windows: () => ask("windows", at),
      ocr: () => ask("ocr", at),
      screenshot: () => ask("screenshot", at),
    });
  };

  // A tab of the browser: the functions of an app that a page has, by the same names.
  const tabFor = (id, ambiguous = false) => {
    const on = (op, args) => ask("web." + op, { tab: id, ...(ambiguous ? { ambiguous: true } : {}), ...args });
    const look = (target, opts) => on("find", { target: aim(target), ...opts });
    const inWindow = (name, instead) => [name, () => { throw new Error(`a tab has no ${name}${instead ? `: ${instead}` : ""}. Its window has: t.window().${name}(...)`); }];
    return Object.freeze({
      id,
      elements: (target) => on("elements", { target: aim(target) }),
      rows: (list) => on("rows", { target: aim(list) }),
      exists: (target) => on("exists", { target: aim(target) }),
      find: look,
      waitFor: (target, opts) => look(target, { timeout: 10000, ...opts, any: true }),
      waitGone: (target, opts) => look(target, { timeout: 10000, ...opts, gone: true }),
      click: (target, opts) => on("click", { target: aim(target), args: opts ?? {} }),
      fill: (target, value, opts) => on("fill", { target: aim(target), value: String(value), args: opts ?? {} }),
      select: (target, option, opts) => on("select", { target: aim(target), value: String(option), args: opts ?? {} }),
      check: (target, state = true) => on("check", { target: aim(target), on: !!state }),
      scroll: (direction, amount, target) => {
        const pages = (v) => v === undefined || typeof v === "number";
        if (!pages(amount) && pages(target)) [amount, target] = [target, amount];
        if (typeof direction !== "string" || !pages(amount)) throw new TypeError('write scroll("down", 2, target): the direction (up, down, left, right), how many screens, and which region, the last two optional');
        return on("scroll", { target: aim(target), args: { direction, pages: amount } });
      },
      drag: (from, to, opts) => on("drag", { target: aim(from), to: aim(to), args: opts ?? {} }),
      read: (opts) => on("read", { args: opts ?? {} }),
      goto: (url) => on("goto", { value: String(url) }),
      close: () => on("close"),
      dialog: () => on("dialog"),
      accept: (text) => on("answer", { value: "accept", args: text === undefined ? {} : { text: String(text) } }),
      dismiss: () => on("answer", { value: "dismiss" }),
      window: () => { const at = on("window"); return appFor(at.app, at.window); },
      screenshot: () => on("screenshot"),
      press: (key, target) => on("press", { value: String(key), target: aim(target) }),
      hover: (target) => on("hover", { target: aim(target) }),
      ...Object.fromEntries([inWindow("type", "use fill"), ...["action", "menu", "manage", "ocr"].map((name) => inWindow(name))]),
    });
  };
  const tab = (which) => {
    if (which && typeof which === "object") which = which.id; // one of tabs()
    if (typeof which === "number") return tabFor(which);
    const got = ask("web.tab", { value: which === undefined ? "" : String(which) });
    return tabFor(got.id, got.ambiguous === true);
  };

  let printed = "";
  const show = (v) => (typeof v === "string" ? v : v instanceof Error ? String(v) : stringify(v) ?? String(v));
  const print = (...values) => {
    if (printed.length <= 16000) printed += values.map(show).join(" ") + "\n";
  };
  const parseDurationMs = (v) => {
    if (typeof v === "string") {
      const m = /^\s*(\d+(?:\.\d+)?)\s*(ms|s|sec|secs|second|seconds)\s*$/i.exec(v);
      if (m) {
        const n = Number(m[1]);
        if (Number.isFinite(n) && n >= 0) return m[2].toLowerCase() === "ms" ? n : n * 1000;
      }
    } else if (v && typeof v === "object" && !Array.isArray(v)) {
      const hasMs = "ms" in v;
      const hasSec = "seconds" in v || "s" in v;
      if (hasMs && !hasSec && typeof v.ms === "number" && Number.isFinite(v.ms) && v.ms >= 0) return v.ms;
      if (hasSec && !hasMs) {
        const sec = "seconds" in v ? v.seconds : v.s;
        if (typeof sec === "number" && Number.isFinite(sec) && sec >= 0) return sec * 1000;
      }
    }
    throw new TypeError('sleep requires a unit: use sleepMs(500) or sleep("1s") / sleep("500ms")');
  };
  const sleepMs = (ms) => {
    if (typeof ms !== "number" || !Number.isFinite(ms) || ms < 0) {
      throw new TypeError("sleepMs(ms) takes milliseconds as a number, e.g. sleepMs(500)");
    }
    return ask("sleep", { ms });
  };
  const timers = [];
  let timerId = 0;
  const g = globalThis;
  Object.assign(g, {
    app: (name, win) => appFor(name, win),
    open: (name) => { const at = ask("open", { app: name }); return appFor(at?.app ?? name, at?.window); },
    tab,
    tabs: () => ask("web.tabs"),
    openTab: (url, opts) => tabFor(ask("web.open", { value: String(url), args: opts ?? {} })),
    apps: () => ask("tool", { tool: "list_apps", args: {} }).text,
    tool: (name, args) => ask("tool", { tool: name, args: args ?? {} }),
    sleepMs,
    sleep: (duration) => ask("sleep", { ms: parseDurationMs(duration) }),
    assert: (ok, message) => { if (!ok) throw new Error("assert: " + (message ?? "the condition does not hold")); },
    help: (about) => print(ask("help", { about: String(about ?? "") })),
    print,
    console: { log: print, info: print, warn: print, error: print, debug: print },
    store: parse(savedStore || "{}"),
    // Models pause with setTimeout out of habit.
    setTimeout: (f, ms, ...args) => { timers.push({ id: ++timerId, at: +ms || 0, f: () => f(...args) }); return timerId; },
    clearTimeout: (id) => { const i = timers.findIndex((t) => t.id === id); if (i >= 0) timers.splice(i, 1); },
  });

  let end; // how the program's promise settled
  return {
    // QuickJS rejects with uncatchable JS_NULL when OOM happens without heap left to allocate
    // an InternalError; wrapping in try/catch separates that from a script's own `throw null`.
    run: (program) => {
      (async () => {
        try { return await program(); }
        catch (error) { end = { error }; }
      })().then((value) => { if (!end) end = { value }; }, (error) => { end = { error: error === null ? new Error("out of memory") : error }; });
    },
    ended: () => !!end,
    failure: () => end?.error,
    failed: () => !!end && "error" in end,
    // timer waits for the next one and runs it; false when there is none.
    timer: () => {
      if (!timers.length) return false;
      timers.sort((a, b) => a.at - b.at);
      const t = timers.shift();
      if (t.at > 0) ask("sleep", { ms: t.at });
      for (const o of timers) o.at = Math.max(0, o.at - t.at);
      t.f();
      return true;
    },
    result: () => stringify({ value: end && end.value !== undefined ? show(end.value) : "", printed }),
    store: () => stringify(g.store ?? {}),
  };
})
