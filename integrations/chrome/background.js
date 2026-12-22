// The UCU extension's service worker. It connects to the ucu daemon through Chrome native
// messaging and runs the tab commands the daemon sends. Whether an agent may use a site is
// decided by the daemon (the user's approvals); before running a command this side makes
// sure the tab is still on the site the daemon just checked. The tabs an agent opens are
// kept in a tab group of its session (groups.js), behind the tab the user is looking at:
// so are the tabs a page opens when an agent clicks in it.
//
// Received: { id, command, args }
// Replied:  { id, ok: true, result }  or  { id, ok: false, code, error }
// Each command's args and result are typed on the daemon's side in internal/browser/commands.go.

import { addToGroup, closeGroup, groupWindow, sessionGroup } from "./groups.js";
import { unwatchDialogs, watchDialogs } from "./dialogs.js";
import { CommandError, frameOfElement, frameTree, linesOf, originOf, readDocuments, keptInView, readRows, runInPage, sitesIn, throughParents } from "./frames.js";
import { findLines, listing } from "./listing.js";
import { cancelCall, changesSince, quietFor } from "./collect.js";
import { instance } from "./numbers.js";
import { checkScrollEnd, clickElement, coverOf, finishDialogWatch, focusElement, hoverElement, pointOf, pressAlong, scrollPage, spotsOf, subjectOf, typeIntoElement, unusableOf, waitPaint } from "./page.js";
import { byAgent, front, lastUsed, lookedAt, openedByAgent } from "./used.js";
import { capture, stage, stagedWindows, unstage } from "./stage.js";

const NATIVE_HOST = "UCU_BROWSER_HOST";

let port = null;

function connect() {
  if (port) return;
  const link = chrome.runtime.connectNative(NATIVE_HOST);
  link.onMessage.addListener((request) => onRequest(link, request));
  link.onDisconnect.addListener(() => {
    port = null;
    for (const job of running.values()) cancel(job); // nobody waits for them any more
  });
  port = link;
}

// UCU rewrites this extension's files when it is updated or reinstalled, the manifest last,
// with a new version_name. Chrome keeps running the loaded copy until the extension is
// reloaded, so it reloads itself once the manifest on disk is not the one it loaded.
async function reloadIfUpdated() {
  try {
    const response = await fetch(chrome.runtime.getURL("manifest.json"), { cache: "no-store" });
    const onDisk = await response.json();
    if (onDisk.version_name && onDisk.version_name !== chrome.runtime.getManifest().version_name) {
      chrome.runtime.reload();
    }
  } catch {
    // Being rewritten right now: the next alarm looks again.
  }
}

// The host is not registered until UCU has run once; keep trying.
chrome.runtime.onStartup.addListener(connect);
chrome.runtime.onInstalled.addListener(connect);
chrome.alarms.create("reconnect", { periodInMinutes: 0.5 });
chrome.alarms.onAlarm.addListener(() => {
  reloadIfUpdated();
  connect();
});
connect();

// The commands under way, by id, and the one that ended last: its answer may cross its
// cancellation.
const running = new Map();
let ended = null;

/**
 * A command under way. Before a handler does anything it calls go, which throws when the
 * command was cancelled meanwhile; what it does in a page it does through act, so that a
 * cancellation ends that too (action in collect.js). undo takes back what it did.
 */
class Job {
  constructor(id) {
    this.id = id;
    this.call = crypto.randomUUID();
    this.cancelled = false;
    this.where = null;
    this.undo = null;
  }

  go() {
    if (this.cancelled) throw new CommandError("stopped", "the call was cancelled");
  }

  act(args, func, params) {
    this.go();
    this.where = { tabId: args.tabId, expectOrigin: null, documentId: args.documentId };
    return runInPage(args, func, [...params, { call: this.call, expect: args.expect }]);
  }
}

function cancel(job) {
  if (job.cancelled) return;
  job.cancelled = true;
  if (job.where) runInPage(job.where, cancelCall, [job.call]).catch(() => {});
  job.undo?.();
}

/**
 * Runs a command and answers on the link it came in on. "cancel" ends the one args.call names,
 * or with args.all every one: the daemon they came from is gone (RunHost in host.go). It and
 * "front" get no answer.
 */
async function onRequest(link, { id, command, args = {} }) {
  if (command === "cancel" && args.all) {
    for (const job of running.values()) cancel(job);
    return;
  }
  if (command === "front") {
    await front(args.title);
    return;
  }
  if (command === "cancel") {
    const job = running.get(args.call) ?? (ended?.id === args.call ? ended : null);
    if (job) cancel(job);
    return;
  }
  const job = new Job(id);
  running.set(id, job);
  let reply;
  try {
    const handler = handlers[command];
    if (!handler) throw new CommandError("unknown_command", `unknown command ${command}`);
    reply = { id, ok: true, result: await handler(args, job) };
  } catch (error) {
    reply = { id, ok: false, code: error.code ?? "failed", error: error.message ?? String(error) };
  } finally {
    running.delete(id);
    ended = job;
  }
  try {
    link.postMessage(reply);
    if (command === "hello" && reply.ok && args.build && args.build !== reply.result.build) await reloadIfUpdated();
  } catch {
    // The link closed while the command ran; nobody waits for the answer.
  }
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function describe(tab) {
  return {
    tabId: tab.id,
    title: tab.title ?? "",
    url: tab.url ?? "",
    origin: originOf(tab.url ?? ""),
  };
}

async function getTab(tabId) {
  const tab = await chrome.tabs.get(tabId).catch(() => null);
  if (!tab) throw new CommandError("no_tab", `tab ${tabId} does not exist`);
  return tab;
}

/** The tab must still be on the site the daemon approved, or the daemon checks again. */
async function requireOrigin({ tabId, expectOrigin }) {
  const tab = await getTab(tabId);
  if (originOf(tab.url ?? "") !== (expectOrigin ?? null)) {
    throw new CommandError("origin_changed", "the tab moved to another site");
  }
  return tab;
}

/**
 * Waits for a page load the command started: one under way, or one that begins within a
 * moment (a link's), until it completes; at most 10 seconds. The tab is also looked at
 * every quarter second: the first page opened after Chrome restarted had loaded in 0.1 s,
 * and the call still waited the whole 10 s (Windows, 2026-12-12).
 */
function settle(tabId, moment = 200) {
  return new Promise((resolve) => {
    let timer;
    let poll;
    let done = false;
    const finish = () => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      clearInterval(poll);
      chrome.tabs.onUpdated.removeListener(changed);
      chrome.webNavigation.onBeforeNavigate.removeListener(navigating);
      resolve();
    };
    const loading = () => {
      if (done) return;
      clearTimeout(timer);
      timer = setTimeout(finish, 10000);
      poll ??= setInterval(() => {
        chrome.tabs.get(tabId).then((tab) => tab.status === "complete" && finish(), finish);
      }, 150);
    };
    const changed = (id, change) => {
      if (id !== tabId) return;
      if (change.status === "complete") finish();
      else if (change.status === "loading") loading();
    };
    const navigating = (details) => {
      if (details.tabId === tabId && details.frameId === 0) loading();
    };
    chrome.tabs.onUpdated.addListener(changed);
    chrome.webNavigation.onBeforeNavigate.addListener(navigating);
    timer = setTimeout(finish, moment);
    chrome.tabs.get(tabId).then((tab) => tab.status === "loading" && loading(), finish);
  });
}

/** Puts a tab into the session's group: groupId once it is there, groupError why it is not. */
async function grouped(tabId, group) {
  if (!group) return {};
  // The page matters more than its group: it is returned either way.
  try {
    return { groupId: await addToGroup(tabId, group) };
  } catch (error) {
    return { groupError: error.message ?? String(error) };
  }
}

/**
 * Runs act, an agent's action in tab `from`, and returns the tabs opened from it
 * meanwhile, loaded and in the session's group: those act opens itself (it passes them to
 * adopt) and those the page opens. Chrome brings a page's new tab to the front, in place
 * of the one the user is looking at (the agent's tab, or theirs that it operates): each
 * window is given back the tab it showed. The watch goes on a moment after act, for a
 * page that opens its tab late.
 */
async function keepingNewTabsBehind(from, group, act) {
  const shown = new Map((await chrome.tabs.query({ active: true })).map((tab) => [tab.windowId, tab.id]));
  const found = new Map(); // tab id -> its grouping
  const adopt = (tabId) => {
    openedByAgent(tabId);
    if (!found.has(tabId)) found.set(tabId, grouped(tabId, group));
  };
  const keepBehind = (tabId, windowId) => {
    const before = shown.get(windowId);
    if (before === undefined || before === tabId) return;
    byAgent(before, tabId);
    chrome.tabs.update(before, { active: true }).catch(() => {});
  };
  // Only this event names the tab a page's new tab came from: Chrome records the tab its
  // window showed as the new tab's opener.
  const opened = ({ sourceTabId, tabId }) => {
    if (sourceTabId !== from.id) return;
    adopt(tabId);
    chrome.tabs.get(tabId).then((tab) => tab.active && keepBehind(tab.id, tab.windowId), () => {});
  };
  const activated = ({ tabId, windowId }) => {
    if (found.has(tabId)) keepBehind(tabId, windowId);
  };
  chrome.webNavigation.onCreatedNavigationTarget.addListener(opened);
  chrome.tabs.onActivated.addListener(activated);
  try {
    await act(adopt);
  } finally {
    setTimeout(() => {
      chrome.webNavigation.onCreatedNavigationTarget.removeListener(opened);
      chrome.tabs.onActivated.removeListener(activated);
    }, 1000);
  }
  const tabs = await Promise.all(
    [...found].map(async ([tabId, grouping]) => {
      const groupedAs = await grouping;
      await settle(tabId);
      const tab = await chrome.tabs.get(tabId).catch(() => null);
      return tab && { ...describe(tab), ...groupedAs };
    }),
  );
  return tabs.filter(Boolean);
}

/**
 * Runs act, an agent's action in a page, and returns the dialogs the page opened meanwhile
 * that Chrome answered by itself, and how many milliseconds the timers it set may take yet
 * (later; dialogs.js). Only documents agents may act in are watched.
 */
async function watchingDialogs(args, act) {
  const key = `_${crypto.randomUUID()}`;
  const tree = await frameTree(args.tabId);
  const open = new Set([args.expectOrigin, ...(args.frames ?? [])]);
  const documents = [...tree.values()].filter((frame) => frame.chain.every((site) => open.has(site))).map((frame) => frame.documentId);
  const each = (func) => Promise.all(documents.map((documentId) => runInPage({ tabId: args.tabId, documentId }, func, [key], "MAIN").catch(() => null)));
  await each(watchDialogs);
  let ended;
  try {
    await act();
  } finally {
    ended = await each(unwatchDialogs);
  }
  return { dialogs: ended.flatMap((one) => one?.seen ?? []), later: Math.max(0, ...ended.map((one) => Number(one?.later) || 0)) };
}

/**
 * Refuses a press that something on the page keeps from the element (coverOf in page.js), and
 * returns where in the element to press. real is for input that goes to whatever is there.
 */
/** How long a click waits for a veil over its element to go (requireReachable), in ms. */
const VEIL_WAIT = 2500;

async function requireReachable(args, real = false, iframesOnly = false) {
  const middle = { x: 0.5, y: 0.5 };
  if (args.force && !iframesOnly) return middle;
  // With a control inside it taking every spot, the middle is pressed as ever, and said so.
  const refuse = ({ state, cover, other }) => {
    if (state) throw new CommandError(state, `element ${args.element} is ${state} now, so nothing was clicked`);
    if (cover ?? (!iframesOnly && real && other)) throw new CommandError("covered", `${cover ?? other} lies over element ${args.element}, so nothing was clicked`);
  };
  // A veil that goes away by itself, as a page shows while it saves, is waited out: nothing
  // has been pressed yet, so trying again presses once.
  let on = await runInPage(args, coverOf, [args.element, 0, null, iframesOnly]);
  for (const end = Date.now() + VEIL_WAIT; on.cover && !on.lasting && Date.now() < end; ) {
    await sleep(120);
    on = await runInPage(args, coverOf, [args.element, 0, null, iframesOnly]);
  }
  refuse(on);
  const spot = { ...on.spot, inner: on.inner };
  if (!args.documentId) return spot;
  const ask = { call: "", expect: undefined };
  const { from } = await runInPage(args, spotsOf, [args.element, 0, 0, 0, on.spot, ask]);
  await throughParents(args, from, async (where, index, point) => {
    const around = await runInPage(where, coverOf, [0, index, point, iframesOnly]);
    refuse(around);
    return { x: around.x, y: around.y };
  });
  return spot;
}

/** A window's frame in points, with the title of the tab it shows, which its own title begins with. */
const frameOf = (win, shown) => ({ x: win.left, y: win.top, w: win.width, h: win.height, title: shown?.title ?? "" });

/** A point of an embedded document as a point of the tab's page. */
const inTab = async (args, point) => {
  if (args.documentId) await sleep(50); // scrolling it into view reaches the page around it a moment later
  return throughParents(args, point, async (where, index, at) => {
    return runInPage(where, coverOf, [0, index, at]);
  });
};

/**
 * The window a page the agent opens goes into when its session has no group: the one last
 * used, but not a window made for a staged tab, where Chrome put it once a staged window had
 * taken keys, and its group with it (2026-12-19). None when the user has no window.
 */
async function usersWindow() {
  const own = stagedWindows();
  const mine = (win) => win && !own.has(win.id) && !win.incognito;
  const last = await chrome.windows.getLastFocused({ windowTypes: ["normal"] }).catch(() => null);
  if (mine(last)) return last.id;
  return (await chrome.windows.getAll({ windowTypes: ["normal"] })).find(mine)?.id;
}

const handlers = {
  /** Which browser profile this is, so that a tab chosen here is not looked for in another. */
  async hello() {
    return { build: chrome.runtime.getManifest().version_name, instance: await instance(), away: (await lookedAt()).away };
  },

  /**
   * Every tab, with the title of the group it is in and whether that is the session's
   * (groupId: the session's group as the daemon knows it), and how many seconds ago the
   * user last used it (-1: never). Incognito tabs are nobody's business.
   */
  async tabs({ session, groupId }) {
    const all = await chrome.tabs.query({});
    const tabs = all.filter((tab) => !tab.incognito);
    const { tab: focused, away } = await lookedAt();
    const titles = new Map((await chrome.tabGroups.query({}).catch(() => [])).map((group) => [group.id, group.title ?? ""]));
    const own = sessionGroup(session, groupId);
    return {
      away,
      tabs: tabs.map((tab) => ({
        ...describe(tab),
        focused: tab.id === focused?.id,
        idle: tab.id === focused?.id ? 0 : lastUsed(tab) ? Math.max(0, Math.round((Date.now() - lastUsed(tab)) / 1000)) : -1,
        group: titles.get(tab.groupId) ?? null,
        ownGroup: own !== undefined && tab.groupId === own,
      })),
    };
  },

  /**
   * A tab with what a command in it needs to know: the sites embedded in its page, whether
   * its window shows it, which tab that shows, and where the window is, in points.
   */
  async tab({ tabId }) {
    const tab = await getTab(tabId);
    const [tree, win, shown] = await Promise.all([
      frameTree(tabId).catch(() => new Map()),
      chrome.windows.get(tab.windowId),
      chrome.tabs.query({ active: true, windowId: tab.windowId }),
    ]);
    return {
      ...describe(tab),
      frames: sitesIn(tree),
      active: tab.active,
      loading: tab.status === "loading",
      shown: shown[0]?.id ?? 0,
      windowId: tab.windowId,
      window: frameOf(win, shown[0]),
    };
  },

  /** The embedded document an element is in, with its site and those around it. */
  async frame(args) {
    await requireOrigin(args);
    const frame = await frameOfElement(args.tabId, args.element, await frameTree(args.tabId));
    return frame ? { documentId: frame.documentId, url: frame.url, origin: frame.origin ?? "", chain: frame.chain.map((site) => site ?? ""), urls: frame.urls } : {};
  },

  /**
   * Opens a background tab, in the group of the session when one is given: groupId is
   * that group once the tab is in it with its name, groupError why it is not.
   */
  async open({ url, group }, job) {
    const windowId = (group ? await groupWindow(group) : undefined) ?? (await usersWindow());
    job.go();
    // Chrome may be running without a window, above all on a Mac: one is opened for the tab.
    const tab = await (windowId === undefined
      ? Promise.reject()
      : chrome.tabs.create({ url, active: false, windowId })
    ).catch(async () => (await chrome.windows.create({ url, focused: false })).tabs[0]);
    openedByAgent(tab.id);
    const grouping = await grouped(tab.id, group);
    await settle(tab.id);
    return { ...describe(await getTab(tab.id)), ...grouping };
  },

  /** The session ended: the tabs it opened that are still in its group close. */
  async endSession({ session, groupId, tabs }) {
    await closeGroup(session, groupId, tabs ?? []);
    return { done: true };
  },

  /**
   * Sends the tab to an address; url is where it is after, went whether it came to show
   * another page or place in one, and failed why the browser did not open the address. A page
   * that asks before it is left stays until the user, or the agent for them, has answered.
   */
  async navigate(args, job) {
    await requireOrigin(args);
    job.go();
    let went = false;
    let failed = "";
    const own = (note) => (event) => event.tabId === args.tabId && event.frameId === 0 && note(event);
    const arrived = own(() => ([went, failed] = [true, ""]));
    const lost = own((event) => (failed = event.error ?? ""));
    const arrivals = ["onCommitted", "onHistoryStateUpdated", "onReferenceFragmentUpdated"].map((name) => chrome.webNavigation[name]);
    for (const event of arrivals) event.addListener(arrived);
    chrome.webNavigation.onErrorOccurred.addListener(lost);
    try {
      await chrome.tabs.update(args.tabId, { url: args.url });
      await settle(args.tabId);
    } finally {
      for (const event of arrivals) event.removeListener(arrived);
      chrome.webNavigation.onErrorOccurred.removeListener(lost);
    }
    const tab = await getTab(args.tabId);
    return { url: tab.url ?? "", went, failed, loading: tab.status === "loading" };
  },

  async settle(args) {
    await settle(args.tabId);
    return { done: true };
  },

  /**
   * Closes the tab. Chrome never answers the call when the page asks before it is left and
   * is kept (Chrome 154, 2026-12-14): the tab itself tells.
   */
  async close(args, job) {
    await requireOrigin(args);
    job.go();
    chrome.tabs.remove(args.tabId).catch(() => {});
    for (let tries = 0; tries < 400; tries++) {
      if (!(await chrome.tabs.get(args.tabId).catch(() => null))) return { closed: true };
      await sleep(50);
    }
    throw new CommandError("still_open", `tab ${args.tabId} is still open`);
  },

  async snapshot(args) {
    await requireOrigin(args);
    const { items, document, embedded, ...page } = await readDocuments(args, false);
    return {
      ...page,
      ...listing(linesOf(items), {
        tabId: args.tabId,
        document,
        session: args.session ?? "",
        maxChars: args.maxChars ?? 12000,
        whole: args.whole === true,
        viewportHeight: page.viewportHeight,
        changesOnly: args.changesOnly === true,
        peek: args.peek === true,
      }),
    };
  },

  /** Searches the page's lines (including embedded pages) by text and/or role. */
  async find(args) {
    await requireOrigin(args);
    const { items, url, title } = await readDocuments(args, false);
    return {
      url,
      title,
      ...findLines(linesOf(items), {
        text: args.text ?? "",
        role: args.role ?? "",
        limit: args.limit ?? 15,
      }),
    };
  },

  /** What is on the page as data, for a program: the items of collect.js. */
  async elements(args) {
    await requireOrigin(args);
    const { items, url, title, unread, loading } = await readDocuments(args, true);
    return { url, title, unread, loading, items: items.filter((item) => !item.mark && item.id) };
  },

  async rows(args) {
    await requireOrigin(args);
    return readRows(args, args.element ?? 0);
  },

  /** What an element is, which the daemon checks before an action that may be hard to undo. */
  async name(args) {
    await requireOrigin(args);
    return runInPage(args, subjectOf, [args.element]);
  },

  /** Whether what the last action did to the page still goes on (changesSince in collect.js). */
  async changes(args) {
    await requireOrigin(args);
    return runInPage(args, changesSince);
  },

  /** Answered at once, unless the page's script is held up. */
  async probe(args) {
    return runInPage({ tabId: args.tabId }, () => ({ done: true }));
  },

  async hover(args, job) {
    await requireOrigin(args);
    job.go();
    return job.act(args, hoverElement, [args.element]);
  },

  /** Of the elements, those nobody could use now (unusableOf). */
  async unusable(args) {
    await requireOrigin(args);
    return runInPage(args, unusableOf, [args.elements ?? []]);
  },

  /** How long the page has been still (quietFor). */
  async quiet(args) {
    await requireOrigin(args);
    return runInPage(args, quietFor);
  },

  async keptInView(args) {
    await requireOrigin(args);
    return { inView: await keptInView(args.tabId, args.kept ?? []) };
  },

  /**
   * Where on the screen an element is (the middle of the page without one), in points,
   * with the window it shows in; nothing while the tab is not the one its window shows.
   */
  async point(args) {
    const tab = await requireOrigin(args);
    const win = await chrome.windows.get(tab.windowId);
    if (!tab.active || win.state === "minimized") return { visible: false };
    const raw = await runInPage(args, pointOf, [args.element ?? 0]);
    const spot = await inTab(args, raw);
    const viewportHeight = args.documentId
      ? (await runInPage({ ...args, documentId: undefined }, pointOf, [0])).viewportHeight
      : raw.viewportHeight;
    const zoom = await chrome.tabs.getZoom(args.tabId).catch(() => 1);
    const top = win.top + win.height - viewportHeight * zoom; // the page fills the bottom of the window
    return {
      visible: true,
      x: win.left + spot.x * zoom,
      y: top + spot.y * zoom,
      window: frameOf(win, tab),
    };
  },

  /**
   * Where a press goes (spotsOf in page.js), and, while the tab is the one its window shows,
   * how the page maps onto the screen: a point (x, y) of the page is at
   * (origin.x + x * zoom, origin.y + y * zoom) in points, in that window.
   */
  async spots(args) {
    const tab = await requireOrigin(args);
    let part = { x: 0.5, y: 0.5 };
    if (!args.dropCheck) {
      if (args.reach) {
        part = await requireReachable(args, args.real);
      } else if (args.real) {
        // Real window/foreground input must never click blindly into an overlapping iframe,
        // even when force skipped ordinary cover checks.
        part = await requireReachable(args, true, true);
      }
    }
    const spots = await runInPage(args, spotsOf, [args.element, args.to ?? 0, Number(args.dx) || 0, Number(args.dy) || 0, part, { call: "", expect: args.expect, expectTo: args.expectTo }, args.dropCheck ?? null]);
    const win = await chrome.windows.get(tab.windowId);
    if (!tab.active || win.state === "minimized") return { ...spots, visible: false };
    const zoom = await chrome.tabs.getZoom(args.tabId).catch(() => 1);
    const corner = await inTab(args, { x: 0, y: 0, scaleX: 1, scaleY: 1 }); // of the document the element is in
    const { viewportHeight } = await runInPage({ ...args, documentId: undefined }, pointOf, [0]);
    return {
      ...spots,
      inner: part.inner === true,
      visible: true,
      zoom,
      scale: { x: corner.scaleX, y: corner.scaleY },
      // The page fills the bottom of the window.
      origin: { x: win.left + corner.x * zoom, y: win.top + win.height + (corner.y - viewportHeight) * zoom },
      window: frameOf(win, tab),
    };
  },

  /** Presses an element along a path of page points with events made in the page (pressAlong). */
  async press(args, job) {
    const tab = await requireOrigin(args);
    if (args.reach) await requireReachable(args);
    let result;
    let did;
    const opened = await keepingNewTabsBehind(tab, args.group, async () => {
      did = await watchingDialogs(args, async () => {
        job.go();
        result = await job.act(args, pressAlong, [args.element, args.path, Number(args.up) || 0, args.end ?? null]);
        await settle(args.tabId);
      });
    });
    return { ...result, opened, ...did };
  },

  /**
   * Makes the tab the one its window shows, for input from outside the page; shownBefore is
   * the tab the window showed, for showBack.
   */
  async show(args, job) {
    const tab = await requireOrigin(args);
    const win = await chrome.windows.get(tab.windowId);
    if (win.state === "minimized") throw new CommandError("minimized", "the tab's window is minimized");
    if (tab.active) return { shownBefore: null };
    const [before] = await chrome.tabs.query({ active: true, windowId: tab.windowId });
    await byAgent(tab.id, ...(before ? [before.id] : []));
    job.go();
    // Cancelled, the daemon does not learn of the tab from before.
    if (before) job.undo = () => handlers.showBack({ tabId: before.id, shown: [tab.id] });
    await chrome.tabs.update(tab.id, { active: true });
    if (job.cancelled) await job.undo?.();
    job.go();
    await sleep(250); // the page is drawn and laid out before anything aims at it
    job.go();
    return { shownBefore: before?.id ?? null };
  },

  /**
   * Shows the session's tab in a window of its own behind the user's (stage.js), for a picture
   * or keys: windowId and where that window is; fresh when it was just made.
   */
  async stage(args, job) {
    const tab = await requireOrigin(args);
    job.go();
    await byAgent(tab.id);
    const staged = await stage(tab, args.group?.id, args.opened === true, args.drawn);
    if (staged.fresh) await sleep(300); // the page is laid out and drawn anew in the window
    const win = await chrome.windows.get(staged.windowId);
    return { ...staged, window: frameOf(win, await getTab(tab.id)) };
  },

  /** The staged tab goes back to the window it came from, into the session's group again. */
  async unstage(args) {
    const back = await unstage(args.tabId);
    return back ? { done: true, ...(await grouped(args.tabId, args.group)) } : { done: true };
  },

  /** A picture of the page the tab shows in its window (stage.js). */
  async capture(args) {
    return capture(await requireOrigin(args));
  },

  /**
   * Shows tab tabId again in its window, while that shows one of `shown`, which show turned it
   * to: the user may have turned to another tab meanwhile.
   */
  async showBack({ tabId, shown }) {
    const before = await chrome.tabs.get(tabId).catch(() => null);
    if (!before) return { done: true };
    const [now] = await chrome.tabs.query({ active: true, windowId: before.windowId });
    if (!now || !shown.includes(now.id)) return { done: true };
    await byAgent(tabId);
    await chrome.tabs.update(tabId, { active: true }).catch(() => {});
    return { done: true };
  },

  /**
   * Clicks an element. A link or form the page would open in a new tab is opened here,
   * in the background beside the tab (opened: the tabs the click opened).
   */
  async click(args, job) {
    const tab = await requireOrigin(args);
    await requireReachable(args);
    let did;
    let clicked = {};
    let dlg = null;
    const opened = await keepingNewTabsBehind(tab, args.group, async (adopt) => {
      did = await watchingDialogs(args, async () => {
        job.go();
        clicked = await job.act(args, clickElement, [args.element]);
        try {
          if (clicked.opens) job.go();
          if (clicked.opens) adopt((await chrome.tabs.create({ url: clicked.opens, active: false, openerTabId: tab.id, windowId: tab.windowId })).id);
          await settle(args.tabId, args.settle ?? 200);
        } finally {
          if (clicked.watchingDialogs) {
            dlg = await runInPage(args, finishDialogWatch).catch(() => null);
          }
        }
      });
    });
    return {
      done: true,
      opened,
      ...did,
      ...(dlg?.dialogPending ? { dialogPending: true, dialogHandledInline: dlg.dialogHandledInline === true } : {}),
    };
  },

  async type(args, job) {
    const tab = await requireOrigin(args);
    let result;
    let did;
    let dlg = null;
    const opened = await keepingNewTabsBehind(tab, args.group, async () => {
      did = await watchingDialogs(args, async () => {
        job.go();
        result = await job.act(args, typeIntoElement, [args.element, String(args.text ?? ""), args.submit === true]);
        try {
          await settle(args.tabId, args.settle ?? 200);
        } finally {
          if (result?.watchingDialogs) {
            dlg = await runInPage(args, finishDialogWatch).catch(() => null);
          }
        }
      });
    });
    if (result?.watchingDialogs) {
      const { watchingDialogs: _, ...rest } = result;
      result = rest;
    }
    return {
      ...result,
      opened,
      ...did,
      ...(dlg?.dialogPending ? { dialogPending: true, dialogHandledInline: dlg.dialogHandledInline === true } : {}),
    };
  },

  /** Waits for Chrome to paint the tab so deferred native dialog close events fire. */
  async waitPaint(args) {
    await requireOrigin(args);
    return runInPage(args, waitPaint);
  },

  /** Gives an element the keyboard, for keys pressed from outside the page. */
  async focus(args) {
    await requireOrigin(args);
    return runInPage(args, focusElement, [args.element]);
  },

  async scroll(args, job) {
    await requireOrigin(args);
    job.go();
    const direction = ["up", "left", "right"].includes(args.direction) ? args.direction : "down";
    const pages = Number(args.pages) || 1;
    const settleMs = args.settle ?? 120;
    const res = await runInPage(args, scrollPage, [direction, pages, args.element ?? 0, settleMs]);
    if (!res.atEnd) return res;

    // Only at a scroll boundary: wait with a cap for lazy-loaded rows so normal mid-list
    // scrolling stays instant while delayed infinite-scroll lists are not truncated.
    // Hidden tabs throttle page timers up to 1s in Chrome, so allow extra room on first hit.
    const baseWait = res.recentEnd ? 150 : res.hidden ? 1150 : 600;
    const maxWait = res.hidden ? 2200 : 1800;
    const start = Date.now();
    let lastStill = res.stillLast ?? 0;
    let lastMutateAt = 0;
    while (true) {
      await sleep(60);
      job.go();
      const chk = await runInPage(args, checkScrollEnd, [false, false]);
      if (chk.gone) return res;
      const now = Date.now();
      if (chk.stillLast > lastStill) {
        lastStill = chk.stillLast;
        lastMutateAt = now;
      }
      if (chk.grew) {
        // Let the batch finish inserting before reading or advancing into it.
        const quietDeadline = Date.now() + 120;
        let prevStill = chk.stillLast;
        while (Date.now() < quietDeadline) {
          await sleep(40);
          const q = await runInPage(args, checkScrollEnd, [false, false]);
          if (q.gone || q.stillLast === prevStill) break;
          prevStill = q.stillLast;
        }
        const fin = await runInPage(args, checkScrollEnd, [!res.moved, false]);
        return {
          ...res,
          moved: res.moved || fin.moved,
          up: fin.up ?? res.up,
          down: fin.down ?? res.down,
          left: fin.left ?? res.left,
          right: fin.right ?? res.right,
          incomplete: false,
        };
      }
      const elapsed = now - start;
      const busy = chk.loading || (lastMutateAt > 0 && now - lastMutateAt < 250);
      if (elapsed >= baseWait && !busy) {
        await runInPage(args, checkScrollEnd, [false, true]);
        return { ...res, up: chk.up, down: chk.down, left: chk.left, right: chk.right, incomplete: false };
      }
      if (elapsed >= maxWait) {
        if (!busy) await runInPage(args, checkScrollEnd, [false, true]);
        return { ...res, up: chk.up, down: chk.down, left: chk.left, right: chk.right, incomplete: busy };
      }
    }
  },
};
