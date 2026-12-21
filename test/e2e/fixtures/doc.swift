// AppKit NSDocument fixture: tests document dirty-marking / autosave after accessibility
// writes and single-line text field editing commit, including max-length rejection,
// auto-formatting fields, validation refusing end-editing, and multi-window isolation.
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

final class MaxLengthFormatter: Formatter {
    let maxLen: Int
    init(_ n: Int) { self.maxLen = n; super.init() }
    required init?(coder: NSCoder) { fatalError() }
    override func string(for obj: Any?) -> String? { obj as? String }
    override func getObjectValue(_ obj: AutoreleasingUnsafeMutablePointer<AnyObject?>?, for string: String, errorDescription error: AutoreleasingUnsafeMutablePointer<NSString?>?) -> Bool {
        obj?.pointee = string as NSString
        return true
    }
    override func isPartialStringValid(_ partialString: String, newEditingString newString: AutoreleasingUnsafeMutablePointer<NSString?>?, errorDescription error: AutoreleasingUnsafeMutablePointer<NSString?>?) -> Bool {
        return partialString.count <= maxLen
    }
}

final class TrackingTextField: NSTextField {
    var axValueWrites = 0
    override func setAccessibilityValue(_ value: Any?) {
        axValueWrites += 1
        super.setAccessibilityValue(value)
    }
}

final class Delegate: NSObject, NSApplicationDelegate, NSTextFieldDelegate, NSTextViewDelegate {
    var doc: TestDocument!
    var wc: NSWindowController!
    var window: NSWindow!
    var field: NSTextField!
    var max5Field: TrackingTextField!
    var formattedField: TrackingTextField!
    var validatedField: TrackingTextField!
    var body: NSTextView!
    var fieldChanged = ""
    var fieldCommitted = ""
    var validatedCommitted = "valid"
    var validatedEndRefusals = 0
    var validatedRefusedValue = ""
    var submitClicks = 0
    var secondWindow: NSWindow?
    var secondField: NSTextField?
    var secondFieldEvents = 0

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
            "max5": max5Field.stringValue,
            "formatted": formattedField.stringValue,
            "formattedAXWrites": formattedField.axValueWrites,
            "validated": validatedField.stringValue,
            "validatedCommitted": validatedCommitted,
            "validatedEndRefusals": validatedEndRefusals,
            "validatedRefusedValue": validatedRefusedValue,
            "validatedAXWrites": validatedField.axValueWrites,
            "submitClicks": submitClicks,
            "secondField": secondField?.stringValue ?? "",
            "secondFieldEvents": secondFieldEvents,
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

        let untitled = ProcessInfo.processInfo.environment["UCU_TEST_UNTITLED_DOC"] != nil
        if untitled {
            doc = TestDocument()
            doc.content = (try? String(contentsOfFile: docPath, encoding: .utf8)) ?? ""
        } else {
            let url = URL(fileURLWithPath: docPath)
            doc = try! TestDocument(contentsOf: url, ofType: "public.plain-text")
        }
        NSDocumentController.shared.addDocument(doc)

        window = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled, .closable, .resizable, .miniaturizable])
        window.title = untitled ? "Untitled" : URL(fileURLWithPath: docPath).lastPathComponent
        wc = NSWindowController(window: window)
        doc.addWindowController(wc)
        wc.synchronizeWindowTitleWithDocumentName()

        let v = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: frame.h))

        field = NSTextField(frame: NSRect(x: 16, y: frame.h - 56, width: 200, height: 26))
        field.placeholderString = "BoundField"
        field.stringValue = "initial"
        field.delegate = self

        let submit = NSButton(title: "Submit", target: self, action: #selector(onSubmit))
        submit.keyEquivalent = "\r"
        submit.frame = NSRect(x: 226, y: frame.h - 58, width: 84, height: 30)

        max5Field = TrackingTextField(frame: NSRect(x: 320, y: frame.h - 56, width: 120, height: 26))
        max5Field.placeholderString = "Max5"
        max5Field.formatter = MaxLengthFormatter(5)
        max5Field.stringValue = "abcde"
        max5Field.delegate = self

        formattedField = TrackingTextField(frame: NSRect(x: 16, y: frame.h - 90, width: 200, height: 26))
        formattedField.placeholderString = "Formatted"
        formattedField.stringValue = ""
        formattedField.delegate = self

        validatedField = TrackingTextField(frame: NSRect(x: 226, y: frame.h - 90, width: 214, height: 26))
        validatedField.placeholderString = "Validated"
        validatedField.stringValue = "valid"
        validatedField.delegate = self

        let scroll = NSScrollView(frame: NSRect(x: 16, y: 16, width: frame.w - 32, height: frame.h - 118))
        body = NSTextView(frame: scroll.bounds)
        body.font = .systemFont(ofSize: 15)
        body.allowsUndo = true
        body.string = doc.content
        body.delegate = self
        body.setAccessibilityLabel("DocBody")
        doc.textView = body
        scroll.documentView = body

        [field, submit, max5Field, formattedField, validatedField, scroll].forEach { v.addSubview($0!) }
        window.contentView = v
        window.orderFrontRegardless()

        if ProcessInfo.processInfo.environment["UCU_TEST_SECOND_DOC"] != nil {
            let w2 = makeWindow(frame.x, frame.y + frame.h + 30, frame.w, 120, [.titled])
            w2.title = "OtherDocWindow"
            let v2 = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: 120))
            let f2 = NSTextField(frame: NSRect(x: 16, y: 46, width: 220, height: 28))
            f2.placeholderString = "OtherField"
            f2.stringValue = "untouched"
            f2.delegate = self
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
        guard let tf = n.object as? NSTextField else { return }
        if tf === field {
            fieldChanged = field.stringValue
        } else if tf === secondField {
            secondFieldEvents += 1
        } else if tf === formattedField {
            // Reformat 4-digit numbers into "1,234" to simulate masked/formatted inputs.
            let raw = tf.stringValue
            if raw == "1234" {
                tf.stringValue = "1,234"
                tf.currentEditor()?.string = "1,234"
            }
        }
        dump()
    }

    func control(_ control: NSControl, textShouldEndEditing fieldEditor: NSText) -> Bool {
        if control === validatedField && fieldEditor.string == "bad" {
            validatedEndRefusals += 1
            validatedRefusedValue = fieldEditor.string
            dump()
            return false
        }
        return true
    }

    func controlTextDidEndEditing(_ n: Notification) {
        guard let tf = n.object as? NSTextField else { return }
        if tf === field {
            fieldCommitted = field.stringValue
        } else if tf === validatedField {
            validatedCommitted = validatedField.stringValue
        } else if tf === secondField {
            secondFieldEvents += 1
        }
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
