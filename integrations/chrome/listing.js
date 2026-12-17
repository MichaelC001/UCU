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

/**
 * The lines that fit in maxChars (cut: some did not). A page that does not fit leaves out
 * what is above the viewport (above: how many lines), so that scrolling down and reading
 * again goes on where the last read stopped.
 */
function fit(lines, maxChars) {
  let view = lines;
  if (lines.reduce((size, line) => size + line.text.length + 1, 0) > maxChars) view = lines.filter((line) => line.bottom > 0);
  const slice = [];
  let size = 0;
  let cut = false;
  for (const line of view) {
    if (size + line.text.length > maxChars) {
      cut = true;
      // A passage longer than all that may be returned is given as far as it fits.
      if (slice.length === 0) slice.push({ ...line, text: line.text.slice(0, maxChars) });
      break;
    }
    slice.push(line);
    size += line.text.length + 1;
  }
  return { slice, cut, above: lines.length - view.length };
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
export function listing(lines, { tabId, document, session, maxChars, changesOnly, peek }) {
  const { slice, cut, above } = fit(lines, maxChars);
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
      return { text: text(fresh), mode: "changes", gone, truncated: cut, above };
    }
  }
  if (peek) return { text: "", mode: "full", gone: 0, truncated: cut, above };
  sessions.set(session, { slice, counts: counts(slice) });
  return { text: text(slice), mode: "full", gone: 0, truncated: cut, above };
}
