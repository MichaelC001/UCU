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
