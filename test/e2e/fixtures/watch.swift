// Oracle for "the user keeps their focus" and the 8 zero-disturbance sentinel checks:
// logs as JSON lines every app activation, keyboard focus change (AXFocusedApplication),
// input source switch, real pointer move, clipboard changeCount change, active Space
// switch, window Z-order raise above the user's front window, and unexpected popup window
// on the user's frontmost app. Runs until terminated or until its parent exits.
// Argument: <log path>.
import AppKit
import ApplicationServices
import Carbon
import Quartz

let path = CommandLine.arguments[1]
FileManager.default.createFile(atPath: path, contents: nil)
let out = FileHandle(forWritingAtPath: path)!

func log(_ d: [String: Any]) {
    var d = d
    d["t"] = Date().timeIntervalSince1970
    out.write(try! JSONSerialization.data(withJSONObject: d))
    out.write("\n".data(using: .utf8)!)
}

func focusedPID() -> Int32 {
    let system = AXUIElementCreateSystemWide()
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(system, kAXFocusedApplicationAttribute as CFString, &value) == .success,
          let app = value else { return 0 }
    var pid: pid_t = 0
    AXUIElementGetPid(app as! AXUIElement, &pid)
    return pid
}

func inputSource() -> String {
    let source = TISCopyCurrentKeyboardInputSource().takeRetainedValue()
    guard let id = TISGetInputSourceProperty(source, kTISPropertyInputSourceID) else { return "" }
    return Unmanaged<CFString>.fromOpaque(id).takeUnretainedValue() as String
}

struct WinSnap {
    let wid: Int
    let pid: Int32
    let layer: Int
}

func visibleNormalWindows() -> [WinSnap] {
    guard let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] else {
        return []
    }
    var snaps: [WinSnap] = []
    for w in list {
        let layer = (w[kCGWindowLayer as String] as? Int) ?? -1
        if layer != 0 && layer != Int(kCGModalPanelWindowLevel) { continue }
        let alpha = (w[kCGWindowAlpha as String] as? Double) ?? 1.0
        if alpha <= 0.05 { continue }
        guard let wid = w[kCGWindowNumber as String] as? Int,
              let pid = w[kCGWindowOwnerPID as String] as? Int32,
              let bounds = w[kCGWindowBounds as String] as? [String: Any],
              let bw = bounds["Width"] as? Double, let bh = bounds["Height"] as? Double,
              bw >= 40 && bh >= 40 else { continue }
        snaps.append(WinSnap(wid: wid, pid: pid, layer: layer))
    }
    return snaps
}

let front = NSWorkspace.shared.frontmostApplication
var currentFrontPID: Int32 = front?.processIdentifier ?? 0
var lastMouse = CGEvent(source: nil)!.location
var lastClip = NSPasteboard.general.changeCount
var lastFrontWid: Int = visibleNormalWindows().first(where: { $0.pid == currentFrontPID })?.wid ?? 0
var userAppWids = Set(visibleNormalWindows().filter { $0.pid == currentFrontPID }.map { $0.wid })
var lastAboveFront = Set<Int>()

log([
    "ev": "start",
    "front": currentFrontPID,
    "focus": focusedPID(),
    "source": inputSource(),
    "x": lastMouse.x,
    "y": lastMouse.y,
    "clip": lastClip,
])

var lastSource = inputSource()
DistributedNotificationCenter.default().addObserver(
    forName: NSNotification.Name(kTISNotifySelectedKeyboardInputSourceChanged as String), object: nil, queue: .main
) { _ in
    let s = inputSource()
    if s != lastSource {
        lastSource = s
        log(["ev": "input_source", "id": s])
    }
}

NSWorkspace.shared.notificationCenter.addObserver(forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main) { n in
    let a = n.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication
    let pid = a?.processIdentifier ?? 0
    currentFrontPID = pid
    let wins = visibleNormalWindows()
    lastFrontWid = wins.first(where: { $0.pid == pid })?.wid ?? 0
    userAppWids = Set(wins.filter { $0.pid == pid }.map { $0.wid })
    lastAboveFront.removeAll()
    log(["ev": "activate", "pid": pid, "name": a?.localizedName ?? ""])
}

NSWorkspace.shared.notificationCenter.addObserver(forName: NSWorkspace.activeSpaceDidChangeNotification, object: nil, queue: .main) { _ in
    log(["ev": "space"])
}

var lastFocus = focusedPID()
Timer.scheduledTimer(withTimeInterval: 0.01, repeats: true) { _ in
    let p = CGEvent(source: nil)!.location
    if p != lastMouse {
        lastMouse = p
        log(["ev": "mouse", "x": p.x, "y": p.y])
    }
}
Timer.scheduledTimer(withTimeInterval: 0.02, repeats: true) { _ in
    let f = focusedPID()
    if f != lastFocus && f != 0 {
        lastFocus = f
        log(["ev": "focus", "pid": f])
    }
}
Timer.scheduledTimer(withTimeInterval: 0.05, repeats: true) { _ in
    let clip = NSPasteboard.general.changeCount
    if clip != lastClip {
        lastClip = clip
        log(["ev": "clipboard", "count": clip])
    }
    let wins = visibleNormalWindows()
    if currentFrontPID != 0 {
        // Track unexpected new windows/dialogs on the user's frontmost app.
        let nowUserWids = Set(wins.filter { $0.pid == currentFrontPID }.map { $0.wid })
        for wid in nowUserWids.subtracting(userAppWids) {
            log(["ev": "user_popup", "pid": currentFrontPID, "wid": wid])
        }
        userAppWids = nowUserWids

        // Detect any other process raising a normal window above the user's frontmost window.
        if lastFrontWid != 0, let idx = wins.firstIndex(where: { $0.wid == lastFrontWid }) {
            var above = Set<Int>()
            for i in 0..<idx {
                let w = wins[i]
                if w.pid != currentFrontPID && w.layer == 0 {
                    above.insert(w.wid)
                    if !lastAboveFront.contains(w.wid) {
                        log(["ev": "zorder", "pid": w.pid, "wid": w.wid, "over_pid": currentFrontPID])
                    }
                }
            }
            lastAboveFront = above
        }
    }
}
let parent = getppid()
Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { _ in
    if getppid() != parent { exit(0) }
}
RunLoop.main.run()
