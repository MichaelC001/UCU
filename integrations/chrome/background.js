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
import { clickElement, nameOf, pointOf, pressAlong, scrollPage, snapshotPage, spotsOf, typeIntoElement } from "./page.js";

const NATIVE_HOST = "UCU_BROWSER_HOST";

let port = null;

function connect() {
  if (port) return;
  const link = chrome.runtime.connectNative(NATIVE_HOST);
  link.onMessage.addListener((request) => onRequest(link, request));
  link.onDisconnect.addListener(() => {
    port = null;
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

class CommandError extends Error {
  constructor(code, message) {
    super(message);
    this.code = code;
  }
}

/** Runs a command and answers on the link it came in on. */
async function onRequest(link, { id, command, args = {} }) {
  let reply;
  try {
    const handler = handlers[command];
    if (!handler) throw new CommandError("unknown_command", `unknown command ${command}`);
    reply = { id, ok: true, result: await handler(args) };
  } catch (error) {
    reply = { id, ok: false, code: error.code ?? "failed", error: error.message ?? String(error) };
  }
  try {
    link.postMessage(reply);
  } catch {
    // The link closed while the command ran; nobody waits for the answer.
  }
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** The unit of approval: scheme, host and port. null for pages that are not http(s). */
function originOf(url) {
  try {
    const parsed = new URL(url);
    return parsed.protocol === "http:" || parsed.protocol === "https:" ? parsed.origin : null;
  } catch {
    return null;
  }
}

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

/** Runs one of page.js's functions in the tab, which it may do only on the expected site. */
async function runInPage({ tabId, expectOrigin }, func, args) {
  const [injection] = await chrome.scripting.executeScript({ target: { tabId }, func, args: [expectOrigin, ...args] });
  const result = injection?.result;
  if (!result) throw new CommandError("no_result", "the page returned nothing");
  if (result.error) throw new CommandError(result.error, result.message);
  return result;
}

/**
 * Waits for a page load the command started: one under way, or one that begins within a
 * moment (a link's), until it completes; at most 10 seconds. The tab is also looked at
 * every quarter second: the first page opened after Chrome restarted had loaded in 0.1 s,
 * and the call still waited the whole 10 s (Windows, 2026-12-12).
 */
function settle(tabId) {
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
      resolve();
    };
    const loading = () => {
      if (done) return;
      clearTimeout(timer);
      timer = setTimeout(finish, 10000);
      poll ??= setInterval(() => {
        chrome.tabs.get(tabId).then((tab) => tab.status === "complete" && finish(), finish);
      }, 250);
    };
    const changed = (id, change) => {
      if (id !== tabId) return;
      if (change.status === "complete") finish();
      else if (change.status === "loading") loading();
    };
    chrome.tabs.onUpdated.addListener(changed);
    timer = setTimeout(finish, 200);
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
    if (!found.has(tabId)) found.set(tabId, grouped(tabId, group));
  };
  const keepBehind = (tabId, windowId) => {
    const before = shown.get(windowId);
    if (before !== undefined && before !== tabId) chrome.tabs.update(before, { active: true }).catch(() => {});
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

const handlers = {
  /**
   * Every tab, with the title of the group it is in and whether that is the session's
   * (groupId: the session's group as the daemon knows it).
   */
  async tabs({ session, groupId }) {
    const [focused] = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
    const tabs = await chrome.tabs.query({});
    const titles = new Map((await chrome.tabGroups.query({})).map((group) => [group.id, group.title ?? ""]));
    const own = sessionGroup(session, groupId);
    return {
      tabs: tabs.map((tab) => ({
        ...describe(tab),
        focused: tab.id === focused?.id,
        group: titles.get(tab.groupId) ?? null,
        ownGroup: own !== undefined && tab.groupId === own,
      })),
    };
  },

  async tab({ tabId }) {
    return describe(await getTab(tabId));
  },

  /**
   * Opens a background tab, in the group of the session when one is given: groupId is
   * that group once the tab is in it with its name, groupError why it is not.
   */
  async open({ url, group }) {
    const windowId = group ? await groupWindow(group) : undefined;
    const tab = await chrome.tabs.create({ url, active: false, ...(windowId === undefined ? {} : { windowId }) });
    const grouping = await grouped(tab.id, group);
    await settle(tab.id);
    return { ...describe(await getTab(tab.id)), ...grouping };
  },

  /** The session ended: the tabs it opened that are still in its group close. */
  async endSession({ session, groupId, tabs }) {
    await closeGroup(session, groupId, tabs ?? []);
    return { done: true };
  },

  async navigate(args) {
    await requireOrigin(args);
    await chrome.tabs.update(args.tabId, { url: args.url });
    await settle(args.tabId);
    return { done: true };
  },

  async close(args) {
    await requireOrigin(args);
    await chrome.tabs.remove(args.tabId);
    return { closed: true };
  },

  async snapshot(args) {
    await requireOrigin(args);
    return runInPage(args, snapshotPage, [args.session ?? "", args.maxChars ?? 12000, args.changesOnly === true]);
  },

  /** An element's name, which the daemon checks before a click that may be hard to undo. */
  async name(args) {
    await requireOrigin(args);
    return runInPage(args, nameOf, [args.element]);
  },

  /**
   * Where on the screen an element is (the middle of the page without one), in points,
   * with the window it shows in; nothing while the tab is not the one its window shows.
   */
  async point(args) {
    const tab = await requireOrigin(args);
    const win = await chrome.windows.get(tab.windowId);
    if (!tab.active || win.state === "minimized") return { visible: false };
    const spot = await runInPage(args, pointOf, [args.element ?? 0]);
    const zoom = await chrome.tabs.getZoom(args.tabId).catch(() => 1);
    const top = win.top + win.height - spot.viewportHeight * zoom; // the page fills the bottom of the window
    return {
      visible: true,
      x: win.left + spot.x * zoom,
      y: top + spot.y * zoom,
      window: { x: win.left, y: win.top, w: win.width, h: win.height },
    };
  },

  /**
   * Where a press goes (spotsOf in page.js), and, while the tab is the one its window shows,
   * how the page maps onto the screen: a point (x, y) of the page is at
   * (origin.x + x * zoom, origin.y + y * zoom) in points, in that window.
   */
  async spots(args) {
    const tab = await requireOrigin(args);
    const spots = await runInPage(args, spotsOf, [args.element, args.to ?? 0, Number(args.dx) || 0, Number(args.dy) || 0]);
    const win = await chrome.windows.get(tab.windowId);
    if (!tab.active || win.state === "minimized") return { ...spots, visible: false };
    const zoom = await chrome.tabs.getZoom(args.tabId).catch(() => 1);
    return {
      ...spots,
      visible: true,
      zoom,
      origin: { x: win.left, y: win.top + win.height - spots.height * zoom }, // the page fills the bottom of the window
      window: { x: win.left, y: win.top, w: win.width, h: win.height },
    };
  },

  /** Presses an element along a path of page points with events made in the page (pressAlong). */
  async press(args) {
    const tab = await requireOrigin(args);
    let result;
    const opened = await keepingNewTabsBehind(tab, args.group, async () => {
      result = await runInPage(args, pressAlong, [args.element, args.path, Number(args.up) || 0]);
      await settle(args.tabId);
    });
    return { ...result, opened };
  },

  /**
   * Makes the tab the one its window shows, for input from outside the page; shownBefore is
   * the tab the window showed, for showBack.
   */
  async show(args) {
    const tab = await requireOrigin(args);
    const win = await chrome.windows.get(tab.windowId);
    if (win.state === "minimized") throw new CommandError("minimized", "the tab's window is minimized");
    if (tab.active) return { shownBefore: null };
    const [before] = await chrome.tabs.query({ active: true, windowId: tab.windowId });
    await chrome.tabs.update(tab.id, { active: true });
    await sleep(250); // the page is drawn and laid out before anything aims at it
    return { shownBefore: before?.id ?? null };
  },

  /** Shows the tab the window showed before show, unless the user has turned to another meanwhile. */
  async showBack({ tabId, shownBefore }) {
    const tab = await chrome.tabs.get(tabId).catch(() => null);
    if (tab?.active && shownBefore != null) await chrome.tabs.update(shownBefore, { active: true }).catch(() => {});
    return { done: true };
  },

  /**
   * Clicks an element. A link or form the page would open in a new tab is opened here,
   * in the background beside the tab (opened: the tabs the click opened).
   */
  async click(args) {
    const tab = await requireOrigin(args);
    const opened = await keepingNewTabsBehind(tab, args.group, async (adopt) => {
      const { opens } = await runInPage(args, clickElement, [args.element]);
      if (opens) adopt((await chrome.tabs.create({ url: opens, active: false, openerTabId: tab.id, windowId: tab.windowId })).id);
      await settle(args.tabId);
    });
    return { done: true, opened };
  },

  async type(args) {
    const tab = await requireOrigin(args);
    const opened = await keepingNewTabsBehind(tab, args.group, async () => {
      await runInPage(args, typeIntoElement, [args.element, String(args.text ?? ""), args.submit === true]);
      await settle(args.tabId);
    });
    return { done: true, opened };
  },

  async scroll(args) {
    await requireOrigin(args);
    await runInPage(args, scrollPage, [args.direction === "up" ? "up" : "down", Number(args.pages) || 1]);
    await sleep(300);
    return { done: true };
  },
};
