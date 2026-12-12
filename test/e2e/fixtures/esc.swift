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
func press(_ n: Int) {
    if n == 3 { DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { exit(0) }; return }
    for down in [true, false] {
        let e = CGEvent(keyboardEventSource: nil, virtualKey: 53, keyDown: down)!
        e.flags = []
        e.post(tap: .cghidEventTap)
        usleep(30_000)
    }
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.12) { press(n + 1) }
}
// A press within 0.4 s of the switch to another app may not reach the apps that watch the
// keyboard: the first Escape was missing after 277, 325 and 385 ms, and there after 345 ms
// once and always from 424 ms on (macOS 27.2, 2026-12-12).
func pressOnceKey(_ tries: Int) {
    if tries == 0 { print("the helper did not get the keys"); exit(1) }
    if app.isActive && window.isKeyWindow { DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { press(0) }; return }
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { pressOnceKey(tries - 1) }
}
pressOnceKey(200)
app.run()
