// A stand-in for the system's password dialog: it takes a known password. Usage:
// UcuPassDialog <right password> <file to write how it ended>
import AppKit

let args = CommandLine.arguments
final class Dialog: NSObject {
    let field = NSSecureTextField(frame: NSRect(x: 20, y: 60, width: 260, height: 24))
    var okButton: NSButton!
    var cancelButton: NSButton!
    var refusals = 0
    @objc func ok() {
        let entered = field.stringValue
        okButton.isEnabled = false
        cancelButton.isEnabled = false
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) {
            if entered == args[1] { self.end("accepted") }
            self.field.stringValue = ""
            self.refusals += 1
            try? "refused \(self.refusals)".write(toFile: args[2], atomically: true, encoding: .utf8)
            // With UCU_TEST_STUCK=<s> it answers nothing for s seconds after a wrong password.
            if let s = ProcessInfo.processInfo.environment["UCU_TEST_STUCK"], let secs = Double(s) { Thread.sleep(forTimeInterval: secs) }
            self.okButton.isEnabled = true
            self.cancelButton.isEnabled = true
        }
    }
    @objc func cancel() { end("cancelled") }
    func end(_ how: String) {
        try? how.write(toFile: args[2], atomically: true, encoding: .utf8)
        exit(0)
    }
}
let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let dialog = Dialog()
// With UCU_TEST_NO_ELEMENTS it shows no elements, like a password dialog of System Settings.
final class Elementless: NSWindow {
    override func accessibilityChildren() -> [Any]? {
        ProcessInfo.processInfo.environment["UCU_TEST_NO_ELEMENTS"] != nil ? [] : super.accessibilityChildren()
    }
}
let window = Elementless(contentRect: NSRect(x: 40, y: 200, width: 300, height: 180), styleMask: [.titled], backing: .buffered, defer: false)
let text = NSTextField(labelWithString: "UcuPassDialog 想要进行更改。")
text.frame = NSRect(x: 20, y: 150, width: 270, height: 20)
let detail = NSTextField(labelWithString: "输入密码允许此操作。")
detail.frame = NSRect(x: 20, y: 126, width: 270, height: 20)
dialog.field.placeholderString = "密码"
let cancel = NSButton(title: "取消", target: dialog, action: #selector(Dialog.cancel))
cancel.frame = NSRect(x: 120, y: 16, width: 70, height: 28)
let ok = NSButton(title: "好", target: dialog, action: #selector(Dialog.ok))
ok.frame = NSRect(x: 200, y: 16, width: 70, height: 28)
dialog.cancelButton = cancel
dialog.okButton = ok
for v in [text, detail, dialog.field, cancel, ok] { window.contentView!.addSubview(v) }
// With UCU_TEST_USE_PASSWORD it first asks for Touch ID: the field comes after "使用密码…".
final class UsePassword: NSObject {
    @objc func show(_ sender: NSButton) {
        sender.isHidden = true
        dialog.field.isHidden = false
        ok.isHidden = false
        detail.stringValue = "输入密码允许此操作。"
    }
}
let usePassword = UsePassword()
if ProcessInfo.processInfo.environment["UCU_TEST_USE_PASSWORD"] != nil {
    dialog.field.isHidden = true
    ok.isHidden = true
    detail.stringValue = "使用触控ID或输入密码。"
    let use = NSButton(title: "使用密码…", target: usePassword, action: #selector(UsePassword.show(_:)))
    use.frame = ok.frame.insetBy(dx: -14, dy: 0)
    window.contentView!.addSubview(use)
}
// With UCU_TEST_NO_PICTURE=<s>, for its first s seconds a plain cover hides what it shows
// (its elements are all there): a picture of it is one colour.
if let s = ProcessInfo.processInfo.environment["UCU_TEST_NO_PICTURE"], let secs = Double(s) {
    window.styleMask = [.borderless]
    window.hasShadow = false
    let cover = NSView(frame: window.contentView!.bounds)
    cover.wantsLayer = true
    cover.layer?.backgroundColor = NSColor.white.cgColor
    window.contentView!.addSubview(cover)
    DispatchQueue.main.asyncAfter(deadline: .now() + secs) { cover.removeFromSuperview() }
}
// With UCU_TEST_GROW=<s> it grows taller after s seconds, as a Touch ID face of System
// Settings does when it turns into a password one.
if let s = ProcessInfo.processInfo.environment["UCU_TEST_GROW"], let secs = Double(s) {
    DispatchQueue.main.asyncAfter(deadline: .now() + secs) {
        var f = window.frame
        f.origin.y -= 80
        f.size.height += 80
        window.setFrame(f, display: true)
    }
}
window.orderFrontRegardless()
// With UCU_TEST_OTHER_SPACE, moved onto a desktop the user is not looking at once running,
// the way an ordinary window stays behind. Exits with status 3 when there is no other.
if ProcessInfo.processInfo.environment["UCU_TEST_OTHER_SPACE"] != nil {
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { if !moveToOtherSpace(window) { exit(3) } }
}
app.run()
