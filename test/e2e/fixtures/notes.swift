// AppKit fixture: text field, button with counter, multi-line text view and a menu command.
// Every change is mirrored to a JSON file the test reads as ground truth.
// Arguments: <state.json> <x> <y> <w> <h>, a global top-left frame.
import AppKit

let args = CommandLine.arguments
let statePath = args[1]
let frame = (x: Double(args[2])!, y: Double(args[3])!, w: Double(args[4])!, h: Double(args[5])!)

/// Custom-drawn view with no accessibility element: only real mouse events reach it.
final class Canvas: NSView {
    var onClick: () -> Void = {}
    override func draw(_ dirtyRect: NSRect) {
        NSColor.systemTeal.withAlphaComponent(0.25).setFill()
        bounds.fill()
    }
    override func mouseDown(with event: NSEvent) { onClick() }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}

final class ReplaySlider: NSSlider {
    var reportsValue = true
    override func accessibilityValue() -> Any? { reportsValue ? NSNumber(value: doubleValue) : nil }
    override func setAccessibilityValue(_ value: Any?) {
        if let n = value as? NSNumber, n.doubleValue <= maxValue { doubleValue = n.doubleValue }
    }
}

final class Delegate: NSObject, NSApplicationDelegate, NSTextFieldDelegate, NSTextViewDelegate {
    var window: NSWindow!
    var field: NSTextField!
    var body: NSTextView!
    var label: NSTextField!
    var replaySlider: ReplaySlider?
    var count = 0
    var canvasClicks = 0
    var panel: NSPanel?
    var secondWindow: NSWindow?
    var second: NSTextField?
    var secret: NSSecureTextField?

    func dump() {
        let state: [String: Any] = ["count": count, "field": field.stringValue, "text": body.string, "canvas": canvasClicks, "panel": panel != nil, "second": second?.stringValue ?? "", "secret": secret?.stringValue ?? ""]
        try? JSONSerialization.data(withJSONObject: state).write(to: URL(fileURLWithPath: statePath))
    }

    func applicationDidFinishLaunching(_ n: Notification) {
        let menu = NSMenu()
        let appItem = NSMenuItem()
        appItem.submenu = NSMenu()
        menu.addItem(appItem)
        let editItem = NSMenuItem()
        editItem.submenu = NSMenu(title: "Edit")
        editItem.submenu?.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        editItem.submenu?.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        editItem.submenu?.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        editItem.submenu?.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        menu.addItem(editItem)
        let fixtureItem = NSMenuItem()
        fixtureItem.submenu = NSMenu(title: "Fixture")
        fixtureItem.submenu?.addItem(withTitle: "Increment", action: #selector(add), keyEquivalent: "i")
        fixtureItem.submenu?.addItem(withTitle: "Come Forward", action: #selector(comeForward), keyEquivalent: "")
        fixtureItem.submenu?.addItem(withTitle: "Come Forward Twice", action: #selector(comeForwardTwice), keyEquivalent: "")
        fixtureItem.submenu?.addItem(withTitle: "Delete Item", action: #selector(deleteItem), keyEquivalent: "")
        fixtureItem.submenu?.addItem(withTitle: "Open Panel", action: #selector(openPanel), keyEquivalent: "")
        fixtureItem.submenu?.addItem(withTitle: "Save Sheet", action: #selector(saveSheet), keyEquivalent: "")
        menu.addItem(fixtureItem)
        NSApp.mainMenu = menu

        window = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled, .resizable, .miniaturizable])
        window.title = ProcessInfo.processInfo.environment["UCU_TEST_TITLE"] ?? "EvalNotes"
        if let path = ProcessInfo.processInfo.environment["UCU_TEST_DOCUMENT"] {
            window.setAccessibilityDocument(URL(fileURLWithPath: path).absoluteString)
        }
        let v = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: frame.h))
        field = NSTextField(frame: NSRect(x: 16, y: frame.h - 70, width: 220, height: 28))
        field.placeholderString = "Name"
        field.delegate = self
        let button = NSButton(title: "Add", target: self, action: #selector(add))
        button.frame = NSRect(x: 250, y: frame.h - 72, width: 80, height: 32)
        label = NSTextField(labelWithString: "count=0")
        label.frame = NSRect(x: 340, y: frame.h - 68, width: 100, height: 24)
        let canvas = Canvas(frame: NSRect(x: 16, y: 16, width: frame.w - 32, height: 44))
        canvas.onClick = { [unowned self] in canvasClicks += 1; dump() }
        let scroll = NSScrollView(frame: NSRect(x: 16, y: 72, width: frame.w - 32, height: frame.h - 156))
        body = NSTextView(frame: scroll.bounds)
        body.font = .systemFont(ofSize: 15)
        body.delegate = self
        body.setAccessibilityLabel("Body")
        scroll.documentView = body
        [field, button, label, scroll, canvas].forEach { v.addSubview($0!) }
        if ProcessInfo.processInfo.environment["UCU_TEST_REPLAY"] != nil {
            let slider = ReplaySlider(frame: canvas.frame)
            slider.maxValue = 100
            slider.setAccessibilityLabel("Level")
            v.addSubview(slider)
            replaySlider = slider
        }
        window.contentView = v
        window.orderFrontRegardless()
        if ProcessInfo.processInfo.environment["UCU_TEST_SECOND_WINDOW"] != nil { openSecond() }
        dump()
        // With UCU_TEST_FULLSCREEN, full screen, on a desktop of its own, as an app the user
        // keeps that way: their other windows are then on a desktop they are not looking at.
        if ProcessInfo.processInfo.environment["UCU_TEST_FULLSCREEN"] != nil {
            window.styleMask.insert(.resizable)
            window.collectionBehavior.insert(.fullScreenPrimary)
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { [unowned self] in window.toggleFullScreen(nil) }
        }
        // With UCU_TEST_OTHER_SPACE, moved onto a desktop the user is not looking at.
        if ProcessInfo.processInfo.environment["UCU_TEST_OTHER_SPACE"] != nil {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { [unowned self] in if !moveToOtherSpace(window) { exit(3) } }
        }
    }

    // With UCU_TEST_SECOND_WINDOW: another window of the app below the first, with a field
    // and a password field of its own, where the app has its focus.
    func openSecond() {
        let w = makeWindow(frame.x, frame.y + frame.h + 40, frame.w, 120, [.titled])
        w.title = "EvalSecond"
        let v = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: 120))
        second = NSTextField(frame: NSRect(x: 16, y: 50, width: 220, height: 28))
        second!.placeholderString = "Second"
        second!.delegate = self
        v.addSubview(second!)
        secret = NSSecureTextField(frame: NSRect(x: 250, y: 50, width: 160, height: 28))
        secret!.placeholderString = "Secret"
        secret!.delegate = self
        v.addSubview(secret!)
        w.contentView = v
        w.orderFrontRegardless()
        secondWindow = w
    }

    // A panel over the window, as an app asks for a file.
    @objc func openPanel() {
        let f = window.frame
        let panel = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 300, height: 140), styleMask: [.titled], backing: .buffered, defer: false)
        panel.title = "Choose"
        panel.isReleasedWhenClosed = false
        let done = NSButton(title: "Done", target: self, action: #selector(closePanel))
        done.frame = NSRect(x: 110, y: 20, width: 80, height: 32)
        panel.contentView?.addSubview(done)
        panel.setFrameOrigin(NSPoint(x: f.midX - 150, y: f.midY - 70))
        panel.makeKeyAndOrderFront(nil)
        // With UCU_TEST_PANEL_OTHER_SPACE, both go to a desktop the user is not looking at.
        if ProcessInfo.processInfo.environment["UCU_TEST_PANEL_OTHER_SPACE"] != nil {
            if !moveToOtherSpace(window) || !moveToOtherSpace(panel) { exit(3) }
            panel.setFrameOrigin(NSPoint(x: window.frame.midX - 150, y: window.frame.midY - 70))
        }
        self.panel = panel
        dump()
    }

    // The system's save panel as a sheet of the window, in the folder of the state file.
    @objc func saveSheet() {
        let save = NSSavePanel()
        save.directoryURL = URL(fileURLWithPath: statePath).deletingLastPathComponent()
        save.nameFieldStringValue = "draft.txt"
        save.prompt = "Keep"
        save.beginSheetModal(for: window) { [unowned self] answer in
            if answer == .OK, let url = save.url { try? body.string.write(to: url, atomically: true, encoding: .utf8) }
        }
    }

    @objc func closePanel() {
        panel?.close()
        panel = nil
        dump()
    }

    // Like an app raising a dialog: it brings itself forward a moment after an action.
    @objc func comeForward() {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { NSApp.activate(ignoringOtherApps: true) }
    }

    @objc func comeForwardTwice() {
        comeForward()
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.7) { NSApp.activate(ignoringOtherApps: true) }
    }

    @objc func deleteItem() {
        count -= 1
        label.stringValue = "count=\(count)"
        dump()
    }

    @objc func add() {
        count += 1
        replaySlider?.reportsValue = false
        label.stringValue = "count=\(count)"
        dump()
    }

    func controlTextDidChange(_ n: Notification) { dump() }
    func textDidChange(_ n: Notification) { dump() }
}

let app = NSApplication.shared
let delegate = Delegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
