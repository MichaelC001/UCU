// AppKit fixture: one closable window that comes back, without the app coming forward,
// when the app is asked to reopen (what a click on its Dock icon asks).
// Arguments: <x> <y> (global top-left).
import AppKit

final class Delegate: NSObject, NSApplicationDelegate {
    var window: NSWindow!
    func applicationDidFinishLaunching(_ n: Notification) {
        let a = CommandLine.arguments
        window = makeWindow(Double(a[1])!, Double(a[2])!, 260, 120, [.titled, .closable])
        window.title = "EvalReopen"
        window.isReleasedWhenClosed = false
        let button = NSButton(title: "Hello", target: nil, action: nil)
        button.frame = NSRect(x: 80, y: 40, width: 100, height: 32)
        window.contentView?.addSubview(button)
        window.orderFrontRegardless()
    }
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        if !flag { window.orderFrontRegardless() }
        return false
    }
}

let app = NSApplication.shared
let delegate = Delegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
