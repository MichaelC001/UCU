// Presses a button in another process's windows through accessibility, the way a user
// answers ucu's prompt panels, and prints that window's texts first. Titles match by
// prefix; each argument lists a button's title in every language, separated by "|". A
// choice held behind the "More Options" button (named by its description) is reached by
// pressing that first.
// Usage: press <pid> <button titles> <more-options titles> [seconds to wait]
import ApplicationServices
import Foundation

let args = CommandLine.arguments
let pid = pid_t(args[1])!
let want = args[2].components(separatedBy: "|"), more = args[3].components(separatedBy: "|")
let timeout = args.count > 4 ? Double(args[4])! : 10

func attr(_ e: AXUIElement, _ name: String) -> AnyObject? {
    var v: CFTypeRef?
    return AXUIElementCopyAttributeValue(e, name as CFString, &v) == .success ? v : nil
}

func find(_ e: AXUIElement, _ depth: Int, _ texts: inout [String], _ target: [String]) -> AXUIElement? {
    if depth > 12 { return nil }
    let role = attr(e, "AXRole") as? String ?? ""
    if role == "AXStaticText", let v = attr(e, "AXValue") as? String { texts.append(v) }
    let enabled = attr(e, "AXEnabled") as? Bool ?? true // a panel already answered is fading out
    if role == "AXButton", enabled, let title = attr(e, "AXTitle") as? String, target.contains(where: { title.hasPrefix($0) }) { return e }
    if role == "AXButton", target == more, let d = attr(e, "AXDescription") as? String, more.contains(d) { return e }
    var found: AXUIElement?
    for child in (attr(e, "AXChildren") as? [AXUIElement]) ?? [] {
        if let f = find(child, depth + 1, &texts, target), found == nil { found = f }
    }
    return found
}

let app = AXUIElementCreateApplication(pid)
let deadline = Date().addingTimeInterval(timeout)
while Date() < deadline {
    for window in (attr(app, "AXWindows") as? [AXUIElement]) ?? [] {
        var texts: [String] = []
        if let button = find(window, 0, &texts, want) {
            print(texts.joined(separator: "\n"))
            exit(AXUIElementPerformAction(button, "AXPress" as CFString) == .success ? 0 : 2)
        }
        var ignored: [String] = []
        if let button = find(window, 0, &ignored, more) { _ = AXUIElementPerformAction(button, "AXPress" as CFString) }
    }
    usleep(100_000)
}
var v: CFTypeRef?
let err = AXUIElementCopyAttributeValue(app, "AXWindows" as CFString, &v)
print("no button titled \(args[2]) (windows: AX error \(err.rawValue), \((v as? [AXUIElement])?.count ?? -1) found)")
exit(1)
