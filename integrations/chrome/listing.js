// The text of a page for an agent, from what collect.js found in its documents.

/** An item as a line of text. */
export function lineOf(item) {
  if (item.text !== undefined) return item.text;
  const clip = (text, max) => JSON.stringify((text ?? "").replace(/\s+/g, " ").trim().slice(0, max));
  let line = `[${item.id}] ${item.role}`;
  if (item.name || item.role !== "scrollarea") line += ` ${clip(item.name, 100)}`;
  if (item.on !== undefined) line += ` = ${item.on ? "on" : "off"}`;
  else if (item.value && /\S/.test(item.value)) line += ` = ${clip(item.value, 80)}`;
  if (item.disabled) line += " (disabled)";
  if (item.more) {
    const ways = [item.more.up && "above", item.more.down && "below", item.more.left && "to the left", item.more.right && "to the right"].filter(Boolean);
    line += ways.length > 0 ? ` (scrolls by itself; more ${ways.join(" and ")})` : "";
  }
  return line;
}

// A page shorter than this is given whole; a longer one only around the viewport unless
// asked for whole. A passage is cut at PASSAGE characters there. 0.4.6 gave a page of 20 long
// passages 11,237 characters, most of them screens below what the agent looked at (2026-12-21).
const SHORT = 4000;
const PASSAGE = 300;

/**
 * The lines given: those that fit in maxChars (cut: some did not). A long page, unless whole
 * is asked for, is given from half a screen above the viewport to a screen below it, its long
 * passages cut short; above and below are how many lines are left out, belowElements how many
 * of those below are elements. A page that does not fit even so leaves out what is above the
 * viewport, so that scrolling down and reading again goes on where the last read stopped.
 */
function fit(lines, { maxChars, whole, viewportHeight }) {
  const size = (list) => list.reduce((n, line) => n + line.text.length + 1, 0);
  let view = lines;
  let [above, below, belowElements] = [0, 0, 0];
  if (!whole && size(lines) > SHORT && viewportHeight > 0) {
    view = lines.filter((line) => line.bottom > -viewportHeight / 2 && line.bottom < 2 * viewportHeight);
    if (view.length === 0) view = lines.filter((line) => line.bottom > 0).slice(0, 1);
    const first = lines.indexOf(view[0]);
    const last = lines.indexOf(view.at(-1));
    above = first;
    below = lines.length - 1 - last;
    belowElements = lines.slice(last + 1).filter((line) => line.element).length;
    view = view.map((line) => (line.element || line.text.length <= PASSAGE ? line : { ...line, text: `${line.text.slice(0, PASSAGE)}… (+${line.text.length - PASSAGE} characters)` }));
  }
  if (size(view) > maxChars) {
    const shown = view.filter((line) => line.bottom > 0);
    above += view.length - shown.length;
    view = shown;
  }
  const slice = [];
  let used = 0;
  let cut = false;
  for (const line of view) {
    if (used + line.text.length > maxChars) {
      cut = true;
      // A passage longer than all that may be returned is given as far as it fits.
      if (slice.length === 0) slice.push({ ...line, text: line.text.slice(0, maxChars) });
      break;
    }
    slice.push(line);
    used += line.text.length + 1;
  }
  return { slice, cut, above, below, belowElements };
}

// Lines are compared by how many times each occurs, so a repeated line that appears once
// more is a change.
function counts(list) {
  const map = new Map();
  for (const { text } of list) map.set(text, (map.get(text) ?? 0) + 1);
  return map;
}

// What each session was last shown of a tab's document: tab id -> { document, sessions }.
const shownIn = new Map();
chrome.tabs.onRemoved.addListener((tabId) => shownIn.delete(tabId));

/**
 * What is given of the lines that fit: with changesOnly, and when little changed since what
 * the session was shown, only the new lines (mode "changes", gone: how many it saw went
 * away). What the session is given is kept as what it was shown. With peek it is given such
 * changes or nothing.
 */
export function listing(lines, { tabId, document, session, maxChars, whole, viewportHeight, changesOnly, peek }) {
  const { slice, cut, above, below, belowElements } = fit(lines, { maxChars, whole, viewportHeight });
  const left = { truncated: cut, above, below, belowElements };
  if (shownIn.get(tabId)?.document !== document) shownIn.set(tabId, { document, sessions: new Map() });
  const { sessions } = shownIn.get(tabId);
  const shown = sessions.get(session);
  const text = (list) => list.map((line) => line.text).join("\n");
  if (changesOnly && shown) {
    const left = new Map(shown.counts);
    let fresh = slice.filter((line) => {
      const times = left.get(line.text) ?? 0;
      left.set(line.text, times - 1);
      return times <= 0;
    });
    const now = counts(lines);
    let gone = 0;
    const next = new Map();
    for (const [line, times] of shown.counts) {
      const kept = Math.min(times, now.get(line) ?? 0);
      gone += times - kept;
      if (kept) next.set(line, kept);
    }
    for (const line of fresh) next.set(line.text, (next.get(line.text) ?? 0) + 1);

    // Compare the surviving occurrences in order, including repeated lines.
    const retained = (list, other) => {
      const available = counts(other);
      return list.filter(({ text }) => {
        const n = available.get(text) ?? 0;
        if (!n) return false;
        available.set(text, n - 1);
        return true;
      });
    };
    const before = retained(shown.slice, slice);
    const after = retained(slice, shown.slice);
    if (before.some((line, i) => line.text !== after[i].text)) {
      let start = 0, end = 0;
      while (shown.slice[start]?.text === slice[start]?.text) start++;
      while (shown.slice.at(-end - 1)?.text === slice.at(-end - 1)?.text) end++;
      fresh = slice.slice(start, slice.length - end);
    }
    if (fresh.length <= 40 && fresh.length * 2 <= slice.length) {
      sessions.set(session, { slice, counts: next });
      return { text: text(fresh), mode: "changes", gone, ...left };
    }
  }
  if (peek) return { text: "", mode: "full", gone: 0, ...left };
  sessions.set(session, { slice, counts: counts(slice) });
  return { text: text(slice), mode: "full", gone: 0, ...left };
}

/**
 * Searches page lines by text (substring or /regex/flags) and/or element role,
 * returning up to `limit` matches with up to `context` surrounding lines per match.
 */
export function findLines(lines, { text = "", role = "", limit = 15, context = 1 } = {}) {
  const maxMatches = Math.min(Math.max(Number(limit) || 15, 1), 50);
  const query = String(text ?? "").trim();
  const wantRole = String(role ?? "").trim().toLowerCase();
  let matcher = null;
  if (query) {
    const m = /^\/(.+)\/([a-z]*)$/.exec(query);
    if (m) {
      try {
        matcher = new RegExp(m[1], m[2].includes("i") ? m[2] : m[2] + "i");
      } catch {
        matcher = null;
      }
    }
  }
  const needle = query.toLowerCase();
  const roleRe = wantRole ? new RegExp(`^\\s*\\[\\d+\\]\\s+${wantRole.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\b`, "i") : null;

  const hitIndices = [];
  for (let i = 0; i < lines.length; i++) {
    const lineText = lines[i].text;
    if (roleRe && !roleRe.test(lineText)) continue;
    if (query) {
      if (matcher) matcher.lastIndex = 0;
      const ok = matcher ? matcher.test(lineText) : lineText.toLowerCase().includes(needle);
      if (!ok) continue;
    }
    hitIndices.push(i);
  }

  const shownHits = hitIndices.slice(0, maxMatches);
  const included = new Set();
  for (const idx of shownHits) {
    const from = Math.max(0, idx - context);
    const to = Math.min(lines.length - 1, idx + context);
    for (let j = from; j <= to; j++) included.add(j);
  }
  const ordered = [...included].sort((a, b) => a - b);
  const out = [];
  let prev = -2;
  for (const idx of ordered) {
    if (prev >= 0 && idx > prev + 1) out.push("---");
    out.push(lines[idx].text);
    prev = idx;
  }
  return {
    text: out.join("\n"),
    matches: hitIndices.length,
    shown: shownHits.length,
    totalLines: lines.length,
  };
}
