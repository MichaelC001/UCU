// AppKit fixture for presses that move or last: a slider, text to select, a pad that records
// the pointer events it gets, a list to select in, a box that takes a long press, and an item
// to drag and drop onto a well in the same window. Every change is mirrored to a JSON file.
// Arguments: <state.json> <x> <y> <w> <h>, a global top-left frame.
import AppKit

let args = CommandLine.arguments
let statePath = args[1]
let frame = (x: Double(args[2])!, y: Double(args[3])!, w: Double(args[4])!, h: Double(args[5])!)
var state: [String: Any] = ["slider": 0.0, "selection": [0, 0], "downs": 0, "drags": 0, "ups": 0, "flags": 0,
                            "heldMs": 0, "longPress": 0, "rows": [String](), "dropped": "", "dragEnded": -1]

func dump() {
    try? JSONSerialization.data(withJSONObject: state).write(to: URL(fileURLWithPath: statePath))
}

/// Records the pointer events it gets: how many, the modifiers at the press, how long it lasted.
final class Pad: NSView {
    var downAt = Date()
    override func draw(_ dirtyRect: NSRect) {
        NSColor.systemTeal.withAlphaComponent(0.2).setFill()
        bounds.fill()
    }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override func mouseDown(with event: NSEvent) {
        downAt = Date()
        state["downs"] = (state["downs"] as! Int) + 1
        state["flags"] = Int(event.modifierFlags.intersection(.deviceIndependentFlagsMask).rawValue)
        dump()
    }
    override func mouseDragged(with event: NSEvent) {
        state["drags"] = (state["drags"] as! Int) + 1
        dump()
    }
    override func mouseUp(with event: NSEvent) {
        state["ups"] = (state["ups"] as! Int) + 1
        state["heldMs"] = Int(Date().timeIntervalSince(downAt) * 1000)
        let p = convert(event.locationInWindow, from: nil)
        state["upAt"] = [Int(p.x), Int(bounds.height - p.y)]
        dump()
    }
}

/// Takes a long press (half a second, as a press-and-hold menu does) and shows a menu for it.
final class HoldBox: NSView {
    override func draw(_ dirtyRect: NSRect) {
        NSColor.systemOrange.withAlphaComponent(0.3).setFill()
        bounds.fill()
    }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override init(frame: NSRect) {
        super.init(frame: frame)
        let press = NSPressGestureRecognizer(target: self, action: #selector(pressed(_:)))
        press.minimumPressDuration = 0.5
        addGestureRecognizer(press)
        setAccessibilityElement(true)
        setAccessibilityRole(.group)
        setAccessibilityLabel("Hold box")
    }
    required init?(coder: NSCoder) { fatalError() }
    @objc func pressed(_ g: NSPressGestureRecognizer) {
        guard g.state == .began else { return }
        state["longPress"] = (state["longPress"] as! Int) + 1
        dump()
    }
}

/// An item that starts a system drag and drop with a string.
final class Source: NSView, NSDraggingSource {
    override func draw(_ dirtyRect: NSRect) {
        NSColor.systemPurple.withAlphaComponent(0.5).setFill()
        bounds.fill()
    }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override func mouseDown(with event: NSEvent) {}
    override func mouseDragged(with event: NSEvent) {
        let item = NSDraggingItem(pasteboardWriter: "ucu fixture item" as NSString)
        item.setDraggingFrame(bounds, contents: nil)
        beginDraggingSession(with: [item], event: event, source: self)
    }
    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation {
        context == .withinApplication ? .copy : []
    }
    func draggingSession(_ session: NSDraggingSession, endedAt screenPoint: NSPoint, operation: NSDragOperation) {
        state["dragEnded"] = Int(operation.rawValue)
        dump()
    }
}

/// Takes a string dropped on it.
final class Well: NSView {
    override init(frame: NSRect) {
        super.init(frame: frame)
        registerForDraggedTypes([.string])
        setAccessibilityElement(true)
        setAccessibilityRole(.group)
        setAccessibilityLabel("Well")
    }
    required init?(coder: NSCoder) { fatalError() }
    override func draw(_ dirtyRect: NSRect) {
        NSColor.systemGreen.withAlphaComponent(0.25).setFill()
        bounds.fill()
    }
    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation { .copy }
    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        state["dropped"] = sender.draggingPasteboard.string(forType: .string) ?? ""
        dump()
        return true
    }
}

final class Delegate: NSObject, NSApplicationDelegate, NSTextViewDelegate, NSTableViewDataSource, NSTableViewDelegate {
    let rows = ["Row one", "Row two", "Row three"]
    var window: NSWindow!
    var slider: NSSlider!

    func applicationDidFinishLaunching(_ n: Notification) {
        window = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled])
        window.title = "EvalDrag"
        let w = frame.w, h = frame.h - 28
        let v = NSView(frame: NSRect(x: 0, y: 0, width: w, height: h))
        slider = NSSlider(value: 0, minValue: 0, maxValue: 100, target: self, action: #selector(slid))
        slider.frame = NSRect(x: 16, y: h - 44, width: w - 32, height: 28)
        slider.setAccessibilityLabel("Level")
        let text = NSTextView(frame: NSRect(x: 16, y: h - 100, width: w - 32, height: 44))
        text.string = "alpha beta gamma delta epsilon"
        text.font = .systemFont(ofSize: 15)
        text.isEditable = false
        text.delegate = self
        text.setAccessibilityLabel("Words")
        let pad = Pad(frame: NSRect(x: 16, y: h - 200, width: w - 32, height: 90))
        pad.setAccessibilityElement(true)
        pad.setAccessibilityRole(.group)
        pad.setAccessibilityLabel("Pad")
        let hold = HoldBox(frame: NSRect(x: 16, y: 16, width: 120, height: 80))
        let source = Source(frame: NSRect(x: 160, y: 16, width: 80, height: 80))
        source.setAccessibilityElement(true)
        source.setAccessibilityRole(.group)
        source.setAccessibilityLabel("Item")
        let well = Well(frame: NSRect(x: w - 136, y: 16, width: 120, height: 80))
        let list = NSTableView(frame: NSRect(x: 16, y: 108, width: w - 32, height: 100))
        list.addTableColumn(NSTableColumn(identifier: .init("name")))
        list.allowsMultipleSelection = true
        list.dataSource = self
        list.delegate = self
        [slider, text, pad, list, hold, source, well].forEach { v.addSubview($0) }
        window.contentView = v
        window.orderFrontRegardless()
        dump()
    }

    func numberOfRows(in tableView: NSTableView) -> Int { rows.count }

    func tableView(_ tableView: NSTableView, viewFor column: NSTableColumn?, row: Int) -> NSView? {
        NSTextField(labelWithString: rows[row])
    }

    func tableViewSelectionDidChange(_ n: Notification) {
        state["rows"] = (n.object as! NSTableView).selectedRowIndexes.map { rows[$0] }
        dump()
    }

    @objc func slid() {
        state["slider"] = slider.doubleValue
        dump()
    }

    func textViewDidChangeSelection(_ n: Notification) {
        let r = (n.object as! NSTextView).selectedRange()
        state["selection"] = [r.location, r.length]
        dump()
    }
}

let app = NSApplication.shared
let delegate = Delegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
