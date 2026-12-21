package browser

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A card whose center is covered by a cross-origin iframe while all other sampled spots
// hit an inner button must not fall back to the covered center.
func TestCoverOfNeverFallsBackToCoveredCenter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	pageJS, err := filepath.Abs(filepath.Join("..", "..", "integrations", "chrome", "page.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := `
import { pathToFileURL } from "node:url";
const { coverOf } = await import(pathToFileURL(process.argv[1]).href);

globalThis.Node = { ELEMENT_NODE: 1 };
const makeEl = (tag, rect, parent = null) => ({
  nodeType: 1,
  isConnected: true,
  tagName: tag,
  parentNode: parent,
  labels: [],
  innerText: "",
  getAttribute: () => null,
  matches: () => false,
  checkVisibility: () => true,
  scrollIntoView: () => {},
  querySelector: () => null,
  querySelectorAll: () => [],
  getBoundingClientRect: () => rect,
  getClientRects: () => [rect],
  contains(other) {
    for (let n = other; n; n = n.parentNode) if (n === this) return true;
    return false;
  },
  closest(sel) {
    if (this.tagName === "BUTTON" && sel.includes("button")) return this;
    return null;
  },
});

const card = makeEl("DIV", { left: 0, top: 0, width: 100, height: 100 });
const innerBtn = makeEl("BUTTON", { left: 0, top: 0, width: 100, height: 100 }, card);
const iframe = makeEl("IFRAME", { left: 40, top: 40, width: 20, height: 20 });

globalThis.getComputedStyle = () => ({ position: "static", opacity: "1", backgroundColor: "transparent", backgroundImage: "none", backdropFilter: "none" });
globalThis.document = {
  elementFromPoint(x, y) {
    if (x >= 40 && x <= 60 && y >= 40 && y <= 60) return iframe;
    return innerBtn;
  },
};
globalThis.location = { origin: "https://shop.example" };
globalThis.__ucu = { byId: new Map([[1, card]]) };

const res = coverOf("https://shop.example", 1, 0, null, false);
if (!res.done || !res.spot) {
  console.error("UNEXPECTED RESULT:", JSON.stringify(res));
  process.exit(1);
}
if (res.spot.x === 0.5 && res.spot.y === 0.5) {
  console.error("FELL BACK TO COVERED CENTER:", JSON.stringify(res));
  process.exit(1);
}
console.log("OK:", JSON.stringify(res));
`
	cmd := exec.Command(node, "--input-type=module", "-e", script, pageJS)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("coverOf check failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}

// Dragging past the viewport edge must inspect and return the same clamped drop coordinates
// used to release the pointer, and an unnamed icon inside a Delete button must report the button.
func TestSpotsOfClampsOutOfBoundsAndResolvesIconDropTarget(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	pageJS, err := filepath.Abs(filepath.Join("..", "..", "integrations", "chrome", "page.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := `
import { pathToFileURL } from "node:url";
const { spotsOf } = await import(pathToFileURL(process.argv[1]).href);

globalThis.Node = { ELEMENT_NODE: 1 };
globalThis.innerWidth = 800;
globalThis.innerHeight = 600;
globalThis.location = { origin: "https://app.example", href: "https://app.example/" };

const makeEl = (tag, rect, opts = {}) => ({
  nodeType: 1,
  isConnected: true,
  tagName: tag,
  parentElement: opts.parent ?? null,
  parentNode: opts.parent ?? null,
  innerText: opts.text ?? "",
  getAttribute: (k) => (opts.attrs ?? {})[k] ?? null,
  scrollIntoView: () => {},
  getBoundingClientRect: () => rect,
  matches: (sel) => {
    if (tag === "BUTTON" && sel.includes("button")) return true;
    return false;
  },
  closest(sel) {
    for (let n = this; n; n = n.parentElement) {
      if (n.matches(sel)) return n;
    }
    return null;
  },
});

const item = makeEl("DIV", { left: 80, top: 80, width: 40, height: 40 }, { text: "Draft" });
const delBtn = makeEl("BUTTON", { left: 760, top: 80, width: 40, height: 40 }, { attrs: { "aria-label": "Delete" } });
const icon = makeEl("SVG", { left: 770, top: 90, width: 20, height: 20 }, { parent: delBtn });

globalThis.__ucu = {
  byId: new Map([[1, item]]),
  action: (id) => ({ el: globalThis.__ucu.byId.get(id), still: () => null }),
  subject: (el) => ({
    name: el.getAttribute("aria-label") || el.innerText || "",
    kind: el.tagName.toLowerCase(),
    url: location.href,
  }),
};

globalThis.document = {
  elementFromPoint(x, y) {
    if (x < 0 || x >= 800 || y < 0 || y >= 600) return null;
    if (x >= 760 && x < 800 && y >= 80 && y <= 120) return icon;
    return null;
  },
};

const res = spotsOf("https://app.example", 1, 0, 720, 0, { x: 0.5, y: 0.5 }, { call: "c1" });
if (res.error) {
  console.error("UNEXPECTED ERROR:", JSON.stringify(res));
  process.exit(1);
}
if (res.to.x !== 799) {
  console.error("EXPECTED CLAMPED TO.X=799, GOT:", JSON.stringify(res));
  process.exit(1);
}
if (!res.drop || res.drop.name !== "Delete") {
  console.error("EXPECTED DROP TARGET 'Delete', GOT:", JSON.stringify(res));
  process.exit(1);
}
console.log("OK:", JSON.stringify(res));
`
	cmd := exec.Command(node, "--input-type=module", "-e", script, pageJS)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("spotsOf check failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}

// A pointer/mouseup drag (non-draggable element) must re-verify the drop target before
// dispatching pointerup/mouseup so a late swap to a Delete target is blocked.
func TestPressAlongRechecksDropBeforeMouseUp(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	pageJS, err := filepath.Abs(filepath.Join("..", "..", "integrations", "chrome", "page.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := `
import { pathToFileURL } from "node:url";
const { pressAlong } = await import(pathToFileURL(process.argv[1]).href);

globalThis.Node = { ELEMENT_NODE: 1 };
globalThis.window = globalThis;
globalThis.screenX = 0;
globalThis.screenY = 0;
globalThis.location = { origin: "https://app.example", href: "https://app.example/" };
class FakeEvent {
  constructor(type, init) { this.type = type; Object.assign(this, init); }
}
globalThis.PointerEvent = FakeEvent;
globalThis.MouseEvent = FakeEvent;
globalThis.DragEvent = FakeEvent;
globalThis.DataTransfer = class {};

const events = [];
let targetName = "Archive";
const makeEl = (tag, getName) => ({
  nodeType: 1,
  isConnected: true,
  tagName: tag,
  draggable: false,
  parentElement: null,
  contains(other) { return other === this; },
  matches: (sel) => tag === "BUTTON" && sel.includes("button"),
  closest(sel) { return this.matches(sel) ? this : null; },
  getAttribute: () => null,
  dispatchEvent(ev) {
    events.push({ el: getName(), type: ev.type });
    if (ev.type === "mousemove" && ev.clientX >= 200) targetName = "Delete";
    return true;
  },
});

const src = makeEl("DIV", () => "Card");
const drop = makeEl("BUTTON", () => targetName);

globalThis.__ucu = {
  byId: new Map([[1, src]]),
  action: (id) => ({ el: globalThis.__ucu.byId.get(id), still: () => null }),
  watch: () => {},
  seen: { last: 0 },
  subject: (el) => ({ name: el === drop ? targetName : "Card", kind: el.tagName.toLowerCase(), url: location.href }),
};
globalThis.document = {
  documentElement: src,
  dispatchEvent(ev) { events.push({ el: "document", type: ev.type }); return true; },
  elementFromPoint(x) { return x >= 150 ? drop : src; },
};

const path = [
  { x: 50, y: 50, at: 0 },
  { x: 200, y: 50, at: 0.01 },
];
const end = { drop: { name: "Archive", kind: "button", url: "https://app.example/" } };
const res = await pressAlong("https://app.example", 1, path, 0.02, end, { call: "c1" });
if (res.error !== "drag_changed") {
  console.error("EXPECTED DRAG_CHANGED ERROR, GOT:", JSON.stringify(res), "EVENTS:", JSON.stringify(events));
  process.exit(1);
}
if (events.some((e) => e.el === "Delete" && (e.type === "mouseup" || e.type === "pointerup"))) {
  console.error("DISPATCHED UP EVENT ON SWAPPED DELETE TARGET:", JSON.stringify(events));
  process.exit(1);
}
console.log("OK:", JSON.stringify(res));
process.exit(0);
`
	cmd := exec.Command(node, "--input-type=module", "-e", script, pageJS)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pressAlong mouseup check failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}

// Reordering a list mid-drag so another row's identically named "Delete" button sits under
// the drop coordinates must fail the pre-release check (matching both row context and element identity).
func TestPressAlongBlocksSameNameDeleteInDifferentRow(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	pageJS, err := filepath.Abs(filepath.Join("..", "..", "integrations", "chrome", "page.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := `
import { pathToFileURL } from "node:url";
const { spotsOf, pressAlong } = await import(pathToFileURL(process.argv[1]).href);

globalThis.Node = { ELEMENT_NODE: 1 };
globalThis.window = globalThis;
globalThis.innerWidth = 800;
globalThis.innerHeight = 600;
globalThis.screenX = 0;
globalThis.screenY = 0;
globalThis.location = { origin: "https://app.example", href: "https://app.example/list" };
class FakeEvent {
  constructor(type, init) { this.type = type; Object.assign(this, init); }
}
globalThis.PointerEvent = FakeEvent;
globalThis.MouseEvent = FakeEvent;
globalThis.DragEvent = FakeEvent;
globalThis.DataTransfer = class {};

const events = [];
const makeBtn = (rowName, toURL, rect) => ({
  nodeType: 1,
  isConnected: true,
  tagName: "BUTTON",
  draggable: false,
  parentElement: null,
  rowName,
  toURL,
  scrollIntoView: () => {},
  getBoundingClientRect: () => rect,
  getClientRects: () => [rect],
  contains(other) { return other === this; },
  matches: (sel) => sel.includes("button"),
  closest(sel) { return this.matches(sel) ? this : null; },
  getAttribute: () => null,
  dispatchEvent(ev) {
    events.push({ row: this.rowName, type: ev.type });
    if (ev.type === "mousemove" && ev.clientX >= 200) activeDrop = delB;
    return true;
  },
});

const src = {
  nodeType: 1, isConnected: true, tagName: "DIV", draggable: false, parentElement: null,
  scrollIntoView: () => {}, getBoundingClientRect: () => ({ left: 40, top: 40, width: 20, height: 20 }),
  contains(other) { return other === this; }, matches: () => false, closest: () => null, getAttribute: () => null,
  dispatchEvent(ev) { events.push({ row: "src", type: ev.type }); return true; },
};
const delA = makeBtn("Row A", "https://app.example/delete/1", { left: 180, top: 40, width: 40, height: 20 });
const delB = makeBtn("Row B", "https://app.example/delete/2", { left: 180, top: 40, width: 40, height: 20 });
const delSameText = makeBtn("Row A", "https://app.example/delete/1", { left: 180, top: 40, width: 40, height: 20 });
let activeDrop = delA;

globalThis.__ucu = {
  byId: new Map([[1, src]]),
  action: (id) => ({ el: globalThis.__ucu.byId.get(id), still: () => null }),
  watch: () => {},
  seen: { last: 0 },
  subject: (el) => el === src
    ? { name: "Card", kind: "div", url: location.href, to: "", about: "", submit: "", submitTo: "" }
    : { name: "Delete", kind: "button", url: location.href, to: el.toURL, about: el.rowName, submit: "", submitTo: "" },
};
globalThis.document = {
  documentElement: src,
  dispatchEvent(ev) { events.push({ row: "document", type: ev.type }); return true; },
  elementFromPoint(x) { return x >= 150 ? activeDrop : src; },
};

// Case 1: Row A Delete swapped with Row B Delete (same name, different row/about and element).
const sp = spotsOf("https://app.example", 1, 0, 150, 0, { x: 0.5, y: 0.5 }, { call: "c1" });
if (sp.error || !sp.drop || sp.drop.name !== "Delete") {
  console.error("BAD SPOTS:", JSON.stringify(sp));
  process.exit(1);
}
const path = [{ x: 50, y: 50, at: 0 }, { x: 200, y: 50, at: 0.01 }];
const res1 = await pressAlong("https://app.example", 1, path, 0.02, { drop: sp.drop }, { call: "c1" });
if (res1.error !== "drag_changed") {
  console.error("CASE 1 SHOULD FAIL WITH DRAG_CHANGED, GOT:", JSON.stringify(res1), "EVENTS:", JSON.stringify(events));
  process.exit(1);
}
if (events.some((e) => e.row === "Row B" && (e.type === "mouseup" || e.type === "pointerup"))) {
  console.error("ROW B RECEIVED UP EVENT:", JSON.stringify(events));
  process.exit(1);
}

// Case 2: Different DOM node with identical name/about/to swapped in before pressAlong starts.
activeDrop = delSameText;
const res2 = await pressAlong("https://app.example", 1, path, 0.02, { drop: sp.drop }, { call: "c2" });
if (res2.error !== "changed") {
  console.error("CASE 2 DIFFERENT DOM ELEMENT SHOULD FAIL WITH CHANGED, GOT:", JSON.stringify(res2));
  process.exit(1);
}

console.log("OK");
process.exit(0);
`
	cmd := exec.Command(node, "--input-type=module", "-e", script, pageJS)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("same-name row swap check failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}

// dropOnly mode in spotsOf must not scroll the page, must skip the dragged slider handle
// itself when checking what lies under the final drop point, and must still detect a
// swapped row's Delete button at those coordinates.
func TestSpotsOfDropOnlySkipsDraggedSliderAndDetectsRowSwap(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	pageJS, err := filepath.Abs(filepath.Join("..", "..", "integrations", "chrome", "page.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := `
import { pathToFileURL } from "node:url";
const { spotsOf } = await import(pathToFileURL(process.argv[1]).href);

globalThis.Node = { ELEMENT_NODE: 1 };
globalThis.innerWidth = 800;
globalThis.innerHeight = 600;
globalThis.location = { origin: "https://app.example", href: "https://app.example/slider" };

let scrolled = 0;
const makeEl = (tag, name, about = "") => ({
  nodeType: 1,
  isConnected: true,
  tagName: tag,
  parentElement: null,
  name,
  about,
  scrollIntoView: () => { scrolled++; },
  getBoundingClientRect: () => ({ left: 40, top: 40, width: 20, height: 20 }),
  contains(other) { return other === this; },
  matches: (sel) => tag === "BUTTON" && sel.includes("button"),
  closest(sel) { return this.matches(sel) ? this : null; },
  getAttribute: () => null,
});

const handle = makeEl("BUTTON", "Handle");
const track = makeEl("DIV", "Track");
const delB = makeEl("BUTTON", "Delete", "Row B");

globalThis.__ucu = {
  byId: new Map([[1, handle]]),
  action: (id) => ({ el: globalThis.__ucu.byId.get(id), still: () => null }),
  subject: (el) => ({ name: el.name, kind: el.tagName.toLowerCase(), url: location.href, to: "", about: el.about, submit: "", submitTo: "" }),
};

let stack = [track];
globalThis.document = {
  elementFromPoint: () => stack[0] ?? null,
  elementsFromPoint: () => stack,
};

// Initial lookup records track with dropId.
const init = spotsOf("https://app.example", 1, 0, 150, 0, { x: 0.5, y: 0.5 }, { call: "c1" });
if (init.error || !init.drop || init.drop.name !== "Track" || !init.drop.dropId) {
  console.error("BAD INIT:", JSON.stringify(init));
  process.exit(1);
}
scrolled = 0;

// During drag, Handle moves on top of Track at the drop point: dropOnly must skip Handle and keep Track.
stack = [handle, track];
const checkSlider = spotsOf("https://app.example", 1, 0, 0, 0, { x: 0.5, y: 0.5 }, { call: "" }, { x: init.to.x, y: init.to.y, expectDropId: init.drop.dropId });
if (scrolled !== 0) {
  console.error("DROP CHECK MUST NOT SCROLL:", scrolled);
  process.exit(1);
}
if (!checkSlider.drop || checkSlider.drop.dropId !== init.drop.dropId || checkSlider.drop.name !== "Track") {
  console.error("SLIDER DROP CHECK FAILED:", JSON.stringify(checkSlider));
  process.exit(1);
}

// If Row B's Delete button replaces Track under the drop point, dropOnly must report Delete (new identity).
stack = [handle, delB];
const checkSwap = spotsOf("https://app.example", 1, 0, 0, 0, { x: 0.5, y: 0.5 }, { call: "" }, { x: init.to.x, y: init.to.y, expectDropId: init.drop.dropId });
if (!checkSwap.drop || checkSwap.drop.name !== "Delete" || checkSwap.drop.dropId === init.drop.dropId) {
  console.error("SWAP DROP CHECK FAILED:", JSON.stringify(checkSwap));
  process.exit(1);
}

console.log("OK");
process.exit(0);
`
	cmd := exec.Command(node, "--input-type=module", "-e", script, pageJS)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("dropOnly check failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}
