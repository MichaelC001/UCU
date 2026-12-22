// What an agent does in a document. Actions take `ask` and have it checked at the moment they
// act, and again after every wait (action in collect.js): that the call was not cancelled and
// the element is still what was judged.
// These functions are injected: each is serialized on its
// own, so none may reference anything outside itself. The numbers of the elements live in
// the extension's isolated world of the document (collect.js). Each first checks that the
// page is still on the site the daemon approved, as the tab may have moved between that check
// and this script; for an embedded document, named by its id, expectOrigin is null.

/** What the element with this number is, as the user is asked about it (subject in collect.js). */
export function subjectOf(expectOrigin, number) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const el = globalThis.__ucu?.byId.get(number);
  if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
  return __ucu.subject(el);
}

/** The middle of an element scrolled into view, or of the page for 0, in CSS pixels of the viewport. */
export function pointOf(expectOrigin, number) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  let x = innerWidth / 2;
  let y = innerHeight / 2;
  if (number) {
    const el = globalThis.__ucu?.byId.get(number);
    if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
    el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
    // A link that wraps onto two lines is pressed in the larger of its parts, not between them.
    const rect = [...el.getClientRects()].reduce((a, b) => (b.width * b.height > a.width * a.height ? b : a), el.getBoundingClientRect());
    x = rect.left + rect.width / 2;
    y = rect.top + rect.height / 2;
  }
  return { x, y, viewportHeight: innerHeight };
}

/** Has the pointer come over the element, as the page's own script hears of it. */
export function hoverElement(expectOrigin, number) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const el = globalThis.__ucu?.byId.get(number);
  if (!el?.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
  el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  const rect = el.getBoundingClientRect();
  const point = { bubbles: true, cancelable: true, composed: true, view: window, clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2 };
  const pointer = { ...point, pointerId: 1, pointerType: "mouse", isPrimary: true };
  el.dispatchEvent(new PointerEvent("pointerover", pointer));
  el.dispatchEvent(new PointerEvent("pointerenter", { ...pointer, bubbles: false }));
  el.dispatchEvent(new MouseEvent("mouseover", point));
  el.dispatchEvent(new MouseEvent("mouseenter", { ...point, bubbles: false }));
  el.dispatchEvent(new PointerEvent("pointermove", pointer));
  el.dispatchEvent(new MouseEvent("mousemove", point));
  return { done: true };
}

/**
 * Clicks the element with this number. A link or a form that would open its page in a new
 * tab does not: the page's own handlers still get the click, and the address comes back
 * (opens) for the extension to open in the background. A form that posts is left to the
 * page, as its request cannot be made again from here.
 */
export async function clickElement(expectOrigin, number, ask) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const action = globalThis.__ucu?.action(number, ask) ?? { error: "stale_element", message: `element ${number} is gone; read the page again` };
  if (action.error) return action;
  const { el, still } = action;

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

  el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  __ucu.watch();
  const watchingDialogs = globalThis.__ucu?.beginDialogWatch?.(el) === true;
  const rect = [...el.getClientRects()].reduce((a, b) => (b.width * b.height > a.width * a.height ? b : a), el.getBoundingClientRect());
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
  const [address, start] = [location.href, performance.now()];
  el.dispatchEvent(new PointerEvent("pointerdown", pointer));
  el.dispatchEvent(new MouseEvent("mousedown", point));
  el.focus?.({ preventScroll: true });
  el.dispatchEvent(new PointerEvent("pointerup", pointer));
  el.dispatchEvent(new MouseEvent("mouseup", point));
  // A dialog the page opened over the press kept a cancellation from coming in.
  if (performance.now() - start > 100) {
    const { port1, port2 } = new MessageChannel();
    for (const end = performance.now() + 25; performance.now() < end; ) await new Promise((resolve) => ((port1.onmessage = resolve), port2.postMessage(0)));
  }
  const why = still("click");
  if (why?.error === "stopped") {
    if (watchingDialogs) await globalThis.__ucu?.endDialogWatch?.();
    return why;
  }
  if (location.href !== address) {
    if (watchingDialogs) await globalThis.__ucu?.endDialogWatch?.();
    return { done: true, opens: null }; // a page that goes on at the press has
  }
  if (why?.error === "changed") {
    if (watchingDialogs) await globalThis.__ucu?.endDialogWatch?.();
    return { error: "turned", message: `${why.message}: it was pressed, and not clicked` };
  }
  addEventListener("click", intercept);
  addEventListener("submit", intercept);
  try {
    el.click();
  } finally {
    removeEventListener("click", intercept);
    removeEventListener("submit", intercept);
  }
  return { done: true, opens, ...(watchingDialogs ? { watchingDialogs: true } : {}) };
}

/**
 * Replaces the text of a field, or picks a popup's option by its text, and reads it back a
 * moment later, when the page's own script has had its say: holds is what it holds then (not
 * told of a field that is or was a password's), was what it held before. same is whether that
 * is what was written, and nothing else decides it. submit presses Return after, only then:
 * submitted tells whether it did, unsent why it did not.
 */
export async function typeIntoElement(expectOrigin, number, text, submit, ask) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const action = globalThis.__ucu?.action(number, ask, submit) ?? { error: "stale_element", message: `element ${number} is gone; read the page again` };
  if (action.error) return action;
  const { el, still } = action;
  // Only text fields take text: a checkbox's or a button's value is not what it shows.
  const kind = el.tagName === "INPUT" ? el.type : "";
  if (kind === "checkbox" || kind === "radio") return { error: "not_editable", message: `element ${number} is a ${kind}; click it to switch it` };
  if (kind === "file") return { error: "not_editable", message: `element ${number} chooses a file, which needs the window's file panel` };
  if (["button", "submit", "reset", "image"].includes(kind)) return { error: "not_editable", message: `element ${number} does not take text` };
  if (el.matches(":disabled")) return { error: "disabled", message: `element ${number} is disabled; something else on the page may have to be done first` };
  const read = () => {
    if (el.tagName === "SELECT") return el.selectedOptions[0]?.text.trim() ?? "";
    return el.isContentEditable ? el.innerText : el.value;
  };
  const was = read();
  let hidden = ask.expect?.kind === "password" || __ucu.isSecret(el);
  const secret = () => { // once a password's, for good, and what is written with it
    hidden ||= __ucu.isSecret(el);
    if (hidden && text) __ucu.secrets.texts.add(text);
    return hidden;
  };
  // A hidden tab's timers run once a second; a message channel is not held back.
  const { port1, port2 } = new MessageChannel();
  const pause = async (ms, over = () => false) => {
    for (const end = performance.now() + ms; performance.now() < end && !over(); ) await new Promise((resolve) => ((port1.onmessage = resolve), port2.postMessage(0)));
  };

  __ucu.watch();
  el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  const start = performance.now();
  el.focus?.({ preventScroll: true });
  if (performance.now() - start > 100) await pause(25); // a dialog the page opened kept a cancellation out
  const unfit = still("write");
  if (unfit) return unfit;
  secret();

  // An editor that keeps its own text (ProseMirror, Lexical, CodeMirror) takes what is typed
  // from beforeinput and cancels it, which execCommand does not send (Chrome 154): the page then
  // showed the new text while the editor kept the old one. It gets the event first, and only
  // what it leaves to the browser is written by it.
  const rewrite = () => {
    getSelection().selectAllChildren(el);
    const before = new InputEvent("beforeinput", { inputType: text ? "insertText" : "deleteContentBackward", data: text || null, bubbles: true, cancelable: true, composed: true });
    if (el.dispatchEvent(before)) document.execCommand(text ? "insertText" : "delete", false, text);
  };
  let picked = text;
  let wanted = null; // the option of a popup
  if (el.tagName === "SELECT") {
    const same = (a, b) => a.replace(/\s+/g, " ").trim().toLowerCase() === b.replace(/\s+/g, " ").trim().toLowerCase();
    const options = [...el.options];
    // By what they show before by the values behind them, which an agent does not see.
    const fits = [(item) => item.text.trim() === text.trim(), (item) => same(item.text, text), (item) => item.value === text]
      .map((test) => options.filter(test)).find((found) => found.length > 0) ?? [];
    if (fits.length > 1) {
      return { error: "no_option", message: `the popup has ${fits.length} options that read ${JSON.stringify(text)}; their values tell them apart: ${fits.slice(0, 10).map((item) => JSON.stringify(item.value.slice(0, 60))).join(", ")}` };
    }
    const [option] = fits;
    if (!option) {
      const names = options.slice(0, 40).map((item) => JSON.stringify(item.text.trim().slice(0, 60))).join(", ");
      return { error: "no_option", message: `the popup has no option ${JSON.stringify(text)}. It has ${names}${options.length > 40 ? `, and ${options.length - 40} more` : ""}` };
    }
    picked = option.text.trim();
    wanted = { value: option.value, text: option.text };
    if (!option.selected) {
      option.selected = true;
      el.dispatchEvent(new Event("input", { bubbles: true }));
      el.dispatchEvent(new Event("change", { bubbles: true }));
    }
  } else if (el.tagName === "INPUT" || el.tagName === "TEXTAREA") {
    // Written through the native setter so the page's framework notices the change.
    const prototype = el.tagName === "INPUT" ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
    Object.getOwnPropertyDescriptor(prototype, "value").set.call(el, text);
    el.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertText", data: text }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  } else if (el.isContentEditable) {
    rewrite();
  } else {
    return { error: "not_editable", message: `element ${number} does not take text; if it opens a list, click it and then the option` };
  }

  secret();
  await pause(3);
  secret();
  if (!el.isConnected) return { done: true, kind, replaced: true, same: false, submitted: false };

  // Whether a field holds what was written, in its own way of writing it: a number with other
  // digits after the point or marks between its thousands, a date with other marks, a phone or
  // card number in groups, all letters in one case. Anything else is another text.
  const written = (shown, want) => {
    const plain = (value) => value.replace(/\r\n?/g, "\n").replaceAll("\u00a0", " ").trim();
    [shown, want] = [plain(shown), plain(want)];
    if (el.isContentEditable) [shown, want] = [shown, want].map((value) => value.replace(/\s+/g, " "));
    if (shown === want) return true;
    if (!want || !shown) return false;
    if (shown === want.toUpperCase() || shown === want.toLowerCase()) return true;
    const number = (value) => {
      const found = /^(-?)([$¥€£￥]?)\s?(\d+|\d{1,3}(?:[ ,]\d{3})+)(?:\.(\d+))?\s?([$¥€£￥元]?)$/.exec(value);
      return found && { mark: found[2] + found[5], is: `${found[1]}${found[3].replace(/[ ,]/g, "")}.${(found[4] ?? "").replace(/0+$/, "")}` };
    };
    const [a, b] = [number(shown), number(want)];
    if (a && b && a.is === b.is && (!b.mark || a.mark === b.mark)) return true;
    const date = (value) => (/^\d+([-/.])\d+\1\d+$/.test(value) ? value.split(/\D/).map(Number).join() : null);
    if (date(want) !== null && date(shown) === date(want)) return true;
    const digits = (value) => (/^\+?[\d\s()-]+$/.test(value) && value[0] !== "-" ? value.replace(/[\s()-]/g, "") : "");
    return digits(want).length >= 7 && digits(shown) === digits(want);
  };
  // An option by its value too, as several may read alike; a page may make its options anew, or
  // have the same ones stand for others.
  const holdsIt = () => {
    if (wanted) return [...el.selectedOptions].some((option) => option.value === wanted.value && option.text === wanted.text);
    return el.type === "password" ? read() === text : written(read(), picked);
  };
  if (el.isContentEditable || !holdsIt()) {
    await pause(22, () => !el.isConnected || holdsIt());
    secret();
    if (!el.isConnected) return { done: true, kind, replaced: true, same: false, submitted: false };
  }
  // An editor that keeps its own text, as CodeMirror does, takes input only once a pointer
  // went down in it: before, what was written went nowhere or before what it held. It is pressed
  // where it shows its own text, not on a link or a button in it, and written to again.
  if (el.isContentEditable && text && !holdsIt()) {
    const rect = el.getBoundingClientRect();
    const own = (hit) => hit && el.contains(hit) && !el.contains(hit.closest('a[href],button,input,select,textarea,[role="button"],[role="link"],[contenteditable="false"]'));
    const spot = [[0.5, 0.5], [0.95, 0.5], [0.95, 0.9], [0.5, 0.9], [0.05, 0.9], [0.95, 0.1]]
      .map(([fx, fy]) => [rect.left + rect.width * fx, rect.top + rect.height * fy])
      .find(([x, y]) => own(document.elementFromPoint(x, y)));
    if (spot) {
      const [x, y] = spot;
      const target = document.elementFromPoint(x, y);
      const point = { bubbles: true, cancelable: true, composed: true, view: window, button: 0, clientX: x, clientY: y };
      const pointer = { ...point, pointerId: 1, pointerType: "mouse", isPrimary: true };
      target.dispatchEvent(new PointerEvent("pointerdown", pointer));
      target.dispatchEvent(new MouseEvent("mousedown", point));
      el.focus({ preventScroll: true });
      target.dispatchEvent(new PointerEvent("pointerup", pointer));
      target.dispatchEvent(new MouseEvent("mouseup", point));
      target.dispatchEvent(new MouseEvent("click", point));
      await pause(25);
      rewrite();
      await pause(25);
    }
  }
  const result = () => ({ done: true, kind: secret() ? "password" : kind, same: holdsIt(), submitted: false, ...(hidden ? {} : { holds: read(), was }) });
  if (!submit || !holdsIt()) return result();
  const unsent = (why) => (why.error === "stopped" ? why : { ...result(), unsent: why.message });

  // Return, as the browser has it: the key, and unless the page takes that itself, the form's
  // first button, the one the user was told of.
  const key = { key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true, cancelable: true, composed: true };
  let why = still("send", holdsIt);
  if (why) return unsent(why);
  const watchingDialogs = globalThis.__ucu?.beginDialogWatch?.(el) === true;
  const dropWatch = async () => {
    if (watchingDialogs) await globalThis.__ucu?.endDialogWatch?.();
  };
  const pressed = performance.now();
  const proceed = el.dispatchEvent(new KeyboardEvent("keydown", key));
  el.dispatchEvent(new KeyboardEvent("keypress", key));
  el.dispatchEvent(new KeyboardEvent("keyup", key));
  if (performance.now() - pressed > 100) await pause(25);
  // Return in a text area starts a new line; it does not send the form.
  if (!proceed || !el.isConnected || !el.form || el.tagName === "TEXTAREA") {
    return { ...result(), submitted: true, ...(watchingDialogs ? { watchingDialogs: true } : {}) };
  }
  await pause(300, () => !__ucu.sender(el)?.matches(":disabled")); // some pages look at the field first
  why = still("send", holdsIt);
  if (why) {
    await dropWatch();
    return unsent(why);
  }
  const button = __ucu.sender(el);
  if (button?.matches(":disabled")) {
    await dropWatch();
    return { ...result(), unsent: `the button that sends the form, ${JSON.stringify(ask.expect?.submit || "Submit")}, is disabled` };
  }
  let wrong = null; // the field that keeps the browser from sending the form
  const refused = (event) => (wrong ??= event.target);
  addEventListener("invalid", refused, true);
  try {
    if (button) button.click();
    else el.form.requestSubmit();
  } finally {
    removeEventListener("invalid", refused, true);
  }
  if (wrong) {
    await dropWatch();
    return { ...result(), unsent: `the form asks for something first: ${JSON.stringify(wrong.validationMessage.slice(0, 200))}` };
  }
  return { ...result(), submitted: true, ...(watchingDialogs ? { watchingDialogs: true } : {}) };
}

/**
 * Scrolls the page by screens, or element `number`: the region that scrolls by itself it is
 * or is in. A page that does not scroll as a whole has its largest region scrolled instead.
 * Tells whether anything moved, which way there is more, and whether it reached the boundary
 * (so the extension can wait for lazy-loaded rows only at the boundary).
 */
export async function scrollPage(expectOrigin, direction, pages, number, settleMs = 0) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const across = direction === "left" || direction === "right";
  const room = (el) => (across ? el.scrollWidth - el.clientWidth : el.scrollHeight - el.clientHeight);
  const scrolls = (el) => {
    const style = getComputedStyle(el);
    return room(el) > 8 && /auto|scroll|overlay/.test(across ? style.overflowX : style.overflowY);
  };
  const page = document.scrollingElement ?? document.documentElement;
  let region = page;
  if (number) {
    const el = globalThis.__ucu?.byId.get(number);
    if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
    region = el;
    while (region && region !== page && !(scrolls(region) && region !== document.body)) region = region.assignedSlot ?? region.parentElement ?? region.getRootNode().host;
    region ??= page;
  } else if (room(page) <= innerHeight * 0.25) {
    let most = 0;
    for (const el of document.querySelectorAll("body *")) {
      const size = el.clientWidth * el.clientHeight;
      if (size > most && el.clientWidth >= 160 && el.clientHeight >= 160 && scrolls(el)) [region, most] = [el, size];
    }
  }
  if (region !== page) region.scrollIntoView({ block: "nearest", inline: "nearest", behavior: "instant" });
  const scope = region === page ? document : region;
  const ROW = 'tr,[role="row"],li,[role="listitem"],[role="option"]';
  const countRows = () => scope.querySelectorAll(ROW).length;
  const isBusy = (el) => {
    if (el.checkVisibility?.({ visibilityProperty: true }) === false) return false;
    if (el.getAttribute?.("aria-busy") === "true") return true;
    if (el.tagName === "PROGRESS") return !el.hasAttribute("value");
    if (el.getAttribute?.("role") === "progressbar") return !el.getAttribute("aria-valuenow");
    return false;
  };
  const looksLoading = () => {
    if (scope !== document && isBusy(scope)) return true;
    for (const el of scope.querySelectorAll('[aria-busy="true"],[role="progressbar"],progress')) {
      if (isBusy(el)) return true;
    }
    return false;
  };
  if (!globalThis.__ucuStill) {
    const still = { last: globalThis.__ucu?.seen?.last ?? 0 };
    new MutationObserver(() => (still.last = performance.now())).observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
    globalThis.__ucuStill = still;
  }
  const stillBefore = globalThis.__ucuStill.last;
  const before = across ? region.scrollLeft : region.scrollTop;
  const size = region === page ? (across ? innerWidth : innerHeight) : across ? region.clientWidth : region.clientHeight;
  const by = size * 0.85 * pages * (direction === "up" || direction === "left" ? -1 : 1);
  const scrollTarget = region === page ? document : region;
  let scrollFiredAt = 0;
  const onScroll = () => {
    if (!scrollFiredAt) scrollFiredAt = performance.now();
  };
  if (by && !document.hidden) scrollTarget.addEventListener("scroll", onScroll, { once: true });
  if (by) globalThis.__ucu?.watch?.();
  if (by) region.scrollBy({ [across ? "left" : "top"]: by, behavior: "instant" });
  // Chrome tells a page of its scrolling when it draws it, which it does not while the tab is
  // hidden: a list that loads more at its end would stay as it is.
  if (by && document.hidden) scrollTarget.dispatchEvent(new Event("scroll", { bubbles: region === page }));
  const moved = Math.abs((across ? region.scrollLeft : region.scrollTop) - before) > 1;
  const checkAtEnd = () => {
    const up = region.scrollTop > 1;
    const down = region.scrollTop + region.clientHeight < region.scrollHeight - 1;
    const left = Math.abs(region.scrollLeft) > 1;
    const right = Math.abs(region.scrollLeft) + region.clientWidth < region.scrollWidth - 1;
    const atEnd = (direction === "down" && !down) || (direction === "up" && !up) || (direction === "right" && !right) || (direction === "left" && !left);
    return { up, down, left, right, atEnd };
  };
  let pos = checkAtEnd();
  const state = (globalThis.__ucuScroll ??= {});
  let mutated = false;
  if (moved && !pos.atEnd && settleMs > 0) {
    // Wait briefly for virtualized lists to swap visible rows after scroll, returning early
    // once mutations quiet down for 25ms. Use setTimeout in visible tabs so Chrome's rendering
    // frame (which dispatches the native scroll event) is never starved; if that frame arrives
    // late, allow a short post-scroll grace window (capped at settleMs + 60ms) so the handler
    // finishes swapping rows.
    let tick;
    if (document.hidden) {
      const { port1, port2 } = new MessageChannel();
      tick = () => new Promise((resolve) => ((port1.onmessage = resolve), port2.postMessage(0)));
    } else {
      tick = () => new Promise((resolve) => setTimeout(resolve, 10));
    }
    const startAt = performance.now();
    const baseDeadline = startAt + settleMs;
    const hardDeadline = startAt + settleMs + (document.hidden ? 0 : 60);
    const seen = globalThis.__ucu?.seen;
    while (true) {
      const now = performance.now();
      const deadline = document.hidden
        ? baseDeadline
        : scrollFiredAt === 0
          ? hardDeadline
          : Math.min(hardDeadline, Math.max(baseDeadline, scrollFiredAt + 45));
      if (now >= deadline) break;
      await tick();
      const changedAt = seen && seen.last > 0 ? seen.last : globalThis.__ucuStill.last > stillBefore ? globalThis.__ucuStill.last : 0;
      if (changedAt > 0) {
        mutated = true;
        if (performance.now() - changedAt >= 25) break;
      }
    }
    pos = checkAtEnd();
  }
  if (by && !document.hidden) scrollTarget.removeEventListener("scroll", onScroll);
  const stillNow = globalThis.__ucuStill.last;
  if (!pos.atEnd) {
    state.confirmed = null;
    state.check = null;
    return { done: true, hidden: document.hidden, region: region !== page, moved, mutated, atEnd: false, up: pos.up, down: pos.down, left: pos.left, right: pos.right };
  }
  const extent = across ? region.scrollWidth : region.scrollHeight;
  const rows = countRows();
  const loading = looksLoading();
  const prev = state.confirmed;
  const recentEnd = Boolean(
    prev &&
      prev.region === region &&
      prev.direction === direction &&
      prev.extent === extent &&
      prev.rows === rows &&
      stillNow <= prev.stillAt &&
      !loading,
  );
  state.check = { region, isPage: region === page, across, direction, pages, extent, rows, stillStart: stillNow };
  return {
    done: true,
    hidden: document.hidden,
    region: region !== page,
    moved,
    mutated,
    atEnd: true,
    recentEnd,
    loading,
    stillLast: stillNow,
    up: pos.up,
    down: pos.down,
    left: pos.left,
    right: pos.right,
  };
}

/** Re-checks the region of the last scrollPage call for lazy-loaded growth or completion. */
export function checkScrollEnd(expectOrigin, advanceIfGrew, confirmEnd) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const state = globalThis.__ucuScroll;
  const s = state?.check;
  if (!s?.region?.isConnected) return { gone: true };
  const { region, isPage, across, direction, pages } = s;
  const scope = isPage ? document : region;
  const ROW = 'tr,[role="row"],li,[role="listitem"],[role="option"]';
  const rows = scope.querySelectorAll(ROW).length;
  const extent = across ? region.scrollWidth : region.scrollHeight;
  const isBusy = (el) => {
    if (el.checkVisibility?.({ visibilityProperty: true }) === false) return false;
    if (el.getAttribute?.("aria-busy") === "true") return true;
    if (el.tagName === "PROGRESS") return !el.hasAttribute("value");
    if (el.getAttribute?.("role") === "progressbar") return !el.getAttribute("aria-valuenow");
    return false;
  };
  let loading = scope !== document && isBusy(scope);
  if (!loading) {
    for (const el of scope.querySelectorAll('[aria-busy="true"],[role="progressbar"],progress')) {
      if (isBusy(el)) {
        loading = true;
        break;
      }
    }
  }
  const stillLast = globalThis.__ucuStill?.last ?? 0;
  const grew = extent > s.extent + 1 || rows > s.rows;
  let moved = false;
  if (grew && advanceIfGrew) {
    const before = across ? region.scrollLeft : region.scrollTop;
    const size = isPage ? (across ? innerWidth : innerHeight) : across ? region.clientWidth : region.clientHeight;
    const by = size * 0.85 * pages * (direction === "up" || direction === "left" ? -1 : 1);
    if (by) {
      region.scrollBy({ [across ? "left" : "top"]: by, behavior: "instant" });
      if (document.hidden) (isPage ? document : region).dispatchEvent(new Event("scroll", { bubbles: isPage }));
    }
    moved = Math.abs((across ? region.scrollLeft : region.scrollTop) - before) > 1;
  }
  if (confirmEnd) {
    state.confirmed = { region, direction, extent, rows, stillAt: stillLast };
  } else if (grew) {
    state.confirmed = null;
  }
  return {
    grew,
    moved,
    loading,
    stillLast,
    mutated: stillLast > s.stillStart,
    up: region.scrollTop > 1,
    down: region.scrollTop + region.clientHeight < region.scrollHeight - 1,
    left: Math.abs(region.scrollLeft) > 1,
    right: Math.abs(region.scrollLeft) + region.clientWidth < region.scrollWidth - 1,
  };
}

/** Completes the hidden-tab native <dialog> close observation after settle ends. */
export async function finishDialogWatch(expectOrigin) {
  if (expectOrigin && location.origin !== expectOrigin) return { dialogPending: false, dialogHandledInline: false };
  const dlg = await globalThis.__ucu?.endDialogWatch?.();
  return dlg?.pending ? { dialogPending: true, dialogHandledInline: dlg.handledInline === true } : { dialogPending: false, dialogHandledInline: false };
}

/** Waits for Chrome to paint two frames so deferred native dialog close events fire. */
export async function waitPaint(expectOrigin) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  if (document.hidden) return { painted: false };
  const painted = await new Promise((resolve) => {
    const timer = setTimeout(() => resolve(false), 500);
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        clearTimeout(timer);
        resolve(true);
      }),
    );
  });
  return { painted };
}

/**
 * What keeps a click from element `number`, looked at as a person would: { cover } names
 * what lies over it, { state } is "disabled" or "hidden"; both empty when it can be clicked.
 * Without a number it is about the point { x, y } of frame `index`, and what lies over that.
 *
 * A click made by script reaches an element whatever is over it, and pages are built so that
 * it looks covered when it is not: only what would stop a person counts. A cover is something
 * painted, placed over the page (positioned, or a modal dialog) and larger than the element
 * itself, over every spot of it that is tried. A label, a custom check box drawn over the real
 * one, a transparent layer and a badge on a corner are none.
 *
 * Real input goes to whatever is under its point, though: spot is the best place to press,
 * in parts of the element's width and height (or of 0 for a point), and other names what else
 * would get a press even there.
 */
export function coverOf(expectOrigin, number, index, at, iframesOnly = false) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const up = (node) => node.assignedSlot ?? node.parentNode ?? node.host ?? null;
  const holds = (outer, node) => {
    for (; node; node = up(node)) if (node === outer) return true;
    return false;
  };
  const deepest = (x, y) => {
    let hit = document.elementFromPoint(x, y);
    for (let inner; hit?.shadowRoot && (inner = hit.shadowRoot.elementFromPoint(x, y)) && inner !== hit; ) hit = inner;
    return hit;
  };
  let el;
  if (number) {
    el = globalThis.__ucu?.byId.get(number);
    if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
  } else {
    const frameIn = (root) => {
      for (const child of root.querySelectorAll("*")) {
        if (child.matches("iframe,frame")) {
          if (index >= 0 && child.contentWindow === window[index]) return child;
          // Chrome 154 omits shadow frames from window.frames. A same-origin
          // frame can still be identified by the slot in its isolated world.
          if (index < 0 && at.slot) {
            try {
              if (child.contentWindow?.__ucu?.slot === at.slot) return child;
            } catch { /* A cross-origin frame cannot be identified this way. */ }
          }
        }
        if (child.shadowRoot) {
          const nested = frameIn(child.shadowRoot);
          if (nested) return nested;
        }
      }
    };
    el = frameIn(document);
    if (!el) return { error: "stale_element", message: "cannot locate the embedded page; read the page again" };
  }
  const labels = [...(el.labels ?? [])];
  if (number && !iframesOnly) {
    if (el.matches(":disabled") || el.getAttribute("aria-disabled") === "true") return { done: true, state: "disabled" };
    const seen = (one) => one.checkVisibility({ visibilityProperty: true }) && one.getBoundingClientRect().width > 0;
    if (!seen(el) && !labels.some(seen) && ![...el.querySelectorAll("*")].slice(0, 50).some(seen)) return { done: true, state: "hidden" };
    el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  } else if (number) {
    el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  }
  const rect = el.getBoundingClientRect();
  let spots;
  let edges = [];
  let point = null;
  if (number) {
    const spot = (fx, fy) => [rect.left + rect.width * fx, rect.top + rect.height * fy];
    const at = ([fx, fy]) => Object.assign(spot(fx, fy), { part: { x: fx, y: fy } });
    spots = iframesOnly ? [at([0.5, 0.5])] : [[0.5, 0.5], [0.2, 0.3], [0.8, 0.3], [0.2, 0.7], [0.8, 0.7]].map(at);
    // A link that wraps onto two lines is pressed in the middle of the larger of its parts.
    const parts = [...el.getClientRects()];
    if (parts.length > 1 && !iframesOnly && rect.width && rect.height) {
      const big = parts.reduce((a, b) => (b.width * b.height > a.width * a.height ? b : a));
      spots.unshift(at([(big.left + big.width / 2 - rect.left) / rect.width, (big.top + big.height / 2 - rect.top) / rect.height]));
    }
    edges = iframesOnly ? [] : [[0.5, 0.1], [0.5, 0.9], [0.05, 0.5], [0.95, 0.5], [0.05, 0.1], [0.95, 0.1], [0.05, 0.9], [0.95, 0.9]].map(at);
  } else {
    const style = getComputedStyle(el);
    const scaleX = rect.width / (el.offsetWidth || rect.width);
    const scaleY = rect.height / (el.offsetHeight || rect.height);
    if (!scaleX || !scaleY) return { error: "hidden", message: "the embedded page is hidden" };
    point = {
      scaleX: (at.scaleX ?? 1) * scaleX,
      scaleY: (at.scaleY ?? 1) * scaleY,
      x: rect.left + (el.clientLeft + parseFloat(style.paddingLeft) + at.x) * scaleX,
      y: rect.top + (el.clientTop + parseFloat(style.paddingTop) + at.y) * scaleY,
    };
    spots = [[point.x, point.y]];
  }

  const coverAt = ([x, y]) => {
    const hit = deepest(x, y);
    if (!hit) return null;
    // Any other embedded frame that intercepts pointer events takes real input, even when
    // transparent, statically positioned, or no larger than the target element.
    if ((hit.tagName === "IFRAME" || hit.tagName === "FRAME") && hit !== el) return hit;
    if (iframesOnly) return null;
    if (holds(el, hit) || holds(hit, el) || labels.some((label) => holds(label, hit))) return null;
    const chain = []; // from what is hit up to the outermost element that does not hold el
    for (let node = hit; node && !holds(node, el); node = up(node)) if (node.nodeType === Node.ELEMENT_NODE) chain.push(node);
    const layer = chain.at(-1);
    if (chain.some((node) => node.matches(":modal"))) return hit;
    if (!chain.some((node) => getComputedStyle(node).position !== "static")) return null;
    let opacity = 1;
    let painted = false;
    for (const node of chain) {
      const style = getComputedStyle(node);
      opacity *= Number(style.opacity);
      const alpha = /^rgba\(.*, ([\d.]+)\)$/.exec(style.backgroundColor)?.[1] ?? (style.backgroundColor === "transparent" ? 0 : 1);
      painted ||= Number(alpha) > 0.03 || style.backgroundImage !== "none" || style.backdropFilter !== "none" ||
        ["IMG", "CANVAS", "VIDEO", "IFRAME", "SVG"].includes(node.tagName.toUpperCase());
    }
    painted ||= /\S/.test(hit.innerText ?? "");
    if (!painted || opacity < 0.05) return null;
    const over = layer.getBoundingClientRect();
    if (over.width <= rect.width + 24 && over.height <= rect.height + 24) return null;
    return hit;
  };
  // What a press at a spot would go to: 0 when it is the element's own, 1 for the page around
  // it, 2 for a control inside it, as a card's "Delete", 3 for another that does something.
  const strays = ([x, y]) => {
    const hit = deepest(x, y);
    if (hit && holds(el, hit)) {
      const inner = hit.closest("a[href],button,input,select,textarea,summary,[role=button],[role=link],[role=menuitem],[role=checkbox],[role=switch]");
      return inner && inner !== el && holds(el, inner) ? 2 : 0;
    }
    if (hit && labels.some((label) => holds(label, hit))) return 0;
    const own = hit?.closest("a[href],button,input,select,textarea,summary,[role=button],[role=link],[role=menuitem],[onclick],[tabindex]");
    return own && !holds(own, el) ? 3 : 1;
  };
  let cover = null;
  let best = null;
  for (const spot of spots) {
    const found = coverAt(spot);
    if (found) {
      cover ??= found;
      continue;
    }
    const stray = strays(spot);
    if (!best || stray < best.stray) best = { stray, spot };
    if (stray === 0) break;
  }
  if (best?.stray === 2) {
    best.spot = edges.find((spot) => !coverAt(spot) && strays(spot) === 0) ?? (!coverAt(spots[0]) ? spots[0] : best.spot);
  }
  if (best) {
    if (iframesOnly) return { done: true, spot: best.spot.part, ...(point ?? {}) };
    const inner = best.stray === 2 && strays(best.spot) === 2;
    const hit = best.stray === 3 ? deepest(...best.spot) : null;
    const other = hit && `another element ${JSON.stringify((hit.innerText || hit.getAttribute("aria-label") || hit.tagName.toLowerCase()).replace(/\s+/g, " ").trim().slice(0, 80))}`;
    return { done: true, spot: best.spot.part, other, inner, ...(point ?? {}) };
  }

  const clean = (text) => (text ?? "").replace(/\s+/g, " ").trim().slice(0, 80);
  let named = cover;
  for (let node = cover; node && !holds(node, el); node = up(node)) {
    if (node.nodeType === Node.ELEMENT_NODE && (node.matches('dialog,[role="dialog"],[role="alertdialog"],[aria-modal="true"]') || (named === cover && node.getAttribute("aria-label")))) named = node;
  }
  if (named === cover) named = cover.querySelector('dialog[open],[role="dialog"],[role="alertdialog"],[aria-modal="true"]') ?? named;
  const heading = named.querySelector?.("h1,h2,h3,h4,[role=heading]")?.innerText;
  const dialog = named.matches('dialog,[role="dialog"],[role="alertdialog"],[aria-modal="true"]');
  const name = clean(named.getAttribute("aria-label") || heading || named.innerText || cover.innerText);
  // A dialog, an embedded page or a layer with controls of its own waits for someone to close
  // it; a loading veil or a toast goes away by itself.
  let layer = cover;
  for (let node = cover; node && !holds(node, el); node = up(node)) if (node.nodeType === Node.ELEMENT_NODE) layer = node;
  const lasting = dialog || cover.tagName === "IFRAME" || cover.tagName === "FRAME" ||
    !!layer.querySelector?.("a[href],button,input,select,textarea,[role=button],[role=link]");
  return { done: true, cover: `${dialog ? "the dialog" : cover.tagName === "IFRAME" ? "an embedded page" : "another element"}${name ? ` ${JSON.stringify(name)}` : ` <${cover.tagName.toLowerCase()}>`}`, lasting, ...(point ?? {}) };
}

/**
 * Of elements that fit a name, those nobody could use now, without scrolling: disabled,
 * not shown, or, where the viewport shows them, under something else at their middle.
 */
export function unusableOf(expectOrigin, numbers) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const up = (node) => node.assignedSlot ?? node.parentNode ?? node.host ?? null;
  const holds = (outer, node) => {
    for (; node; node = up(node)) if (node === outer) return true;
    return false;
  };
  const modal = [...document.querySelectorAll("dialog[open]")].find((d) => d.matches(":modal"));
  const unusable = [];
  for (const number of numbers) {
    const el = globalThis.__ucu?.byId.get(number);
    if (!el?.isConnected) continue;
    if (modal && !holds(modal, el)) {
      unusable.push(number);
      continue;
    }
    const rect = el.getBoundingClientRect();
    if (el.matches(":disabled") || el.closest('[aria-disabled="true"]') || !el.checkVisibility({ visibilityProperty: true, opacityProperty: true }) || !rect.width || !rect.height) {
      unusable.push(number);
      continue;
    }
    const [x, y] = [rect.left + rect.width / 2, rect.top + rect.height / 2];
    if (x < 0 || y < 0 || x >= innerWidth || y >= innerHeight) continue;
    let hit = document.elementFromPoint(x, y);
    for (let inner; hit?.shadowRoot && (inner = hit.shadowRoot.elementFromPoint(x, y)) && inner !== hit; ) hit = inner;
    if (hit && !holds(el, hit) && !holds(hit, el) && ![...(el.labels ?? [])].some((label) => holds(label, hit))) unusable.push(number);
  }
  const title = modal && (modal.getAttribute("aria-label") || modal.querySelector("h1,h2,h3,h4,[role=heading]")?.innerText || "").replace(/\s+/g, " ").trim().slice(0, 80);
  return { unusable, modal: modal ? `the dialog${title ? ` ${JSON.stringify(title)}` : ""}` : "" };
}

/**
 * Where a press goes, in CSS pixels of the viewport: the place `part` (of its width and
 * height) of element `from`, scrolled into view, and the middle of element `to` or, without
 * one, the same place, moved by dx, dy.
 */
export function spotsOf(expectOrigin, from, to, dx, dy, part, ask, dropCheck) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const dropSel = 'a[href],button,input:not([type="hidden"]),textarea,select,summary,[contenteditable=""],[contenteditable="true"],[role="button"],[role="link"],[role="menuitem"],[role="option"],[role="tab"],[role="checkbox"],[role="radio"],[role="switch"]';
  const inspectDrop = (x, y, skipEl, assignId) => {
    const list = document.elementsFromPoint ? document.elementsFromPoint(x, y) : [document.elementFromPoint(x, y)];
    let hit = list.find((n) => n && n.nodeType === Node.ELEMENT_NODE && (!skipEl || !skipEl.contains(n))) ?? null;
    for (let inner; hit?.shadowRoot && (inner = hit.shadowRoot.elementFromPoint(x, y)) && inner !== hit; ) hit = inner;
    if (!hit || hit.nodeType !== Node.ELEMENT_NODE) return null;
    let target = hit.closest?.(dropSel) ?? hit;
    let sub = __ucu.subject(target);
    if (!sub.name && target === hit) {
      for (let p = hit.parentElement; p && p.tagName !== "BODY" && p.tagName !== "HTML"; p = p.parentElement) {
        if (p.getAttribute?.("aria-label") || p.getAttribute?.("aria-labelledby") || p.getAttribute?.("title")) {
          target = p;
          sub = __ucu.subject(p);
          break;
        }
      }
    }
    const dropIds = (__ucu.dropIds ??= new WeakMap());
    let dropId = dropIds.get(target) ?? 0;
    if (!dropId && assignId) {
      dropId = (__ucu.nextDropId = (__ucu.nextDropId ?? 0) + 1);
      dropIds.set(target, dropId);
    }
    return { ...sub, dropId };
  };
  if (dropCheck) {
    if (!globalThis.__ucu) return { error: "stale_element", message: "page state is gone; read the page again" };
    if (to) {
      if (ask?.expectTo) {
        const destCheck = __ucu.action(to, { call: "", expect: ask.expectTo });
        if (destCheck.error) return destCheck;
      }
      const endEl = __ucu.byId.get(to);
      if (!endEl?.isConnected) return { error: "stale_element", message: `element ${to} is gone; read the page again` };
      if (dropCheck.toMid) {
        const rect = endEl.getBoundingClientRect();
        if (Math.hypot(rect.left + rect.width / 2 - dropCheck.toMid.x, rect.top + rect.height / 2 - dropCheck.toMid.y) > 2) {
          return { error: "changed", message: `element ${to}, where the drag was to end, has moved or is gone` };
        }
      }
    }
    const dragEl = from ? __ucu.byId.get(from) : null;
    const skipEl = dragEl && (!dropCheck.expectDropId || __ucu.dropIds?.get(dragEl) !== dropCheck.expectDropId) ? dragEl : null;
    const drop = inspectDrop(dropCheck.x, dropCheck.y, skipEl, false);
    return { drop, width: innerWidth, height: innerHeight };
  }
  const first = globalThis.__ucu?.action(from, ask) ?? { error: "stale_element", message: `element ${from} is gone; read the page again` };
  if (first.error) return first;
  const place = (el, { x, y }) => {
    const rect = el.getBoundingClientRect();
    return { x: rect.left + rect.width * x, y: rect.top + rect.height * y };
  };
  first.el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  const start = place(first.el, part);
  let end = null;
  if (to) {
    const destCheck = ask?.expectTo ? __ucu.action(to, { call: "", expect: ask.expectTo }) : null;
    if (destCheck?.error) return destCheck;
    end = destCheck ? destCheck.el : __ucu.byId.get(to);
    if (!end?.isConnected) return { error: "stale_element", message: `element ${to} is gone; read the page again` };
  }
  const b = end ? place(end, { x: 0.5, y: 0.5 }) : start;
  const clamp = (v, max) => (max > 0 ? Math.min(Math.max(v, 0), max - 1) : 0);
  const dest = { x: clamp(b.x + dx, innerWidth), y: clamp(b.y + dy, innerHeight) };
  let drop = null;
  if (to || dx || dy) {
    drop = inspectDrop(dest.x, dest.y, null, true);
  }
  return { from: start, to: dest, ...(end ? { toMid: b } : {}), drop, width: innerWidth, height: innerHeight };
}

/**
 * Presses element `number` along a path of viewport points ({x, y, at}: seconds after the
 * press) and lets go `up` seconds after it, with the events a mouse makes: pointer and
 * mouse events at the element under each point (or the one that captured the pointer), and,
 * when what is pressed is draggable, a drag and drop as Chrome starts one once the pointer
 * has moved a few pixels. A press that does not move ends with a click. These events are
 * not trusted: a page that checks for that ignores them. A call cancelled meanwhile lets go
 * without a click or a drop. end is { to, x, y }, the element the path was laid to and its
 * middle then: with that elsewhere by now nothing is pressed.
 */
export async function pressAlong(expectOrigin, number, path, up, end, ask) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const begun = globalThis.__ucu?.action(number, ask) ?? { error: "stale_element", message: `element ${number} is gone; read the page again` };
  if (begun.error) return begun;
  const { el, still } = begun;
  const dropAt = (p, skipDragged) => {
    const skipEl = skipDragged && el && (!end?.drop?.dropId || __ucu.dropIds?.get(el) !== end.drop.dropId) ? el : null;
    const list = document.elementsFromPoint ? document.elementsFromPoint(p.x, p.y) : [document.elementFromPoint(p.x, p.y)];
    let hit = list.find((n) => n && n.nodeType === Node.ELEMENT_NODE && (!skipEl || !skipEl.contains(n))) ?? null;
    for (let inner; hit?.shadowRoot && (inner = hit.shadowRoot.elementFromPoint(p.x, p.y)) && inner !== hit; ) hit = inner;
    if (!hit || hit.nodeType !== Node.ELEMENT_NODE) return null;
    const dropSel = 'a[href],button,input:not([type="hidden"]),textarea,select,summary,[contenteditable=""],[contenteditable="true"],[role="button"],[role="link"],[role="menuitem"],[role="option"],[role="tab"],[role="checkbox"],[role="radio"],[role="switch"]';
    let target = hit.closest?.(dropSel) ?? hit;
    let sub = __ucu.subject(target);
    if (!sub.name && target === hit) {
      for (let node = hit.parentElement; node && node.tagName !== "BODY" && node.tagName !== "HTML"; node = node.parentElement) {
        if (node.getAttribute?.("aria-label") || node.getAttribute?.("aria-labelledby") || node.getAttribute?.("title")) {
          target = node;
          sub = __ucu.subject(node);
          break;
        }
      }
    }
    const dropId = __ucu.dropIds?.get(target) ?? 0;
    return { el: target, sub: { ...sub, dropId } };
  };
  let initialDropEl = null;
  const checkDrop = (beforeRelease = false) => {
    if (end?.to) {
      if (end.expect) {
        const destCheck = __ucu.action(end.to, { call: "", expect: end.expect });
        if (destCheck.error) return destCheck;
      }
      const rect = __ucu.byId.get(end.to)?.getBoundingClientRect();
      if (!rect || Math.hypot(rect.left + rect.width / 2 - end.x, rect.top + rect.height / 2 - end.y) > 2) {
        return { error: "changed", message: `element ${end.to}, where the drag was to end, has moved or is gone` };
      }
    }
    if (end?.drop && path.length > 0) {
      const now = dropAt(path.at(-1), beforeRelease);
      if (!now) {
        return { error: "changed", message: "what the drag would drop onto has changed" };
      }
      if (initialDropEl && now.el !== initialDropEl) {
        return { error: "changed", message: "what the drag would drop onto has changed" };
      }
      if (end.drop.dropId && now.sub.dropId !== end.drop.dropId) {
        return { error: "changed", message: "what the drag would drop onto has changed" };
      }
      for (const field of ["name", "kind", "url", "to", "about", "submit", "submitTo"]) {
        if (end.drop[field] !== undefined && now.sub[field] !== end.drop[field]) {
          return { error: "changed", message: "what the drag would drop onto has changed" };
        }
      }
      if (!initialDropEl) initialDropEl = now.el;
    }
    return null;
  };
  const badEnd = checkDrop();
  if (badEnd) return badEnd;
  __ucu.watch();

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

  const cancelled = () => still("release")?.error === "stopped";
  const letGo = () => {
    if (dragging) {
      if (over) fire(over, DragEvent, "dragleave", drag(last));
      fire(source, DragEvent, "dragend", drag(last));
    }
    fire(captor() ?? target, PointerEvent, "pointercancel", pointer(last, 0));
    fire(document, MouseEvent, "mouseup", mouse(first, 0)); // not on the element, which would take it for a tap
    return { error: "stopped", message: "the call was cancelled, and the press let go without a click" };
  };
  for (const p of path.slice(1)) {
    await until(p.at);
    if (cancelled()) return letGo();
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
  await yieldOnce(); // a cancellation that came in under a dialog
  if (cancelled()) return letGo();

  if (dragging) {
    if (accepted) {
      const dropErr = checkDrop(true);
      if (dropErr) {
        if (over) fire(over, DragEvent, "dragleave", drag(last));
        fire(source, DragEvent, "dragend", drag(last));
        return { error: "drag_changed", message: `${dropErr.message}; the drag had already started and was cancelled before release — check the page before retrying` };
      }
      fire(over, DragEvent, "drop", drag(last));
    } else if (over) fire(over, DragEvent, "dragleave", drag(last));
    fire(source, DragEvent, "dragend", drag(last));
    await yieldOnce(); // what the page does with it shows
    return { done: true, dragAndDrop: true, dropped: accepted, changed: __ucu.seen.last > 0 };
  }
  if (end && (moved || end.to || end.drop)) {
    const dropErr = checkDrop(true);
    if (dropErr) {
      fire(captor() ?? target, PointerEvent, "pointercancel", pointer(last, 0));
      fire(document, MouseEvent, "mouseup", mouse(first, 0));
      return { error: "drag_changed", message: `${dropErr.message}; the drag had already started and was cancelled before release — check the page before retrying` };
    }
  }
  const at = captor() ?? under(last);
  fire(at, PointerEvent, "pointerup", pointer(last, 0));
  fire(at, MouseEvent, "mouseup", mouse(last, 0));
  if (!moved && (at === target || target.contains(at))) {
    const why = still(up < 0.3 ? "click" : "release");
    if (why?.error === "changed") return { error: "turned", message: `${why.message}: it was pressed, and not clicked` };
    fire(target, MouseEvent, "click", mouse(last, 0));
  }
  return { done: true, dragAndDrop: false };
}

/**
 * Gives element `number` the keyboard, for keys from outside the page (browser_key): the browser
 * scrolls the region the focus is in on Page Down and the arrows, and a page takes its shortcuts
 * where the focus is. An element that takes no focus takes it for as long as it keeps it.
 */
export function focusElement(expectOrigin, number) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const el = globalThis.__ucu?.byId.get(number);
  if (!el || !el.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
  el.focus({ preventScroll: true });
  if (document.activeElement !== el && !el.hasAttribute("tabindex")) {
    el.setAttribute("tabindex", "-1");
    el.addEventListener("blur", () => el.removeAttribute("tabindex"), { once: true });
    el.focus({ preventScroll: true });
  }
  return { focused: document.activeElement === el };
}
