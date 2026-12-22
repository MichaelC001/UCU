// What is in a document, for the listing an agent reads (listing.js) and for its programs.
// These functions are injected: each is serialized on its own and may reference nothing
// outside itself. They run in the extension's isolated world of one document, which keeps
// the numbers of its elements (globalThis.__ucu); the page cannot see or change them.
//
// A number is given once in a tab (numbers.js): collectPage and collectRows are told the first
// that is free, and return the one after the last they used (next).

/** Where this document stands: its index among its parent's frames, and its slot if it has one. */
export function probeFrame() {
  let index = -1;
  for (let i = 0; parent !== window && i < parent.length; i++) if (parent[i] === window) index = i;
  return { index, slot: globalThis.__ucu?.slot ?? null };
}

/**
 * The document's items in reading order:
 *   { text, bottom }                             a passage, "## " before a heading
 *   { id, role, name, value, ... , bottom }      an element an agent can act on
 *   { frame, left, top, bottom }                 where an embedded document goes
 * With detail (for programs) tables come too, and elements say where they are and in which row.
 *
 * The store this leaves in the document is also the one place where an action is let go on or
 * not (action), against what the daemon judged of its element (subject, whose name is the one
 * listed). watch notes what the page does after an action.
 */
export function collectPage(expectOrigin, slot, first, detail) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const INTERACTIVE =
    'a[href],button,input:not([type="hidden"]),textarea,select,summary,[contenteditable=""],[contenteditable="true"],' +
    '[role="button"],[role="link"],[role="textbox"],[role="searchbox"],[role="combobox"],[role="checkbox"],' +
    '[role="radio"],[role="switch"],[role="tab"],[role="menuitem"],[role="option"],[role="menuitemcheckbox"],[role="menuitemradio"],' +
    '[role="treeitem"],[role="slider"],[role="spinbutton"]';
  // What a page made clickable on its own: a card with a click handler or a hand pointer. Only
  // where it is small and holds no control of its own, or every block of a page would count.
  const MADE = '[onclick],[aria-haspopup]:not([aria-haspopup="false"]),[tabindex]:not([tabindex^="-"])';
  const DIALOG = 'dialog[open],[role="dialog"],[role="alertdialog"],[popover]:popover-open';
  const ROW = 'tr,[role="row"],li,[role="listitem"]';
  const SKIPPED = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "SVG", "CANVAS", "VIDEO", "AUDIO"]);
  const ROLES = { link: "link", tab: "tab", menuitem: "menuitem", option: "option", checkbox: "checkbox", radio: "radio", switch: "switch", textbox: "textfield", searchbox: "textfield", combobox: "popup" };

  const store = (globalThis.__ucu ??= { slot, ids: new WeakMap(), byId: new Map(), next: first });
  store.next = Math.max(store.next, first);
  if (!globalThis.__ucuStill) {
    const still = { last: store.seen?.last ?? 0 };
    new MutationObserver(() => (still.last = performance.now())).observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
    globalThis.__ucuStill = still;
  }
  // Per-action observer for native <dialog> closes while the tab is hidden: Chrome holds back
  // the dialog's close event until the tab draws a frame. Nothing is synthesized or suppressed
  // here; observation spans the post-action settle window and is torn down right after.
  store.endDialogWatch = async () => {
    const w = store.dlgWatch;
    store.dlgWatch = null;
    if (!w) return { pending: false, handledInline: false };
    return w();
  };
  store.beginDialogWatch = (el) => {
    if (store.dlgWatch) {
      const stale = store.dlgWatch;
      store.dlgWatch = null;
      stale().catch(() => {});
    }
    if (!document.hidden) return false;
    const openBefore = new Set();
    const roots = new Set([document]);
    const elRoot = el?.getRootNode?.();
    if (elRoot instanceof ShadowRoot) roots.add(elRoot);
    const scan = (scope) => {
      for (const node of scope.querySelectorAll("*")) {
        if (node instanceof HTMLDialogElement && node.open) {
          openBefore.add(node);
          const r = node.getRootNode();
          if (r instanceof ShadowRoot) roots.add(r);
        }
        if (node.shadowRoot) {
          roots.add(node.shadowRoot);
          scan(node.shadowRoot);
        }
      }
    };
    scan(document);
    const closed = new Set();
    const nativeClosed = new Set();
    const onToggle = (e) => {
      if (e.isTrusted && e.newState === "closed" && e.target instanceof HTMLDialogElement) closed.add(e.target);
    };
    const onClose = (e) => {
      if (e.isTrusted && e.target instanceof HTMLDialogElement) nativeClosed.add(e.target);
    };
    // Only content additions/removals or text changes outside the dialog count as handled inline;
    // plain attribute/style tweaks (like backdrop classes or button state) do not.
    const contentNodes = [];
    const observers = [];
    for (const root of roots) {
      root.addEventListener("toggle", onToggle, true);
      root.addEventListener("close", onClose, true);
      const obs = new MutationObserver((records) => {
        for (const rec of records) {
          if (rec.type === "childList" && (rec.addedNodes.length > 0 || rec.removedNodes.length > 0)) {
            contentNodes.push(rec.target);
          } else if (rec.type === "characterData") {
            contentNodes.push(rec.target.parentNode ?? rec.target);
          }
        }
      });
      obs.observe(root, { subtree: true, childList: true, characterData: true });
      observers.push(obs);
    }
    store.dlgWatch = async () => {
      // Let queued dialog toggle tasks (including open-then-close in one handler) land before cleanup.
      const { port1, port2 } = new MessageChannel();
      for (let i = 0; i < 2; i++) await new Promise((resolve) => ((port1.onmessage = resolve), port2.postMessage(0)));
      for (const root of roots) {
        root.removeEventListener("toggle", onToggle, true);
        root.removeEventListener("close", onClose, true);
      }
      for (const obs of observers) obs.disconnect();
      for (const d of openBefore) if (!d.open) closed.add(d);
      const pending = [...closed].filter((d) => !nativeClosed.has(d));
      if (pending.length === 0) return { pending: false, handledInline: false };
      const insideAny = (node) => pending.some((d) => d === node || d.contains(node));
      const handledInline = contentNodes.some((node) => node && !insideAny(node));
      return { pending: true, handledInline };
    };
    return true;
  };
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
  const labelledBy = (el) =>
    clean((el.getAttribute("aria-labelledby") ?? "").split(/\s+/).map((id) => (id && el.getRootNode().getElementById?.(id)?.innerText) || "").join(" "));
  const nameOf = (el) =>
    clean(
      el.getAttribute("aria-label") ||
        labelledBy(el) ||
        el.innerText ||
        el.getAttribute("title") ||
        el.querySelector?.("img[alt]")?.getAttribute("alt") ||
        "",
    ).slice(0, 300);
  // A label around its field names it by its own words, not by the options in it.
  const labelOf = (el) => {
    const label = el.labels?.[0];
    if (!label?.contains(el)) return label?.innerText;
    const words = document.createTreeWalker(label, NodeFilter.SHOW_TEXT, (node) =>
      node.parentElement.closest("select,textarea,button,script,style") ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT);
    let text = "";
    while (words.nextNode()) text += ` ${words.currentNode.nodeValue}`;
    return clean(text);
  };
  const fieldName = (el) =>
    clean(el.getAttribute("aria-label") || labelledBy(el) || labelOf(el) || el.placeholder || el.title || el.name || "").slice(0, 300);

  // What a password field holds is never sent: not either once the page shows it plainly, in
  // the same field or in another, nor what was written there where the page repeats it.
  store.secrets ??= { fields: new WeakSet(), texts: new Set() };
  store.isSecret = (el) => {
    if (el.type === "password") {
      store.secrets.fields.add(el);
      if (el.value) store.secrets.texts.add(el.value);
    }
    return store.secrets.fields.has(el) || (el.tagName === "INPUT" && store.secrets.texts.has(el.value));
  };
  store.hush = (text) => {
    for (const secret of store.secrets.texts) if (text === secret || secret.length >= 4) text = text.replaceAll(secret, "••••");
    return text;
  };

  const describe = (el) => {
    const tag = el.tagName;
    const role = el.getAttribute("role");
    if (tag === "INPUT") {
      const type = el.type;
      if (type === "checkbox" || type === "radio") return { role: type, name: fieldName(el), on: el.checked };
      if (["submit", "button", "reset", "image"].includes(type)) {
        return { role: "button", name: clean(el.getAttribute("aria-label") || labelledBy(el) || el.value || el.alt) || fieldName(el) };
      }
      if (store.isSecret(el)) return { role: "securefield", name: fieldName(el) };
      return { role: "textfield", name: fieldName(el), value: el.value };
    }
    if (tag === "TEXTAREA") return { role: "textarea", name: fieldName(el), value: el.value };
    if (tag === "SELECT") return { role: "popup", name: fieldName(el), value: [...el.selectedOptions].map((option) => option.text.trim()).join(", "), choice: true };
    if (el.isContentEditable) {
      return { role: "textarea", name: clean(el.getAttribute("aria-label") || labelledBy(el) || el.getAttribute("title")).slice(0, 300), value: el.innerText, rich: true };
    }
    if (role === "checkbox" || role === "radio" || role === "switch") return { role, name: nameOf(el), on: el.getAttribute("aria-checked") === "true" };
    if (role === "menuitemcheckbox" || role === "menuitemradio") return { role: role.slice(8), name: nameOf(el), on: el.getAttribute("aria-checked") === "true" };
    if (tag === "A") return { role: ROLES[role] ?? "link", name: nameOf(el) };
    return { role: ROLES[role] ?? "button", name: nameOf(el) };
  };

  // The button Return in a field presses: the first of its form. Found this way, as a field
  // called "elements" hides the form's own list.
  store.formOf = (el) => el.form ?? (el.isContentEditable ? null : el.closest?.("form")) ?? null;
  store.sender = (el) => {
    const form = store.formOf(el);
    return (form && [...el.getRootNode().querySelectorAll('button,input[type="submit"],input[type="image"]')].find((one) => one.form === form && one.type !== "button" && one.type !== "reset")) || null;
  };
  // Where a link leads, or a button has its form sent.
  const leadsTo = (el) => {
    if (!el) return "";
    if (el.tagName === "A" || el.tagName === "AREA") return String(el.href).slice(0, 2000);
    const sends = el.form && (el.tagName === "BUTTON" ? el.type === "submit" : el.tagName === "INPUT" && /^(submit|image)$/.test(el.type));
    if (!sends) return "";
    const own = el.name ? `${el.name}=${el.value}` : "";
    return [el.getAttribute("formmethod") ?? el.form.getAttribute("method"), el.getAttribute("formaction") ?? el.form.getAttribute("action"), own].filter(Boolean).join(" ").slice(0, 2000);
  };
  // What the element is part of, as the row a "Delete" stands in, without what ticks there.
  const partOf = (el) => {
    const whole = el.closest('tr,li,article,dialog,[role="row"],[role="listitem"],[role="article"],[role="dialog"],[role="alertdialog"]');
    return clean(whole?.innerText?.replace(el.innerText || "\0", ""))
      .replace(/\d+(:\d+)+|\d[\d,]*\.\d+|\d+\s*(秒|分|小时|天|周|s\b|sec|m\b|min|h\b|hour|day|week)\S*/gi, "")
      .slice(0, 300);
  };
  store.subject = (el) => {
    const sends = store.sender(el);
    const own = el.matches(INTERACTIVE) ? describe(el).name : nameOf(el);
    return {
      name: (own || nameOf(el)).slice(0, 100),
      url: location.href,
      kind: el.tagName === "INPUT" ? el.type : el.isContentEditable ? "rich" : el.tagName.toLowerCase(),
      to: leadsTo(el),
      about: partOf(el),
      submit: sends ? describe(sends).name.slice(0, 100) || "Submit" : "",
      submitTo: leadsTo(sends),
    };
  };
  // What of the element each moment of an action holds it to. A link may be given its address
  // as it is pressed, a button held down says how far it is, and what is typed shows around
  // its field and in the page's address.
  const HELD_TO = {
    start: ["name", "url", "kind", "to", "about", "submit", "submitTo"],
    write: ["url", "kind", "about", "submit", "submitTo"],
    click: ["name", "kind", "to", "about"],
    release: ["kind", "to", "about"],
    send: ["kind", "submit", "submitTo"],
  };
  // Every attribute of a button but those for its looks, and the numbers a framework makes up
  // anew each time it draws one (React's ":r5:", "radix-7", Vue's data-v-1a2b3c4d): one put in
  // another's place is the same only with these the same.
  const madeUp = ({ name, value }) => /^data-v-/.test(name) || (/^(id|for|aria-.*)$/.test(name) && /^:r\w+:$|^(react|radix|headlessui|mui|ember|rc|chakra|mantine|el)-[\w-]*\d/i.test(value));
  const marks = (el) => el && JSON.stringify([clean(el.innerText), ...[...el.attributes].filter((one) => !/^(class|style|disabled|aria-.*)$/.test(one.name) && !madeUp(one)).map(({ name, value }) => [name, value]).sort()]);
  // An action on element `number`: { el, still }, or { error, message } when it must not begin.
  // still(moment) is asked right before each thing it does, and gives the error it must end
  // with, or null: the call was cancelled, or the element is not what the daemon judged. holds
  // is whether a field still has what was written. ask is { call, expect }: what cancelCall
  // marks, and what subject told of the element, `about` only if the user was asked.
  store.action = (number, { call, expect }, submit = false) => {
    const el = store.byId.get(number);
    const turns = () => ["aria-expanded", "aria-pressed", "aria-checked", "aria-selected"].map((name) => el.getAttribute(name)).join();
    const button = submit && el ? store.sender(el) : null;
    const [turned, marked] = [el && turns(), marks(button)];
    const still = (moment, holds = () => true) => {
      if (globalThis.__ucuCancelled?.has(call)) return { error: "stopped", message: "the call was cancelled" };
      if (!el?.isConnected) return { error: "stale_element", message: `element ${number} is gone; read the page again` };
      const now = store.subject(el);
      const other = HELD_TO[moment].find((part) => {
        if (expect?.[part] === undefined || now[part] === expect[part]) return false;
        if (part === "submit" || part === "submitTo") return submit;
        if (part === "to") return moment === "start" || now.kind !== "a";
        return !(part === "name" && moment === "click" && turns() !== turned); // one that opens or turns on
      });
      const why = {
        name: () => `element ${number} is ${JSON.stringify(now.name)} now, where ${JSON.stringify(expect.name)} was`,
        url: () => "the page has gone on to another address",
        kind: () => `element ${number} is of another kind now: ${now.kind}, where it was ${expect.kind}`,
        to: () => `element ${number} leads elsewhere now`,
        about: () => `what element ${number} is part of reads differently now`,
        submit: () => `the button that sends the form is ${JSON.stringify(now.submit)} now, where ${JSON.stringify(expect.submit)} was`,
        submitTo: () => "the form is sent elsewhere now",
      };
      if (other) return { error: "changed", message: why[other]() };
      const sends = submit ? store.sender(el) : button;
      if (sends !== button && marks(sends) !== marked) return { error: "changed", message: "another button sends the form now" };
      return holds() ? null : { error: "changed", message: `element ${number} no longer holds what was written` };
    };
    return still("start") ?? { el, still };
  };
  store.watch = () => {
    store.seen?.observer.disconnect();
    const seen = { at: performance.now(), last: 0 };
    seen.observer = new MutationObserver(() => {
      seen.last = performance.now();
      if (seen.last - seen.at > 2000) seen.observer.disconnect();
    });
    seen.observer.observe(document, { subtree: true, childList: true, characterData: true });
    store.seen = seen;
  };

  const items = [];
  const bottomOf = (node) => {
    if (!node) return 0;
    if (node.nodeType !== Node.TEXT_NODE) return node.getBoundingClientRect().bottom;
    const range = document.createRange();
    range.selectNodeContents(node);
    return range.getBoundingClientRect().bottom;
  };
  let row = 0; // the number of the row being walked
  const place = (item, el) => {
    if (!detail) return item;
    const rect = el.getBoundingClientRect();
    Object.assign(item, { x: rect.x, y: rect.y, w: rect.width, h: rect.height });
    if (row) item.row = row;
    if (document.activeElement === el) item.focused = true;
    return item;
  };

  let inline = "";
  let start = null;
  const flush = () => {
    const text = clean(inline);
    inline = "";
    // A heading mark with no text after it says nothing.
    if (text && !/^#+$/.test(text)) {
      const item = { text, bottom: bottomOf(start) };
      const el = start?.nodeType === Node.TEXT_NODE ? start.parentElement : start;
      if (detail && el) {
        item.id = numberOf(el);
        place(item, el);
      }
      items.push(item);
    }
    start = null;
  };

  // Which way a region that scrolls by itself has more.
  const more = (el) => ({
    up: el.scrollTop > 1,
    down: el.scrollTop + el.clientHeight < el.scrollHeight - 1,
    left: Math.abs(el.scrollLeft) > 1,
    right: Math.abs(el.scrollLeft) + el.clientWidth < el.scrollWidth - 1,
  });

  // Inside an actionable element (quiet) the text is its name; only the actionable
  // elements in it, such as the buttons of a card that is a link, get items of their own.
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
    if (tag === "EMBED" || tag === "OBJECT") {
      const { width, height, bottom } = node.getBoundingClientRect();
      const name = clean(node.title || node.getAttribute("aria-label")).slice(0, 100);
      if (width >= 5 && height >= 5 && !quiet) {
        flush();
        items.push({ text: `--- embedded ${/pdf/i.test(node.type + (node.src || node.data)) ? "PDF" : "content"}${name ? ` ${JSON.stringify(name)}` : ""}: not read. The window shows it: browser_show`, bottom, mark: true });
      }
      return;
    }

    if (tag === "IFRAME" || tag === "FRAME") {
      const rect = node.getBoundingClientRect();
      if (rect.width < 5 || rect.height < 5) return;
      flush();
      let frame = -1;
      for (let i = 0; i < window.length; i++) if (window[i] === node.contentWindow) frame = i;
      const scaleX = rect.width / (node.offsetWidth || rect.width);
      const scaleY = rect.height / (node.offsetHeight || rect.height);
      items.push({
        frame,
        name: clean(node.title || node.getAttribute("aria-label")).slice(0, 100),
        left: rect.left + (node.clientLeft + parseFloat(style.paddingLeft)) * scaleX,
        top: rect.top + (node.clientTop + parseFloat(style.paddingTop)) * scaleY,
        bottom: rect.bottom,
      });
      return;
    }

    // A dialog that is open is told apart from the page under it.
    const dialog = !quiet && node.matches(DIALOG) && node.checkVisibility();
    if (dialog) {
      flush();
      const name = clean(node.getAttribute("aria-label") || labelledBy(node) || node.querySelector("h1,h2,h3,h4,[role=heading]")?.innerText).slice(0, 100);
      items.push({ text: `--- dialog${name ? ` ${JSON.stringify(name)}` : ""}:`, bottom: node.getBoundingClientRect().top, mark: true });
    }
    const rowBefore = row;
    if (detail && node.matches(ROW)) {
      flush();
      row = numberOf(node);
    }
    const made = () => {
      if (quiet || node === document.body || node === document.documentElement) return false;
      const hand = style.cursor === "pointer" && (!node.parentElement || getComputedStyle(node.parentElement).cursor !== "pointer");
      if (!hand && !node.matches(MADE)) return false;
      const rect = node.getBoundingClientRect();
      return rect.width * rect.height <= innerWidth * innerHeight / 4 && clean(node.innerText).length <= 150 && !node.querySelector(INTERACTIVE);
    };
    // What an editor holds, a mention or a link in it, is its text, not a control of its own.
    if (node.parentElement?.isContentEditable) {
      // walked as text below
    } else if (node.matches(INTERACTIVE) || made()) {
      flush();
      const rect = node.getBoundingClientRect();
      if (rect.width === 0 && rect.height === 0) {
        row = rowBefore;
        return;
      }
      const item = { id: numberOf(node), ...describe(node), bottom: rect.bottom };
      if (node.matches(":disabled") || node.getAttribute("aria-disabled") === "true") item.disabled = true;
      if (node.getAttribute("aria-selected") === "true") item.selected = true;
      items.push(place(item, node));
      quiet = true;
    } else if (tag === "IMG") {
      const alt = clean(node.getAttribute("alt"));
      if (alt && !quiet) {
        start ??= node;
        inline += ` [image: ${alt}] `;
      }
      return;
    } else if (detail && node.matches('table,[role="table"],[role="grid"],[role="listbox"],ul[aria-label],ol[aria-label]')) {
      flush();
      const name = clean(node.getAttribute("aria-label") || labelledBy(node) || node.caption?.innerText).slice(0, 300);
      items.push(place({ id: numberOf(node), role: "table", name, bottom: node.getBoundingClientRect().bottom }, node));
    }

    const scrolls = (axis, size, full) => /auto|scroll|overlay/.test(axis) && size >= 40 && full > size + 8;
    if (!quiet && node !== document.body && node !== document.documentElement &&
      (scrolls(style.overflowY, node.clientHeight, node.scrollHeight) || scrolls(style.overflowX, node.clientWidth, node.scrollWidth))) {
      flush();
      const name = clean(node.getAttribute("aria-label") || labelledBy(node)).slice(0, 100);
      items.push(place({ id: numberOf(node), role: "scrollarea", name, more: more(node), bottom: node.getBoundingClientRect().bottom }, node));
    }

    const block = !style.display.startsWith("inline") && style.display !== "contents";
    if (block) flush();
    if (/^H[1-6]$/.test(tag) && !quiet) inline += "#".repeat(Number(tag[1])) + " ";
    // In the order the page shows them: a component's own nodes, with what its slots take in
    // where they stand.
    const assigned = tag === "SLOT" ? node.assignedNodes() : [];
    const children = node.shadowRoot ? node.shadowRoot.childNodes : assigned.length > 0 ? assigned : node.childNodes;
    for (const child of children) walk(child, quiet);
    if (block) flush();
    if (dialog) items.push({ text: "--- end of the dialog", bottom: node.getBoundingClientRect().bottom, mark: true });
    if (row !== rowBefore) {
      flush();
      row = rowBefore;
    }
  };

  // A document with no body, such as an image opened by itself, is walked from its root.
  const root = document.body ?? document.documentElement;
  if (root) walk(root, false);
  flush();
  for (const item of items) for (const part of ["text", "name", "value"]) if (item[part]) item[part] = store.hush(item[part]);
  return {
    url: location.href,
    title: document.title,
    items,
    next: store.next,
    loading: document.readyState === "loading",
    scrollY: Math.round(scrollY),
    pageHeight: document.documentElement.scrollHeight,
    viewportHeight: innerHeight,
  };
}

/**
 * The rows of the document's tables and lists, or of the one numbered `within`, as
 * { id, cells, selected, header }. A row that holds rows is left out for those in it, and
 * so, unless a list is named, are the lists of menus.
 */
export function collectRows(expectOrigin, first, within) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const store = globalThis.__ucu;
  if (!within && !store?.subject) return { needInit: true };
  const root = within ? store?.byId.get(within) : document;
  if (!store || !root || (within && !root.isConnected)) return { error: "stale_element", message: `element ${within} is gone; read the page again` };
  store.next = Math.max(store.next, first);
  const ROW = 'tr,[role="row"],li,[role="listitem"],[role="option"]';
  const clean = (text) => (text ?? "").replace(/\s+/g, " ").trim();
  const rows = [];
  const visit = (scope) => {
    for (const el of scope.querySelectorAll("*")) {
      if (el.shadowRoot) visit(el.shadowRoot);
      if (!el.matches(ROW) || el.querySelector(ROW)) continue;
      if (!within && el.closest('nav,[role="navigation"],[role="menu"],[role="menubar"]')) continue;
      if (!el.checkVisibility({ visibilityProperty: true })) continue;
      const own = [...el.querySelectorAll('td,th,[role="cell"],[role="gridcell"],[role="columnheader"],[role="rowheader"]')];
      const cells = own.length > 0 ? own.map((cell) => clean(cell.innerText)) : el.innerText.split("\n").map(clean).filter(Boolean);
      let id = store.ids.get(el);
      if (!id) {
        id = store.next++;
        store.ids.set(el, id);
      }
      store.byId.set(id, el);
      const rect = el.getBoundingClientRect();
      rows.push({
        id,
        cells: cells.map(store.hush),
        x: rect.x + rect.width / 2,
        y: rect.y + rect.height / 2,
        selected: el.getAttribute("aria-selected") === "true",
        header: own.length > 0 && own.every((cell) => cell.matches('th,[role="columnheader"]')),
      });
    }
  };
  visit(root);
  return { rows, next: store.next, loading: document.readyState === "loading" };
}

/** Has the action of this call that runs in the document go no further (check). */
export function cancelCall(_, call) {
  (globalThis.__ucuCancelled ??= new Set()).add(call);
  return { done: true };
}

/**
 * Whether what the last action did here still goes on: how long ago, in milliseconds, that
 * action (since) and the page's last change after it (last) were, and how long after the
 * action that change came (after).
 */
export function changesSince(expectOrigin) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const seen = globalThis.__ucu?.seen;
  const now = performance.now();
  const { hidden } = document;
  // A page that came after the action has been waited for already.
  if (!seen) return { changed: false, since: 1e9, last: 0, after: 0, hidden };
  return { hidden, changed: seen.last > 0, since: now - seen.at, last: now - seen.last, after: seen.last - seen.at };
}

/**
 * How still the page is: loaded, shown, and for how many ms nothing in it changed and no
 * request of it ended. Changes are watched from the first call on.
 */
export function quietFor(expectOrigin) {
  if (expectOrigin && location.origin !== expectOrigin) return { error: "origin_changed", message: "the tab moved to another site" };
  const now = performance.now();
  if (!globalThis.__ucuStill) {
    const still = { last: globalThis.__ucu?.seen?.last ?? 0 }; // what changed before is known since the last action only
    new MutationObserver(() => (still.last = performance.now())).observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
    globalThis.__ucuStill = still;
  }
  const still = globalThis.__ucuStill;
  const requests = performance.getEntriesByType("resource");
  const ended = Math.max(0, ...requests.slice(-20).map((r) => r.responseEnd));
  return { ready: document.readyState === "complete", hidden: document.hidden, quiet: now - Math.max(still.last, ended) };
}
