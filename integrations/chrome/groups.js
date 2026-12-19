// Tab groups. The tabs an agent opens go into a group of its own session, titled with the
// agent's name and colored like its cursor; a tab of the user's that an agent operates is
// never moved. When the session ends, the tabs it opened that are still in its group are
// closed and the group goes with them: a tab the user wants to keep, they drag out.
//
// A group is described by the daemon as { session, title, color, id }. id is the group
// the daemon was told last: this worker forgets its groups when the extension reloads,
// and the daemon's copy is used while the group is still there.

const groups = new Map(); // session -> tab group id

/** The session's group, while it still has tabs (Chrome removes an empty group). */
async function liveGroup(session, known) {
  const id = groups.get(session) ?? known;
  if (id === undefined || id === null) return null;
  const group = await chrome.tabGroups.get(id).catch(() => null);
  if (group) groups.set(session, id);
  else groups.delete(session);
  return group;
}

/** The window a new tab of the session opens in: its group's, when it has one. */
export async function groupWindow({ session, id }) {
  return (await liveGroup(session, id))?.windowId;
}

// Grouping runs one at a time: an agent opening two pages at once gets one group, and a
// session that ends while its page is being grouped has its group closed after.
let queue = Promise.resolve();
function inTurn(step) {
  const run = queue.then(step);
  queue = run.catch(() => {});
  return run;
}

/**
 * Puts a tab the agent just opened into its session's group, starting the group, and
 * names a group still without a name. Returns the group's id.
 */
export function addToGroup(tabId, { session, title, color, id }) {
  return inTurn(async () => {
    const group = await liveGroup(session, id);
    // A new group goes in Chrome's current window unless told: once a staged window had taken
    // keys that was it, and the page went with the group into it (2026-12-19).
    const { windowId } = await chrome.tabs.get(tabId);
    const groupId = await chrome.tabs.group(group ? { groupId: group.id, tabIds: tabId } : { tabIds: tabId, createProperties: { windowId } });
    groups.set(session, groupId);
    if (!group?.title) await chrome.tabGroups.update(groupId, { title, color });
    return groupId;
  });
}

/**
 * The session ended: the tabs it opened (own, their ids) that are still in its group are
 * closed, and any other tab in the group leaves it, so the group goes away.
 */
export async function closeGroup(session, known, own) {
  const closing = await inTurn(async () => {
    const group = await liveGroup(session, known);
    groups.delete(session);
    if (!group) return [];
    const mine = new Set(own);
    const tabs = await chrome.tabs.query({ groupId: group.id });
    const toClose = tabs.filter((tab) => mine.has(tab.id)).map((tab) => tab.id);
    const staying = tabs.filter((tab) => !mine.has(tab.id)).map((tab) => tab.id);
    if (staying.length > 0) await chrome.tabs.ungroup(staying);
    if (toClose.length === 0) return [];
    // Chrome closes a window with its last tab: a new tab keeps the user's window open.
    const left = await chrome.tabs.query({ windowId: group.windowId });
    if (left.every((tab) => toClose.includes(tab.id))) await chrome.tabs.create({ windowId: group.windowId, active: false });
    return toClose;
  });
  if (closing.length === 0) return;
  // chrome.tabs.remove never resolves when a page keeps a beforeunload prompt open
  // (Chrome 154, 2026-12-14), so closing runs outside the serial group queue.
  await Promise.race([
    chrome.tabs.remove(closing).catch(() => {}),
    new Promise((resolve) => setTimeout(resolve, 2000)),
  ]);
}

/** The group id of the session, or undefined. */
export function sessionGroup(session, known) {
  return groups.get(session) ?? known ?? undefined;
}
