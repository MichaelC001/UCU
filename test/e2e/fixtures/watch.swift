// Oracle for "the user keeps their focus": logs, as JSON lines, every app activation,
// every change of the app holding keyboard focus (system-wide AXFocusedApplication),
// every change of the selected input source, and every movement of the real pointer.
// Runs until terminated, or until the test that started it is gone (a test killed from
// outside never reaches its cleanup). Argument: <log path>.
import AppKit
import ApplicationServices
import Carbon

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

let front = NSWorkspace.shared.frontmostApplication
log(["ev": "start", "front": front?.processIdentifier ?? 0, "focus": focusedPID(), "source": inputSource()])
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
    log(["ev": "activate", "pid": a?.processIdentifier ?? 0, "name": a?.localizedName ?? ""])
}
var lastFocus = focusedPID()
var lastMouse = CGEvent(source: nil)!.location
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
let parent = getppid()
Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { _ in
    if getppid() != parent { exit(0) }
}
RunLoop.main.run()
