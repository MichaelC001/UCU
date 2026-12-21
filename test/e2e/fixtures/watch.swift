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
    let owner: String
    let title: String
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
        let owner = (w[kCGWindowOwnerName as String] as? String) ?? ""
        let title = (w[kCGWindowName as String] as? String) ?? ""
        snaps.append(WinSnap(wid: wid, pid: pid, layer: layer, owner: owner, title: title))
    }
    return snaps
}

let front = NSWorkspace.shared.frontmostApplication
var currentFrontPID: Int32 = front?.processIdentifier ?? 0
var lastMouse = CGEvent(source: nil)!.location
var lastClip = NSPasteboard.general.changeCount
var lastFrontWid: Int = visibleNormalWindows().first(where: { $0.pid == currentFrontPID })?.wid ?? 0
var userAppWids = Set(visibleNormalWindows().filter { $0.pid == currentFrontPID }.map { $0.wid })
var lastBelowFront: Set<Int> = {
    let wins = visibleNormalWindows()
    guard lastFrontWid != 0, let idx = wins.firstIndex(where: { $0.wid == lastFrontWid }) else { return [] }
    return Set(wins.enumerated().compactMap { i, w in (i > idx && w.pid != currentFrontPID && w.layer == 0) ? w.wid : nil })
}()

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

let ignoredSystemOverlays: Set<String> = [
    "com.apple.UserNotificationCenter",
    "com.apple.notificationcenterui",
    "com.apple.controlcenter",
]

NSWorkspace.shared.notificationCenter.addObserver(forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main) { n in
    let a = n.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication
    let pid = a?.processIdentifier ?? 0
    if let bid = a?.bundleIdentifier, ignoredSystemOverlays.contains(bid) {
        return
    }
    currentFrontPID = pid
    let wins = visibleNormalWindows()
    lastFrontWid = wins.first(where: { $0.pid == pid })?.wid ?? 0
    userAppWids = Set(wins.filter { $0.pid == pid }.map { $0.wid })
    if lastFrontWid != 0, let idx = wins.firstIndex(where: { $0.wid == lastFrontWid }) {
        lastBelowFront = Set(wins.enumerated().compactMap { i, w in (i > idx && w.pid != pid && w.layer == 0) ? w.wid : nil })
    } else {
        lastBelowFront.removeAll()
    }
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
        let nowUserWins = wins.filter { $0.pid == currentFrontPID }
        let nowUserWids = Set(nowUserWins.map { $0.wid })
        for w in nowUserWins where !userAppWids.contains(w.wid) {
            log(["ev": "user_popup", "pid": currentFrontPID, "wid": w.wid, "owner": w.owner, "title": w.title])
        }
        userAppWids = nowUserWids

        // Detect any existing background window of another process raising from below
        // the user's frontmost window to above it (true Z-order raise).
        if lastFrontWid != 0, let idx = wins.firstIndex(where: { $0.wid == lastFrontWid }) {
            var below = Set<Int>()
            for (i, w) in wins.enumerated() where w.pid != currentFrontPID && w.layer == 0 {
                if i < idx {
                    if lastBelowFront.contains(w.wid) {
                        log(["ev": "zorder", "pid": w.pid, "wid": w.wid, "over_pid": currentFrontPID])
                    }
                } else if i > idx {
                    below.insert(w.wid)
                }
            }
            lastBelowFront = below
        }
    }
}
let parent = getppid()
Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { _ in
    if getppid() != parent { exit(0) }
}
RunLoop.main.run()
