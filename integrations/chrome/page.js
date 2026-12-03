// Functions injected into pages. Each is serialized on its own, so none may reference
// anything outside itself. Elements an agent can act on get a number that stays the same
// while the element exists; the numbers live in the page's isolated world. Each first
// checks that the page is still on the site the daemon approved: the tab may have moved
// between that check and this script.

/**
 * The page as text: body text by paragraph, and each actionable element as
 * `[number] role "name"`; the actionable elements inside one are listed after it. A page
 * longer than maxChars is given from the top of the viewport down. With changesOnly, and
 * when little changed since what this session was last shown of this document, only the
 * lines that are new or different are returned.
 */
export function snapshotPage(expectOrigin, session, maxChars, changesOnly) {
  if (location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const INTERACTIVE =
    'a[href],button,input:not([type="hidden"]),textarea,select,summary,[contenteditable=""],[contenteditable="true"],' +
    '[role="button"],[role="link"],[role="textbox"],[role="searchbox"],[role="combobox"],[role="checkbox"],' +
    '[role="radio"],[role="switch"],[role="tab"],[role="menuitem"],[role="option"]';
  const SKIPPED = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "SVG", "CANVAS", "VIDEO", "AUDIO", "IFRAME", "OBJECT", "EMBED"]);
  const ROLES = { link: "link", tab: "tab", menuitem: "menuitem", option: "option", checkbox: "checkbox", radio: "radio", switch: "switch", textbox: "textfield", searchbox: "textfield", combobox: "popup" };

  // Element numbers are shared by every session; what each was shown is its own
  // (session -> line -> how many times it was shown).
  const store = (globalThis.__ucu ??= { ids: new WeakMap(), byId: new Map(), next: 1, shown: new Map() });
  for (const [id, el] of store.byId) {
    if (!el.isConnected) store.byId.delete(id);
  }
  const numberOf = (el) => {
    let id = store.ids.get(el);
    if (!id) {
      id = store.next++;
      store.ids.set(el, id);
    }
    store.byId.set(id, el);
    return id;
  };

  const clean = (text) => (text ?? "").replace(/\s+/g, " ").trim();
  const quote = (text) => JSON.stringify(text);

  const nameOf = (el) =>
    clean(
      el.getAttribute("aria-label") ||
        el.innerText ||
        el.getAttribute("title") ||
        el.querySelector?.("img[alt]")?.getAttribute("alt") ||
        "",
    ).slice(0, 100);

  const fieldName = (el) =>
    clean(el.getAttribute("aria-label") || el.placeholder || el.labels?.[0]?.innerText || el.name || "").slice(0, 100);

  const describe = (el) => {
    const id = numberOf(el);
    const tag = el.tagName;
    const role = el.getAttribute("role");
    const value = (text) => (text ? ` = ${quote(clean(text).slice(0, 80))}` : "");
    if (tag === "INPUT") {
      const type = (el.getAttribute("type") || "text").toLowerCase();
      if (type === "checkbox" || type === "radio") return `[${id}] ${type} ${quote(fieldName(el))} = ${el.checked ? "on" : "off"}`;
      if (type === "submit" || type === "button" || type === "reset") return `[${id}] button ${quote(clean(el.value) || fieldName(el))}`;
      // What a password field holds is never sent.
      if (type === "password") return `[${id}] securefield ${quote(fieldName(el))}`;
      return `[${id}] textfield ${quote(fieldName(el))}${value(el.value)}`;
    }
    if (tag === "TEXTAREA") return `[${id}] textarea ${quote(fieldName(el))}${value(el.value)}`;
    if (tag === "SELECT") return `[${id}] popup ${quote(fieldName(el))}${value(el.selectedOptions[0]?.text)}`;
    if (el.isContentEditable) {
      const label = clean(el.getAttribute("aria-label") || el.getAttribute("title") || "").slice(0, 100);
      return `[${id}] textarea ${quote(label)}${value(el.innerText)}`;
    }
    if (role === "checkbox" || role === "radio" || role === "switch") {
      return `[${id}] ${ROLES[role]} ${quote(nameOf(el))} = ${el.getAttribute("aria-checked") === "true" ? "on" : "off"}`;
    }
    if (tag === "A") return `[${id}] link ${quote(nameOf(el))}`;
    return `[${id}] ${ROLES[role] ?? "button"} ${quote(nameOf(el))}`;
  };

  /** The page's lines, { text, at }: at is the node the line starts with, to tell where it is. */
  const pageLines = () => {
    const lines = [];
    let inline = "";
    let start = null;

    const flush = () => {
      const text = clean(inline);
      inline = "";
      // A heading mark with no text after it says nothing.
      if (text && !/^#+$/.test(text)) lines.push({ text, at: start });
      start = null;
    };

    // Inside an actionable element (quiet) the text is its name; only the actionable
    // elements in it, such as the buttons of a card that is a link, get lines of their own.
    const walk = (node, quiet) => {
      if (node.nodeType === Node.TEXT_NODE) {
        if (quiet) return;
        if (!start && /\S/.test(node.nodeValue)) start = node;
        inline += node.nodeValue;
        return;
      }
      if (node.nodeType !== Node.ELEMENT_NODE) return;
      const tag = node.tagName.toUpperCase();
      if (SKIPPED.has(tag) || node.hidden || node.getAttribute("aria-hidden") === "true") return;
      const style = getComputedStyle(node);
      if (style.display === "none" || style.visibility === "hidden") return;

      if (node.matches(INTERACTIVE)) {
        flush();
        const rect = node.getBoundingClientRect();
        if (rect.width === 0 && rect.height === 0) return;
        lines.push({ text: describe(node), at: node });
        quiet = true;
      } else if (tag === "IMG") {
        const alt = clean(node.getAttribute("alt"));
        if (alt && !quiet) {
          start ??= node;
          inline += ` [image: ${alt}] `;
        }
        return;
      }

      const block = !style.display.startsWith("inline") && style.display !== "contents";
      if (block) flush();
      if (/^H[1-6]$/.test(tag) && !quiet) inline += "#".repeat(Number(tag[1])) + " ";
      for (const child of node.childNodes) walk(child, quiet);
      if (node.shadowRoot) for (const child of node.shadowRoot.childNodes) walk(child, quiet);
      if (block) flush();
    };

    // A document with no body, such as an image opened by itself, is walked from its root.
    const root = document.body ?? document.documentElement;
    if (root) walk(root, false);
    flush();
    return lines;
  };

  /**
   * The lines that fit in maxChars (cut: some did not). A page that does not fit leaves
   * out what is above the viewport (above: how many lines), so that scrolling down and
   * reading again goes on where the last read stopped.
   */
  const fit = (lines) => {
    let view = lines;
    if (lines.reduce((size, line) => size + line.text.length + 1, 0) > maxChars) {
      const bottomOf = (node) => {
        if (node.nodeType !== Node.TEXT_NODE) return node.getBoundingClientRect().bottom;
        const range = document.createRange();
        range.selectNodeContents(node);
        return range.getBoundingClientRect().bottom;
      };
      view = lines.filter((line) => !line.at || bottomOf(line.at) > 0);
    }
    const slice = [];
    let size = 0;
    let cut = false;
    for (const line of view) {
      if (size + line.text.length > maxChars) {
        cut = true;
        // A passage longer than all that may be returned is given as far as it fits.
        if (slice.length === 0) slice.push({ text: line.text.slice(0, maxChars), at: line.at });
        break;
      }
      slice.push(line);
      size += line.text.length + 1;
    }
    return { slice, cut, above: lines.length - view.length };
  };

  // Lines are compared by how many times each occurs, so a repeated line that appears
  // once more is a change.
  const counts = (list) => {
    const map = new Map();
    for (const line of list) map.set(line.text, (map.get(line.text) ?? 0) + 1);
    return map;
  };

  /**
   * What is given of the lines that fit (slice of all the page's lines): with
   * changesOnly, and when little changed since what the session was shown, only the new
   * lines (mode "changes", gone: how many it saw went away). What the session is given
   * is kept as what it was shown.
   */
  const compare = (lines, slice) => {
    const shown = store.shown.get(session);
    if (changesOnly && shown) {
      const left = new Map(shown);
      const fresh = slice.filter((line) => {
        const times = left.get(line.text) ?? 0;
        left.set(line.text, times - 1);
        return times <= 0;
      });
      if (fresh.length <= 40 && fresh.length * 2 <= slice.length) {
        // What the session saw and is still on the page stays seen.
        const now = counts(lines);
        const next = new Map();
        let gone = 0;
        for (const [text, times] of shown) {
          const kept = Math.min(times, now.get(text) ?? 0);
          gone += times - kept;
          if (kept > 0) next.set(text, kept);
        }
        for (const line of fresh) next.set(line.text, (next.get(line.text) ?? 0) + 1);
        store.shown.set(session, next);
        return { listed: fresh, mode: "changes", gone };
      }
    }
    store.shown.set(session, counts(slice));
    return { listed: slice, mode: "full", gone: 0 };
  };

  const lines = pageLines();
  const { slice, cut, above } = fit(lines);
  const { listed, mode, gone } = compare(lines, slice);
  return {
    url: location.href,
    title: document.title,
    text: listed.map((line) => line.text).join("\n"),
    mode,
    gone,
    truncated: mode === "full" && cut,
    above,
    scrollY: Math.round(scrollY),
    pageHeight: document.documentElement.scrollHeight,
    viewportHeight: innerHeight,
  };
}

/** The name of the element with this number, as a click on it reads: its label or text. */
export function nameOf(expectOrigin, number) {
  if (location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const el = globalThis.__ucu?.byId.get(number);
  if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
  const button = el.tagName === "INPUT" && ["submit", "button", "reset"].includes(el.type);
  const name =
    el.getAttribute("aria-label") ||
    (button ? el.value : el.innerText) ||
    el.labels?.[0]?.innerText ||
    el.getAttribute("title") ||
    el.querySelector?.("img[alt]")?.getAttribute("alt") ||
    "";
  return { name: name.replace(/\s+/g, " ").trim().slice(0, 100) };
}

/** The middle of an element scrolled into view, or of the page for 0, in CSS pixels of the viewport. */
export function pointOf(expectOrigin, number) {
  if (location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  let x = innerWidth / 2;
  let y = innerHeight / 2;
  if (number) {
    const el = globalThis.__ucu?.byId.get(number);
    if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
    el.scrollIntoView({ block: "center", inline: "center" });
    const rect = el.getBoundingClientRect();
    x = rect.left + rect.width / 2;
    y = rect.top + rect.height / 2;
  }
  return { x, y, viewportHeight: innerHeight };
}

/**
 * Clicks the element with this number. A link or a form that would open its page in a new
 * tab does not: the page's own handlers still get the click, and the address comes back
 * (opens) for the extension to open in the background. A form that posts is left to the
 * page, as its request cannot be made again from here.
 */
export function clickElement(expectOrigin, number) {
  if (location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const el = globalThis.__ucu?.byId.get(number);
  if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };

  // A target opens a new tab when it is _blank or names no frame of this page.
  const newTab = (target) => {
    const name = (target || document.querySelector("base[target]")?.target || "").trim();
    if (["", "_self", "_parent", "_top"].includes(name.toLowerCase())) return false;
    if (name.toLowerCase() === "_blank") return true;
    return ![...document.querySelectorAll("iframe, frame")].some((frame) => frame.name === name);
  };
  const addressOf = (event) => {
    if (event.type === "click") {
      const link = event.composedPath().find((node) => node instanceof HTMLAnchorElement || node instanceof HTMLAreaElement);
      return link?.hasAttribute("href") && !link.hasAttribute("download") && newTab(link.target) ? link.href : null;
    }
    const form = event.target;
    const by = event.submitter;
    const method = by?.hasAttribute("formmethod") ? by.formMethod : form.method;
    const target = by?.hasAttribute("formtarget") ? by.formTarget : form.target;
    if (method !== "get" || !newTab(target)) return null;
    const address = new URL(by?.hasAttribute("formaction") ? by.formAction : form.action);
    address.search = new URLSearchParams(new FormData(form, by)).toString();
    return address.href;
  };
  // On the window, after the page's own handlers there: what one of them prevented
  // stays the page's to do.
  let opens = null;
  const intercept = (event) => {
    if (event.defaultPrevented || opens) return;
    try {
      const address = addressOf(event);
      if (address && /^https?:$/.test(new URL(address).protocol)) {
        event.preventDefault();
        opens = address;
      }
    } catch {
      // An address that does not parse is left to the page.
    }
  };

  el.scrollIntoView({ block: "center", inline: "center" });
  const rect = el.getBoundingClientRect();
  const point = {
    bubbles: true,
    cancelable: true,
    composed: true,
    view: window,
    button: 0,
    clientX: rect.left + rect.width / 2,
    clientY: rect.top + rect.height / 2,
  };
  const pointer = { ...point, pointerId: 1, pointerType: "mouse", isPrimary: true };
  el.dispatchEvent(new PointerEvent("pointerdown", pointer));
  el.dispatchEvent(new MouseEvent("mousedown", point));
  el.focus?.({ preventScroll: true });
  el.dispatchEvent(new PointerEvent("pointerup", pointer));
  el.dispatchEvent(new MouseEvent("mouseup", point));
  addEventListener("click", intercept);
  addEventListener("submit", intercept);
  try {
    el.click();
  } finally {
    removeEventListener("click", intercept);
    removeEventListener("submit", intercept);
  }
  return { done: true, opens };
}

/** Replaces the text of a field, or picks a popup's option by its text; submit presses Return after. */
export function typeIntoElement(expectOrigin, number, text, submit) {
  if (location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const el = globalThis.__ucu?.byId.get(number);
  if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
  // Only text fields take text: a checkbox's or a button's value is not what it shows.
  const kind = el.tagName === "INPUT" ? el.type : "";
  if (kind === "checkbox" || kind === "radio") return { error: "not_editable", message: `element ${number} is a ${kind}; click it to switch it` };
  if (["button", "submit", "reset", "image", "file"].includes(kind)) return { error: "not_editable", message: `element ${number} does not take text` };

  el.scrollIntoView({ block: "center", inline: "center" });
  el.focus?.({ preventScroll: true });

  if (el.tagName === "SELECT") {
    const option = [...el.options].find((item) => item.text.trim() === text.trim() || item.value === text);
    if (!option) return { error: "no_option", message: `the popup has no option ${JSON.stringify(text)}` };
    el.value = option.value;
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  } else if (el.tagName === "INPUT" || el.tagName === "TEXTAREA") {
    // Written through the native setter so the page's framework notices the change.
    const prototype = el.tagName === "INPUT" ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
    Object.getOwnPropertyDescriptor(prototype, "value").set.call(el, text);
    el.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertText", data: text }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  } else if (el.isContentEditable) {
    getSelection().selectAllChildren(el);
    document.execCommand("insertText", false, text);
  } else {
    return { error: "not_editable", message: `element ${number} does not take text` };
  }

  if (submit) {
    const key = { key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true, cancelable: true, composed: true };
    const proceed = el.dispatchEvent(new KeyboardEvent("keydown", key));
    el.dispatchEvent(new KeyboardEvent("keypress", key));
    el.dispatchEvent(new KeyboardEvent("keyup", key));
    // Return in a text area starts a new line; it does not send the form.
    if (proceed && el.form && el.tagName !== "TEXTAREA") el.form.requestSubmit();
  }
  return { done: true };
}

/** Scrolls the page by screens. */
export function scrollPage(expectOrigin, direction, pages) {
  if (location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  scrollBy({ top: innerHeight * 0.85 * pages * (direction === "up" ? -1 : 1), behavior: "instant" });
  return { done: true };
}

/**
 * Where a press goes, in CSS pixels of the viewport: the middle of element `from` (scrolled
 * into view), and the middle of element `to` or, without one, `from`, moved by dx, dy.
 */
export function spotsOf(expectOrigin, from, to, dx, dy) {
  if (location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const middle = (number) => {
    const el = globalThis.__ucu?.byId.get(number);
    if (!el || !el.isConnected) return null;
    const rect = el.getBoundingClientRect();
    return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
  };
  const start = globalThis.__ucu?.byId.get(from);
  if (!start || !start.isConnected) return { error: "stale_element", message: `element ${from} is gone; read the page again` };
  start.scrollIntoView({ block: "center", inline: "center" });
  const a = middle(from);
  const b = to ? middle(to) : { ...a };
  if (!b) return { error: "stale_element", message: `element ${to} is gone; read the page again` };
  return { from: a, to: { x: b.x + dx, y: b.y + dy }, width: innerWidth, height: innerHeight };
}

/**
 * Presses element `number` along a path of viewport points ({x, y, at}: seconds after the
 * press) and lets go `up` seconds after it, with the events a mouse makes: pointer and
 * mouse events at the element under each point (or the one that captured the pointer), and,
 * when what is pressed is draggable, a drag and drop as Chrome starts one once the pointer
 * has moved a few pixels. A press that does not move ends with a click. These events are
 * not trusted: a page that checks for that ignores them.
 */
export async function pressAlong(expectOrigin, number, path, up) {
  if (location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const el = globalThis.__ucu?.byId.get(number);
  if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };

  // Chrome runs a hidden tab's timers at most once a second, so the wait yields through a
  // message channel instead, which it does not hold back; the page's own timers still run.
  const t0 = performance.now();
  const channel = new MessageChannel();
  const yieldOnce = () => new Promise((resolve) => {
    channel.port1.onmessage = resolve;
    channel.port2.postMessage(0);
  });
  const until = async (at) => {
    while (performance.now() < t0 + at * 1000) await yieldOnce();
  };
  const under = (p) => document.elementFromPoint(p.x, p.y) ?? document.documentElement;
  const mouse = (p, buttons) => ({
    bubbles: true, cancelable: true, composed: true, view: window, button: 0, buttons,
    clientX: p.x, clientY: p.y, screenX: screenX + p.x, screenY: screenY + p.y,
  });
  const pointer = (p, buttons) => ({ ...mouse(p, buttons), pointerId: 1, pointerType: "mouse", isPrimary: true, width: 1, height: 1, pressure: buttons ? 0.5 : 0 });
  const fire = (target, Kind, type, init) => target.dispatchEvent(new Kind(type, init));

  const first = path[0];
  let target = under(first);
  if (!el.contains(target)) target = el; // something lies over it: press the element itself
  fire(target, PointerEvent, "pointermove", pointer(first, 0));
  fire(target, MouseEvent, "mousemove", mouse(first, 0));
  fire(target, PointerEvent, "pointerdown", pointer(first, 1));
  if (fire(target, MouseEvent, "mousedown", mouse(first, 1))) target.closest?.("input,textarea,select,button,a[href],[tabindex],[contenteditable]")?.focus?.({ preventScroll: true });
  const captor = () => {
    for (let node = target; node; node = node.parentElement) if (node.hasPointerCapture?.(1)) return node;
    return null;
  };

  // A drag and drop starts from what is draggable once the pointer has moved 4 pixels.
  let source = null;
  for (let node = target; node; node = node.parentElement) if (node.draggable) { source = node; break; }
  const data = new DataTransfer();
  const drag = (p) => ({ ...mouse(p, 1), dataTransfer: data });
  let dragging = false;
  let over = null;
  let accepted = false;
  let moved = false;
  let last = first;

  for (const p of path.slice(1)) {
    await until(p.at);
    last = p;
    if (Math.hypot(p.x - first.x, p.y - first.y) > 4) moved = true;
    if (moved && source && !dragging) {
      source = fire(source, DragEvent, "dragstart", drag(first)) ? source : null;
      if (source) {
        dragging = true;
        fire(captor() ?? target, PointerEvent, "pointercancel", pointer(p, 0));
      }
    }
    if (dragging) {
      fire(source, DragEvent, "drag", drag(p));
      const now = under(p);
      if (now !== over) {
        if (over) fire(over, DragEvent, "dragleave", drag(p));
        fire(now, DragEvent, "dragenter", drag(p));
        over = now;
      }
      accepted = !fire(over, DragEvent, "dragover", drag(p)); // a drop target cancels dragover
      continue;
    }
    const at = captor() ?? under(p);
    fire(at, PointerEvent, "pointermove", pointer(p, 1));
    fire(at, MouseEvent, "mousemove", mouse(p, 1));
  }
  await until(up);

  if (dragging) {
    if (accepted) fire(over, DragEvent, "drop", drag(last));
    else if (over) fire(over, DragEvent, "dragleave", drag(last));
    fire(source, DragEvent, "dragend", drag(last));
    return { done: true, dragAndDrop: true, dropped: accepted };
  }
  const end = captor() ?? under(last);
  fire(end, PointerEvent, "pointerup", pointer(last, 0));
  fire(end, MouseEvent, "mouseup", mouse(last, 0));
  if (!moved && (end === target || target.contains(end))) fire(target, MouseEvent, "click", mouse(last, 0));
  return { done: true, dragAndDrop: false };
}
