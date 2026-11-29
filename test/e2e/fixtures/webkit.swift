// WebKit fixture: one window with a WKWebView showing the shared web page, so the web
// tests run on Safari's engine without opening Safari or touching its data.
// Arguments: <url> <x> <y> <w> <h>, a global top-left frame.
import AppKit
import WebKit

let args = CommandLine.arguments
let url = URL(string: args[1])!
let frame = (x: Double(args[2])!, y: Double(args[3])!, w: Double(args[4])!, h: Double(args[5])!)

final class Delegate: NSObject, NSApplicationDelegate {
    var window: NSWindow!

    func applicationDidFinishLaunching(_ n: Notification) {
        window = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled, .resizable])
        window.title = "EvalWebKit"
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: frame.w, height: frame.h))
        web.autoresizingMask = [.width, .height]
        window.contentView = web
        web.load(URLRequest(url: url))
        window.orderFrontRegardless()
    }
}

let app = NSApplication.shared
let delegate = Delegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
