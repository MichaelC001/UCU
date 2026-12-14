// The dialogs a page's script opens (alert, confirm, prompt) that Chrome does not show: in
// a tab that is not the one its window shows, and in a page embedded from another site, it
// answers at once as if they had been dismissed (Chrome 154 on macOS, 2026-12-14). The page
// goes on as after a No, and an agent took its click for done.
//
// While an agent's action runs, the three functions are watched from the page's own world:
// each call still goes to Chrome's function and the page gets its answer unchanged. So are
// the timers the page sets meanwhile: a search box that waits until typing has stopped sends
// its request only then, up to a second later in a tab that does not show. Both functions are
// injected, and what they return is the page's: text to report and a time to wait, nothing else.

export function watchDialogs(_, key) {
  const seen = [];
  const undo = [];
  for (const kind of ["alert", "confirm", "prompt"]) {
    const own = Object.getOwnPropertyDescriptor(window, kind);
    const original = own?.value;
    if (!own?.configurable || typeof original !== "function" || !/\[native code\]/.test(Function.prototype.toString.call(original))) continue;
    const watched = new Proxy(original, {
      apply(target, self, args) {
        const start = performance.now();
        const answer = Reflect.apply(target, self, args);
        // A dialog that was shown takes a person, or an agent, longer than this to answer.
        if (performance.now() - start < 30 && !answer && seen.length < 5) {
          seen.push({ kind, text: ["string", "number", "boolean"].includes(typeof args[0]) ? String(args[0]).slice(0, 500) : "" });
        }
        return answer;
      },
    });
    Object.defineProperty(window, kind, { ...own, value: watched });
    undo.push(() => window[kind] === watched && Object.defineProperty(window, kind, own));
  }
  let due = 0; // when the last of the timers goes off
  const timer = Object.getOwnPropertyDescriptor(window, "setTimeout");
  if (timer?.configurable && typeof timer.value === "function") {
    const watched = new Proxy(timer.value, {
      apply(target, self, args) {
        const wait = Number(args[1]);
        if (wait >= 30 && wait <= 1500) due = Math.max(due, performance.now() + wait);
        return Reflect.apply(target, self, args);
      },
    });
    Object.defineProperty(window, "setTimeout", { ...timer, value: watched });
    undo.push(() => window.setTimeout === watched && Object.defineProperty(window, "setTimeout", timer));
  }
  const stop = () => {
    for (const one of undo.splice(0)) one();
    delete window[key];
    return { seen, later: Math.max(0, due - performance.now()) };
  };
  Object.defineProperty(window, key, { value: stop, configurable: true });
  setTimeout(stop, 60000); // should this extension be reloaded meanwhile
  return { done: true };
}

export function unwatchDialogs(_, key) {
  return typeof window[key] === "function" ? window[key]() : { seen: [], later: 0 };
}
