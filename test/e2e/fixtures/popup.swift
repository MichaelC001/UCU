// AppKit popup fixture: tests (1) silent type-ahead selection on a covered NSPopUpButton
// without opening its menu, and (2) unowned popup window host resolution for an NSPopover
// whose window sits on a popup layer outside normal AXWindows.
// Arguments: <state.json> <x> <y> <w> <h>
import AppKit

let args = CommandLine.arguments
let statePath = args[1]
let frame = (x: Double(args[2])!, y: Double(args[3])!, w: Double(args[4])!, h: Double(args[5])!)

final class Delegate: NSObject, NSApplicationDelegate {
    var window: NSWindow!
    var popup: NSPopUpButton!
    var popoverBtn: NSButton!
    var popover: NSPopover?
    var menuOpens = 0
    var popoverActionClicks = 0

    func dump() {
        let popWid = popover?.contentViewController?.view.window?.windowNumber ?? 0
        let state: [String: Any] = [
            "mainWid": window?.windowNumber ?? 0,
            "selected": popup?.titleOfSelectedItem ?? "",
            "menuOpens": menuOpens,
            "popoverWid": popWid,
            "popoverOpen": popover?.isShown ?? false,
            "popoverActionClicks": popoverActionClicks,
        ]
        try? JSONSerialization.data(withJSONObject: state).write(to: URL(fileURLWithPath: statePath))
    }

    func applicationDidFinishLaunching(_ n: Notification) {
        NotificationCenter.default.addObserver(forName: NSMenu.didBeginTrackingNotification, object: nil, queue: .main) { [weak self] _ in
            self?.menuOpens += 1
            self?.dump()
        }

        window = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled, .closable])
        window.title = "EvalPopup"
        let v = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: frame.h))

        popup = NSPopUpButton(frame: NSRect(x: 20, y: frame.h - 70, width: 240, height: 32), pullsDown: false)
        popup.setAccessibilityLabel("Fruit")
        popup.addItems(withTitles: ["Alpha", "Banana", "Cherry", "Delta"])
        popup.selectItem(at: 0)
        popup.target = self
        popup.action = #selector(onSelect)

        popoverBtn = NSButton(title: "Show Popover", target: self, action: #selector(showPopover))
        popoverBtn.frame = NSRect(x: 20, y: 24, width: 140, height: 32)

        v.addSubview(popup)
        v.addSubview(popoverBtn)
        window.contentView = v
        window.orderFrontRegardless()
        dump()
    }

    @objc func onSelect() { dump() }

    @objc func showPopover() {
        let vc = NSViewController()
        let pv = NSView(frame: NSRect(x: 0, y: 0, width: 220, height: 90))
        let lbl = NSTextField(labelWithString: "Popover Content")
        lbl.frame = NSRect(x: 16, y: 52, width: 180, height: 22)
        let btn = NSButton(title: "Apply Popover", target: self, action: #selector(onPopoverAction))
        btn.frame = NSRect(x: 16, y: 14, width: 140, height: 30)
        pv.addSubview(lbl)
        pv.addSubview(btn)
        vc.view = pv

        let p = NSPopover()
        p.contentViewController = vc
        p.behavior = .applicationDefined
        p.show(relativeTo: popoverBtn.bounds, of: popoverBtn, preferredEdge: .maxY)
        popover = p
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [weak self] in self?.dump() }
    }

    @objc func onPopoverAction() {
        popoverActionClicks += 1
        dump()
    }
}

let app = NSApplication.shared
let delegate = Delegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
