// Presses Escape three times as real keyboard input, the way a user pauses agents. The keys
// go to this helper's own small window, which ignores them, so no app plays its alert sound;
// they carry no modifier, whatever state earlier input left.
import AppKit

final class Sink: NSView {
    override var acceptsFirstResponder: Bool { true }
    override func keyDown(with event: NSEvent) {}
    override func keyUp(with event: NSEvent) {}
}

let app = NSApplication.shared
app.setActivationPolicy(.regular)
let window = NSWindow(contentRect: NSRect(x: 60, y: 60, width: 180, height: 60), styleMask: [.titled], backing: .buffered, defer: false)
let sink = Sink(frame: NSRect(x: 0, y: 0, width: 180, height: 60))
window.contentView = sink
window.title = "UcuEsc"
window.makeKeyAndOrderFront(nil)
window.makeFirstResponder(sink)
app.activate(ignoringOtherApps: true)
DispatchQueue.main.asyncAfter(deadline: .now() + 0.6) {
    for _ in 0..<3 {
        for down in [true, false] {
            let e = CGEvent(keyboardEventSource: nil, virtualKey: 53, keyDown: down)!
            e.flags = []
            e.post(tap: .cghidEventTap)
            usleep(30_000)
        }
        usleep(120_000)
    }
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { exit(0) }
}
app.run()
