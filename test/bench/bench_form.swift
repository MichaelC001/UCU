// Background AppKit form fixture for UCU speed benchmarks.
// Never activates or takes focus (orderBack); mirrors form state to JSON as ground truth.
// Arguments: <state.json> <x> <y> <w> <h>
import AppKit

let args = CommandLine.arguments
let statePath = args[1]
let frame = (x: Double(args[2])!, y: Double(args[3])!, w: Double(args[4])!, h: Double(args[5])!)

func makeWindow(_ x: Double, _ y: Double, _ w: Double, _ h: Double, _ style: NSWindow.StyleMask) -> NSWindow {
    let mainH = NSScreen.screens[0].frame.height
    let rect = NSRect(x: x, y: mainH - y - h, width: w, height: h)
    let win = NSWindow(contentRect: rect, styleMask: style, backing: .buffered, defer: false)
    win.isReleasedWhenClosed = false
    return win
}

final class Delegate: NSObject, NSApplicationDelegate, NSTextFieldDelegate, NSTextViewDelegate {
    var window: NSWindow!
    var nameField: NSTextField!
    var ageField: NSTextField!
    var phoneField: NSTextField!
    var emailField: NSTextField!
    var cityField: NSTextField!
    var campPopup: NSPopUpButton!
    var busCheck: NSButton!
    var photoCheck: NSButton!
    var notesView: NSTextView!
    var statusLabel: NSTextField!
    var submitted = false

    func dump() {
        let state: [String: Any] = [
            "name": nameField.stringValue,
            "age": ageField.stringValue,
            "phone": phoneField.stringValue,
            "email": emailField.stringValue,
            "city": cityField.stringValue,
            "camp": campPopup.titleOfSelectedItem ?? "",
            "bus": busCheck.state == .on,
            "photo": photoCheck.state == .on,
            "notes": notesView.string,
            "submitted": submitted,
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

        window = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled, .resizable, .miniaturizable])
        window.title = "BenchForm"
        let v = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: frame.h))

        func addField(_ label: String, _ placeholder: String, _ y: CGFloat, _ initial: String = "") -> NSTextField {
            let lbl = NSTextField(labelWithString: label)
            lbl.frame = NSRect(x: 16, y: y + 2, width: 90, height: 22)
            let tf = NSTextField(frame: NSRect(x: 112, y: y, width: frame.w - 132, height: 26))
            tf.placeholderString = placeholder
            tf.stringValue = initial
            tf.setAccessibilityLabel(label)
            tf.delegate = self
            v.addSubview(lbl)
            v.addSubview(tf)
            return tf
        }

        var y = frame.h - 48
        nameField = addField("Name", "Name", y, "周宁"); y -= 36
        ageField = addField("Age", "Age", y); y -= 36
        phoneField = addField("Phone", "Phone", y); y -= 36
        emailField = addField("Email", "Email", y); y -= 36
        cityField = addField("City", "City", y); y -= 38

        let campLbl = NSTextField(labelWithString: "Camp")
        campLbl.frame = NSRect(x: 16, y: y + 2, width: 90, height: 22)
        campPopup = NSPopUpButton(frame: NSRect(x: 112, y: y, width: 200, height: 26), pullsDown: false)
        campPopup.addItems(withTitles: ["Select", "Beach", "Forest", "Mountain"])
        campPopup.setAccessibilityLabel("Camp")
        campPopup.target = self
        campPopup.action = #selector(changed)
        v.addSubview(campLbl)
        v.addSubview(campPopup)
        y -= 34

        busCheck = NSButton(checkboxWithTitle: "Need Bus", target: self, action: #selector(changed))
        busCheck.frame = NSRect(x: 112, y: y, width: 130, height: 24)
        photoCheck = NSButton(checkboxWithTitle: "Allow Photo", target: self, action: #selector(changed))
        photoCheck.frame = NSRect(x: 250, y: y, width: 130, height: 24)
        photoCheck.state = .on
        v.addSubview(busCheck)
        v.addSubview(photoCheck)
        y -= 92

        let notesLbl = NSTextField(labelWithString: "Notes")
        notesLbl.frame = NSRect(x: 16, y: y + 60, width: 90, height: 22)
        let scroll = NSScrollView(frame: NSRect(x: 112, y: y, width: frame.w - 132, height: 80))
        notesView = NSTextView(frame: scroll.bounds)
        notesView.font = .systemFont(ofSize: 14)
        notesView.delegate = self
        notesView.setAccessibilityLabel("Notes")
        scroll.documentView = notesView
        v.addSubview(notesLbl)
        v.addSubview(scroll)
        y -= 44

        let submit = NSButton(title: "Submit Form", target: self, action: #selector(onSubmit))
        submit.frame = NSRect(x: 112, y: y, width: 130, height: 32)
        statusLabel = NSTextField(labelWithString: "status=draft")
        statusLabel.frame = NSRect(x: 256, y: y + 4, width: 220, height: 24)
        v.addSubview(submit)
        v.addSubview(statusLabel)

        window.contentView = v
        window.orderBack(nil)
        dump()
    }

    @objc func changed() { dump() }
    @objc func onSubmit() {
        submitted = true
        statusLabel.stringValue = "status=submitted:\(nameField.stringValue)"
        dump()
    }
    func controlTextDidChange(_ n: Notification) { dump() }
    func controlTextDidEndEditing(_ n: Notification) { dump() }
    func textDidChange(_ n: Notification) { dump() }
}

let app = NSApplication.shared
app.setActivationPolicy(.regular)
let delegate = Delegate()
app.delegate = delegate
app.run()
