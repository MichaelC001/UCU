// The documents of a tab: the page and the pages embedded in it, which may be of other
// sites. Every command names the document it is for, by the id Chrome gives each document:
// an embedded page that has moved on meanwhile is a document that is gone, not another one
// that gets the click.

import { collectPage, collectRows, probeFrame } from "./collect.js";
import { lineOf } from "./listing.js";
import { SLOT, newSlot, numberPage } from "./numbers.js";

export class CommandError extends Error {
  constructor(code, message) {
    super(message);
    this.code = code;
  }
}

/** The unit of approval: scheme, host and port. null for pages that are not http(s). */
export function originOf(url) {
  try {
    const parsed = new URL(url);
    if (parsed.protocol === "blob:") return originOf(parsed.pathname);
    return parsed.protocol === "http:" || parsed.protocol === "https:" ? parsed.origin : null;
  } catch {
    return null;
  }
}

/**
 * The tab's frames by frame id, each with its site and the sites it is embedded in (chain,
 * from the tab's down to its own). A frame that has no address of its own, as about:blank
 * and srcdoc, is what the page around it wrote: it counts as that page's site.
 */
export async function frameTree(tabId) {
  const list = (await chrome.webNavigation.getAllFrames({ tabId })) ?? [];
  const tree = new Map(list.map((frame) => [frame.frameId, { ...frame }]));
  const place = (frame) => {
    if (frame.chain) return frame;
    const parent = tree.get(frame.parentFrameId);
    const parentFrame = parent && parent !== frame ? place(parent) : null;
    const around = parentFrame ? parentFrame.chain : [];
    const aroundURLs = parentFrame ? parentFrame.urls : [];
    frame.origin = originOf(frame.url) ?? (/^(about|data):/.test(frame.url) ? around.at(-1) : undefined) ?? null;
    frame.chain = [...around, frame.origin];
    frame.urls = [...aroundURLs, frame.url ?? ""];
    return frame;
  };
  for (const frame of tree.values()) place(frame);
  return tree;
}

/** The sites embedded in a tab besides its own. */
export function sitesIn(tree) {
  const sites = new Set([...tree.values()].flatMap((frame) => frame.chain).filter(Boolean));
  sites.delete(tree.get(0)?.origin);
  return [...sites];
}

/**
 * Runs an injected function in the tab's page (which must still be on the expected site) or,
 * with documentId, in that document.
 */
export async function runInPage({ tabId, expectOrigin, documentId }, func, args = [], world = "ISOLATED") {
  let injection;
  try {
    const target = documentId ? { tabId, documentIds: [documentId] } : { tabId };
    [injection] = await chrome.scripting.executeScript({ target, func, args: [documentId ? null : (expectOrigin ?? null), ...args], world });
  } catch (error) {
    if (documentId && /document/i.test(error.message)) throw new CommandError("stale_element", "the embedded page was replaced by another; read the page again");
    throw error;
  }
  const result = injection?.result;
  if (!result) throw new CommandError("no_result", "the page returned nothing");
  if (result.error) throw new CommandError(result.error, result.message);
  return { ...result, ran: injection.documentId };
}

/** Runs a function that numbers elements in the tab's page. */
async function numberTop({ tabId, expectOrigin }, func, args) {
  for (let tries = 0; tries < 5; tries++) {
    const top = await chrome.webNavigation.getFrame({ tabId, frameId: 0 });
    const read = await numberPage(tabId, top?.documentId, (first) => runInPage({ tabId, expectOrigin }, func, [...args(first)]));
    if (read?.next > SLOT) throw new CommandError("failed", "this tab has no numbers left for its elements; open the page in a new one");
    if (read) return read;
  }
  throw new CommandError("failed", "the page kept loading anew; read it again in a moment");
}

/**
 * Asks embedded documents for their place, and gives each a slot for its numbers. The
 * document keeps its slot: one that has none, or has lost its numbers as this extension was
 * reloaded, gets one that was never used.
 */
async function placed(tabId, frames) {
  await Promise.all(
    frames.map(async (frame) => {
      const probe = await runInPage({ tabId, documentId: frame.documentId }, probeFrame).catch((error) => {
        frame.closed = /cannot|error page|extensions? gallery|missing host/i.test(error.message);
        return null;
      });
      if (!probe) return;
      frame.index = probe.index;
      frame.slot = probe.slot ?? (await newSlot(tabId));
    }),
  );
  return frames;
}

/** The embedded document an element's number belongs to; null for the page itself. */
export async function frameOfElement(tabId, element, tree) {
  const slot = Math.floor(element / SLOT);
  if (slot === 0) return null;
  const frames = [...tree.values()].filter((frame) => frame.frameId !== 0);
  const slots = await Promise.all(frames.map((frame) => runInPage({ tabId, documentId: frame.documentId }, probeFrame).then((probe) => probe.slot, () => null)));
  const frame = frames[slots.indexOf(slot)];
  if (!frame) throw new CommandError("stale_element", `element ${element} is gone with the embedded page it was in; read the page again`);
  return frame;
}

/**
 * Everything in a tab's documents in reading order, embedded pages where they show:
 * collectPage's answer for the page itself, with the items of all. Pages whose site, or one
 * they are embedded in, is not among args.frames are left out and said to be, without naming
 * the site; unread counts those that may be read in a moment, so what is in them is not known:
 * not the ones the user (args.kept) or the browser keeps agents out of. embedded are the
 * embedded documents that were read.
 */
export async function readDocuments(args, detail) {
  const { tabId, expectOrigin } = args;
  const tree = await frameTree(tabId);
  const open = new Set([expectOrigin, ...(args.frames ?? [])]);
  const embedded = [...tree.values()].filter((frame) => frame.frameId !== 0);
  const readable = embedded.filter((frame) => frame.chain.every((site) => open.has(site)));
  const kept = new Set(args.kept ?? []);
  const [page] = await Promise.all([numberTop(args, collectPage, (first) => [0, first, detail]), placed(tabId, readable)]);

  const items = [];
  const done = [];
  let unread = 0;
  const add = async (found, parentId, left, top) => {
    const inside = await Promise.all(
      found.map(async (item) => {
        if (item.frame === undefined) return null;
        const under = embedded.filter((frame) => frame.parentFrameId === parentId);
        const frame = under.find((one) => one.index === item.frame && item.frame >= 0) ?? (under.length === 1 ? under[0] : undefined);
        if (!frame?.slot) return { frame };
        const read = await runInPage({ tabId, documentId: frame.documentId }, collectPage, [frame.slot, frame.slot * SLOT + 1, detail]).catch(() => null);
        return { frame, read };
      }),
    );
    for (const [i, item] of found.entries()) {
      const bottom = item.bottom + top;
      if (!inside[i]) {
        items.push({ ...item, bottom, ...(item.x === undefined ? {} : { x: item.x + left, y: item.y + top }) });
        continue;
      }
      const { frame, read } = inside[i];
      const from = read && frame.origin && frame.origin !== expectOrigin ? ` from ${frame.origin.replace("https://", "")}` : "";
      const what = `embedded page${item.name ? ` ${JSON.stringify(item.name)}` : ""}${from}`;
      if (read?.loading) unread++;
      if (read) {
        done.push(frame.documentId);
        if (read.items.length === 0) continue;
        items.push({ text: `--- ${what}:`, bottom, mark: true });
        await add(read.items, frame.frameId, left + item.left, top + item.top);
        items.push({ text: "--- end of the embedded page", bottom, mark: true });
      } else if (frame?.chain.some((site) => kept.has(site))) {
        items.push({ text: "--- embedded page: not read; the user does not let agents use its site", bottom, mark: true });
      } else if (frame && (frame.closed || frame.errorOccurred || frame.chain.includes(null))) {
        items.push({ text: `--- ${what}: the browser lets no extension read it. It can be worked in the window instead: browser_show`, bottom, mark: true });
      } else {
        unread++;
        items.push({ text: `--- ${what}: not read, as it has only just loaded; read again`, bottom, mark: true });
      }
    }
  };
  await add(page.items, 0, 0, 0);
  return { ...page, items, unread, embedded: done, document: page.ran };
}

/** The lines of readDocuments' items. */
export const linesOf = (items) => items.map((item) => ({ text: lineOf(item), bottom: item.bottom, element: item.id !== undefined && item.text === undefined }));

/** The rows of the tab's tables and lists, or of element `within` (collectRows), with unread as in readDocuments. */
export async function readRows(args, within) {
  const { tabId, documentId } = args;
  if (documentId || within) {
    let res = documentId
      ? await runInPage(args, collectRows, [0, within])
      : await numberTop(args, collectRows, (first) => [first, within]);
    if (res.needInit && !within) {
      if (documentId) {
        const frame = [...(await frameTree(tabId)).values()].find((f) => f.documentId === documentId);
        const slot = frame?.slot ?? 0;
        await runInPage(args, collectPage, [slot, slot * SLOT + 1, false]);
        res = await runInPage(args, collectRows, [0, 0]);
      } else {
        await numberTop(args, collectPage, (first) => [0, first, false]);
        res = await numberTop(args, collectRows, (first) => [first, 0]);
      }
    }
    return { rows: res.rows, loading: res.loading, unread: 0 };
  }
  const tree = await frameTree(tabId);
  if ([...tree.values()].every((frame) => frame.frameId === 0)) {
    let res = await numberTop(args, collectRows, (first) => [first, 0]);
    if (res.needInit) {
      await numberTop(args, collectPage, (first) => [0, first, false]);
      res = await numberTop(args, collectRows, (first) => [first, 0]);
    }
    return { rows: res.rows, loading: res.loading, unread: 0 };
  }
  const whole = await readDocuments(args, true); // numbers every document
  // One that loads anew in between has rows that are not known.
  const read = await Promise.all([
    numberTop(args, collectRows, (first) => [first, 0]),
    ...whole.embedded.map((id) => runInPage({ tabId, documentId: id }, collectRows, [0, 0]).catch(() => null)),
  ]);
  const unread = whole.unread + read.filter((one) => !one).length + (read[0].ran === whole.document ? 0 : 1);
  return { rows: read.flatMap((one) => one?.rows ?? []), unread, loading: whole.loading || read.some((one) => one?.loading) };
}

/** Whether the tab's page shows an embedded page of one of the sites in `kept`, or a page with one in it. */
export async function keptInView(tabId, kept) {
  const tree = await frameTree(tabId);
  const shows = async (frame) => {
    if (frame.frameId === 0) return true;
    const parent = tree.get(frame.parentFrameId);
    const { index } = await runInPage({ tabId, documentId: frame.documentId }, probeFrame).catch(() => ({ index: -1 }));
    // One that cannot be told is taken to show.
    const there = await runInPage({ tabId, documentId: parent.documentId }, frameShows, [index]).catch(() => ({ shows: true }));
    return there.shows && shows(parent);
  };
  for (const frame of tree.values()) {
    if (frame.frameId !== 0 && kept.includes(frame.origin) && (await shows(frame))) return true;
  }
  return false;
}

function frameShows(_, index) {
  const el = [...document.querySelectorAll("iframe,frame")].find((frame) => index >= 0 && frame.contentWindow === window[index]);
  if (!el) return { shows: true };
  const rect = el.getBoundingClientRect();
  return { shows: rect.width >= 5 && rect.height >= 5 && el.checkVisibility({ visibilityProperty: true, opacityProperty: true }) };
}

/**
 * Calls step for the page around each embedded page, from the document's parent up to the
 * tab's page: step(where, index, point) gets the document to run in, the index of the frame
 * in it and the point in the frame, and returns the same point in that document.
 */
export async function throughParents({ tabId, expectOrigin, documentId }, point, step) {
  if (!documentId) return point;
  const tree = await frameTree(tabId);
  let frame = [...tree.values()].find((one) => one.documentId === documentId);
  if (!frame) throw new CommandError("stale_element", "the embedded page moved; read the page again");
  while (frame.frameId !== 0) {
    const { index, slot } = await runInPage({ tabId, documentId: frame.documentId }, probeFrame);
    const parent = tree.get(frame.parentFrameId);
    if (!parent) throw new CommandError("stale_element", "the enclosing page moved; read the page again");
    const where = parent.frameId === 0 ? { tabId, expectOrigin } : { tabId, documentId: parent.documentId };
    point = await step(where, index, { ...point, slot });
    frame = parent;
  }
  return point;
}
