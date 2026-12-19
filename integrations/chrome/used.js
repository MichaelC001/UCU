// When the user last used each tab. Chrome's own time (lastAccessed, Chrome 121) moves too
// when an agent shows a tab for a moment and puts the other one back; those switches are
// announced here first (byAgent) and do not count.

import { stagedWindows } from "./stage.js";

const used = new Map(); // tab id -> ms since 1970, where Chrome's time is not the user's
const expected = new Map(); // tab id -> until when its activation is the agent's
let focused = null; // the window the user is in: { id, tab }
let left = null; // the window they were in last, and until when: { id, at }

// On Windows, Chrome and Edge seldom say that a window comes to the front or leaves it, and
// one UCU sent input to in the background goes on calling itself focused (Chrome 158, Edge
// 159, 2026-12-14). There UCU tells (front), and what the browser says of it is not used.
let told; // the title of this browser's window in front, "" for none; undefined where UCU does not tell

/** The tab's next activation, within a second, is an agent's doing. */
export async function byAgent(...tabIds) {
  for (const id of tabIds) {
    expected.set(id, Date.now() + 1000);
    if (!used.has(id)) used.set(id, (await chrome.tabs.get(id).catch(() => null))?.lastAccessed ?? 0);
  }
}

/** A tab an agent opened, which the user has not used. */
export const openedByAgent = (tabId) => used.set(tabId, 0);

/** When the user last used a tab, 0 when never. */
export const lastUsed = (tab) => used.get(tab.id) ?? tab.lastAccessed ?? 0;

/**
 * The tab the window the user was in last shows, none when that is incognito, and how many
 * seconds ago they were in it: 0 while they are, -1 when that is not known.
 */
export async function lookedAt() {
  const own = stagedWindows();
  const id = told === undefined ? undefined : (focused?.id ?? left?.id);
  const known = id === undefined ? null : await chrome.windows.get(id, { populate: true }).catch(() => null);
  if (known) {
    const tab = known.tabs.find((one) => one.active && !one.incognito);
    return { tab, away: focused ? 0 : Math.round((Date.now() - left.at) / 1000) };
  }
  let win = await chrome.windows.getLastFocused({ populate: true }).catch(() => null);
  // A staged window made key for background input becomes Chrome's last focused window even
  // though the user never looked at it (Mac, 2026-12-19).
  if (win && own.has(win.id)) {
    win = left && !own.has(left.id) ? await chrome.windows.get(left.id, { populate: true }).catch(() => null) : null;
    if (!win) {
      win = (await chrome.windows.getAll({ populate: true }))
        .filter((w) => !own.has(w.id) && !w.incognito)
        .sort((a, b) => Math.max(0, ...b.tabs.map(lastUsed)) - Math.max(0, ...a.tabs.map(lastUsed)))[0] ?? null;
    }
  }
  const tab = win?.tabs?.find((one) => one.active && !one.incognito);
  if (win?.focused && told === undefined) return { tab, away: 0 };
  const last = tab ? lastUsed(tab) : 0;
  return { tab, away: last ? Math.max(0, Math.round((Date.now() - last) / 1000)) : -1 };
}

function leave() {
  if (!focused) return;
  used.set(focused.tab, Date.now()); // they were in it until now
  left = { id: focused.id, at: Date.now() };
  focused = null;
}

/** The window whose title the system gives: that of its tab, with the browser's name after it. */
async function windowTitled(title) {
  const plain = (text) => text.replace(/\s+/g, " ").trim().slice(0, 80);
  const shown = (win) => win.tabs.find((tab) => tab.active);
  const fit = (await chrome.windows.getAll({ populate: true }))
    .filter((win) => !win.incognito && shown(win)?.title && plain(title).startsWith(plain(shown(win).title)))
    .sort((a, b) => shown(b).title.length - shown(a).title.length);
  const alike = fit.filter((win) => shown(win).title === shown(fit[0]).title);
  const last = alike.length > 1 ? await chrome.windows.getLastFocused().catch(() => null) : null;
  const win = alike.find((one) => one.id === last?.id) ?? alike[0];
  return win && { id: win.id, tab: shown(win).id };
}

/** UCU says which window of this browser is in front, by its title; "" when none is. */
export async function front(title) {
  if (told === undefined) focused = null; // only the browser said so
  told = title;
  for (let tries = 0; title && tries < 6; tries++) {
    const win = await windowTitled(title);
    if (told !== title) return;
    if (win) {
      if (focused?.id === win.id) return; // which tab it shows is heard from the browser
      leave();
      focused = win;
      return;
    }
    await new Promise((done) => setTimeout(done, 300)); // the tab's title comes a moment later
    if (told !== title) return;
  }
  leave();
}

async function lookAt(windowId) {
  if (told !== undefined) return;
  if (stagedWindows().has(windowId)) return;
  leave();
  if (windowId === chrome.windows.WINDOW_ID_NONE) return;
  const [tab] = await chrome.tabs.query({ active: true, windowId });
  if (tab && told === undefined) focused = { id: windowId, tab: tab.id };
}

chrome.windows.onFocusChanged.addListener(lookAt);
chrome.tabs.onActivated.addListener(({ tabId, windowId }) => {
  if (Date.now() < (expected.get(tabId) ?? 0)) {
    expected.delete(tabId);
    return;
  }
  if (stagedWindows().has(windowId)) return;
  if (focused?.id !== windowId) {
    used.set(tabId, Date.now());
    return;
  }
  used.set(focused.tab, Date.now());
  used.set(tabId, Date.now());
  focused.tab = tabId;
});
chrome.tabs.onRemoved.addListener((tabId) => {
  used.delete(tabId);
  expected.delete(tabId);
  if (focused?.tab === tabId && told === undefined) focused = null;
});
chrome.windows.getLastFocused().then((win) => win.focused && lookAt(win.id), () => {});
