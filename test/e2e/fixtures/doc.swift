// AppKit NSDocument fixture: tests document dirty-marking / autosave after accessibility
// writes and single-line text field editing commit without activating the default button.
// Arguments: <state.json> <doc.txt> <x> <y> <w> <h>
import AppKit

let args = CommandLine.arguments
let statePath = args[1]
let docPath = args[2]
let frame = (x: Double(args[3])!, y: Double(args[4])!, w: Double(args[5])!, h: Double(args[6])!)

final class TestDocument: NSDocument {
    var content = ""
    var textView: NSTextView?

    override class var autosavesInPlace: Bool { true }

    override func data(ofType typeName: String) throws -> Data {
        let s = textView?.string ?? content
        return s.data(using: .utf8) ?? Data()
    }

    override func read(from data: Data, ofType typeName: String) throws {
        content = String(data: data, encoding: .utf8) ?? ""
    }
}

final class Delegate: NSObject, NSApplicationDelegate, NSTextFieldDelegate, NSTextViewDelegate {
    var doc: TestDocument!
    var wc: NSWindowController!
    var window: NSWindow!
    var field: NSTextField!
    var body: NSTextView!
    var fieldChanged = ""
    var fieldCommitted = ""
    var submitClicks = 0
    var secondWindow: NSWindow?
    var secondField: NSTextField?

    func dump() {
        let disk = (try? String(contentsOfFile: docPath, encoding: .utf8)) ?? ""
        let state: [String: Any] = [
            "edited": doc.isDocumentEdited,
            "windowEdited": window.isDocumentEdited,
            "body": body.string,
            "disk": disk,
            "fieldDisplayed": field.stringValue,
            "fieldChanged": fieldChanged,
            "fieldCommitted": fieldCommitted,
            "submitClicks": submitClicks,
            "secondField": secondField?.stringValue ?? "",
        ]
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
        NSApp.mainMenu = menu

        let url = URL(fileURLWithPath: docPath)
        doc = try! TestDocument(contentsOf: url, ofType: "public.plain-text")
        NSDocumentController.shared.addDocument(doc)

        window = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled, .closable, .resizable, .miniaturizable])
        window.title = url.lastPathComponent
        wc = NSWindowController(window: window)
        doc.addWindowController(wc)
        wc.synchronizeWindowTitleWithDocumentName()

        let v = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: frame.h))

        field = NSTextField(frame: NSRect(x: 16, y: frame.h - 64, width: 220, height: 28))
        field.placeholderString = "BoundField"
        field.stringValue = "initial"
        field.delegate = self

        let submit = NSButton(title: "Submit", target: self, action: #selector(onSubmit))
        submit.keyEquivalent = "\r"
        submit.frame = NSRect(x: 250, y: frame.h - 66, width: 90, height: 32)

        let scroll = NSScrollView(frame: NSRect(x: 16, y: 16, width: frame.w - 32, height: frame.h - 96))
        body = NSTextView(frame: scroll.bounds)
        body.font = .systemFont(ofSize: 15)
        body.allowsUndo = true
        body.string = doc.content
        body.delegate = self
        body.setAccessibilityLabel("DocBody")
        doc.textView = body
        scroll.documentView = body

        [field, submit, scroll].forEach { v.addSubview($0!) }
        window.contentView = v
        window.orderFrontRegardless()

        if ProcessInfo.processInfo.environment["UCU_TEST_SECOND_DOC"] != nil {
            let w2 = makeWindow(frame.x, frame.y + frame.h + 30, frame.w, 120, [.titled])
            w2.title = "OtherDocWindow"
            let v2 = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: 120))
            let f2 = NSTextField(frame: NSRect(x: 16, y: 46, width: 220, height: 28))
            f2.placeholderString = "OtherField"
            f2.stringValue = "untouched"
            v2.addSubview(f2)
            w2.contentView = v2
            w2.orderFrontRegardless()
            secondWindow = w2
            secondField = f2
        }

        Timer.scheduledTimer(withTimeInterval: 0.2, repeats: true) { [weak self] _ in self?.dump() }
        dump()
    }

    @objc func onSubmit() {
        submitClicks += 1
        dump()
    }

    func undoManager(for view: NSTextView) -> UndoManager? {
        return doc.undoManager
    }

    func controlTextDidChange(_ n: Notification) {
        fieldChanged = field.stringValue
        dump()
    }

    func controlTextDidEndEditing(_ n: Notification) {
        fieldCommitted = field.stringValue
        dump()
    }

    func textDidChange(_ n: Notification) {
        dump()
    }
}

let app = NSApplication.shared
let delegate = Delegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
