// Built into every fixture: a window at a frame given in global points from the top-left,
// created on the screen that holds it, so it opens on that screen's Space.
import AppKit

func makeWindow(_ gx: Double, _ gy: Double, _ gw: Double, _ gh: Double, _ style: NSWindow.StyleMask) -> NSWindow {
    let primaryH = NSScreen.screens[0].frame.height
    let appkit = NSRect(x: gx, y: primaryH - gy - gh, width: gw, height: gh)
    let screen = NSScreen.screens.first { $0.frame.contains(NSPoint(x: appkit.midX, y: appkit.midY)) } ?? NSScreen.screens[0]
    let local = appkit.offsetBy(dx: -screen.frame.minX, dy: -screen.frame.minY)
    return NSWindow(contentRect: local, styleMask: style, backing: .buffered, defer: false, screen: screen)
}

// Moves the window onto a desktop the user is not looking at, without switching desktops:
// an ordinary desktop of a display that shows another desktop or a full-screen app, the way
// a window stays behind one. The window is first placed on that display. False when no
// display has such a desktop.
func moveToOtherSpace(_ window: NSWindow) -> Bool {
    let sky = dlopen("/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight", RTLD_NOW)
    typealias Main = @convention(c) () -> Int32
    typealias Spaces = @convention(c) (Int32) -> Unmanaged<CFArray>
    typealias Move = @convention(c) (Int32, CFArray, UInt64) -> Void
    let conn = unsafeBitCast(dlsym(sky, "SLSMainConnectionID"), to: Main.self)()
    let displays = unsafeBitCast(dlsym(sky, "SLSCopyManagedDisplaySpaces"), to: Spaces.self)(conn).takeRetainedValue() as! [[String: Any]]
    for display in displays {
        let current = (display["Current Space"] as? [String: Any])?["id64"] as? UInt64
        guard let uuid = display["Display Identifier"] as? String,
              let space = (display["Spaces"] as? [[String: Any]] ?? []).first(where: {
                  ($0["type"] as? Int) == 0 && ($0["id64"] as? UInt64) != current
              })?["id64"] as? UInt64,
              let screen = NSScreen.screens.first(where: { screen in
                  guard let n = screen.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? UInt32,
                        let id = CGDisplayCreateUUIDFromDisplayID(n)?.takeRetainedValue() else { return false }
                  return CFUUIDCreateString(nil, id) as String == uuid
              }) else { continue }
        let area = screen.visibleFrame
        window.setFrameOrigin(NSPoint(x: area.minX + 80, y: area.maxY - window.frame.height - 80))
        unsafeBitCast(dlsym(sky, "SLSMoveWindowsToManagedSpace"), to: Move.self)(conn, [window.windowNumber] as CFArray, space)
        return true
    }
    return false
}
