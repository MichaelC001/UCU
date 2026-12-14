// The numbers elements go by. An agent keeps them between its steps, while the page goes on
// to another, is loaded anew, or this extension is reloaded: so a number is never given twice
// in a tab. Those of the page itself go on where the page before it stopped; each document
// embedded in it has a million of its own (its slot), from slot * SLOT on. How far a tab has
// come is kept in a database of the extension's, as this worker forgets.

export const SLOT = 1000000; // FrameSlot in internal/browser/commands.go

const opened = new Promise((resolve, reject) => {
  const request = indexedDB.open("ucu", 1);
  request.onupgradeneeded = () => request.result.createObjectStore("kept");
  request.onsuccess = () => resolve(request.result);
  request.onerror = () => reject(request.error);
});

async function kept(mode, step) {
  const store = (await opened).transaction("kept", mode).objectStore("kept");
  return new Promise((resolve, reject) => {
    const request = step(store);
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

/** An id of this extension in this browser profile, the same for as long as it is installed. */
export async function instance() {
  const known = await kept("readonly", (store) => store.get("instance"));
  if (known) return known;
  const made = crypto.randomUUID();
  await kept("readwrite", (store) => store.put(made, "instance"));
  return made;
}

// Tab id -> { next: the first number the page has not used, slot: the first slot not given,
// document: the page they are for now }.
const tabs = new Map();

function marks(tabId) {
  if (!tabs.has(tabId)) {
    tabs.set(tabId, kept("readonly", (store) => store.get(tabId)).then((was) => ({ next: 1, slot: 1, ...was, document: null })));
  }
  return tabs.get(tabId);
}

const keep = (tabId, { next, slot }) => kept("readwrite", (store) => store.put({ next, slot }, tabId));

chrome.tabs.onRemoved.addListener((tabId) => {
  tabs.delete(tabId);
  kept("readwrite", (store) => store.delete(tabId));
});
// Tabs have other ids after a restart.
chrome.runtime.onStartup.addListener(async () => {
  const was = await kept("readonly", (store) => store.getAllKeys());
  for (const key of was) if (typeof key === "number" && !tabs.has(key)) kept("readwrite", (store) => store.delete(key));
});

/**
 * Runs read(first) in the tab's page, `document` by its id: it numbers elements from `first`
 * on and returns { ran, next }, the document it ran in and the first number free after it.
 * When the tab has turned to another page meanwhile, nothing it numbered is given out and
 * null is returned.
 */
export async function numberPage(tabId, document, read) {
  const mark = await marks(tabId);
  mark.document = document;
  const result = await read(mark.next);
  if (mark.document !== result.ran || result.ran !== document) return null;
  if (result.next > mark.next) {
    mark.next = result.next;
    await keep(tabId, mark);
  }
  return result;
}

/** A slot for a document embedded in the tab. */
export async function newSlot(tabId) {
  const mark = await marks(tabId);
  const slot = mark.slot++;
  await keep(tabId, mark);
  return slot;
}
