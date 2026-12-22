// AppKit popup fixture: tests (1) silent type-ahead selection on a covered NSPopUpButton
// without opening its menu, and (2) unowned popup window host resolution for an NSPopover
// whose window sits on a popup layer outside normal AXWindows.
// Arguments: <state.json> <x> <y> <w> <h>
import AppKit

let args = CommandLine.arguments
let statePath = args[1]
let frame = (x: Double(args[2])!, y: Double(args[3])!, w: Double(args[4])!, h: Double(args[5])!)
let extraArgs = Set(args.dropFirst(6))
let stickyFieldMode = extraArgs.contains("--sticky-field")
let floatingPopoverMode = extraArgs.contains("--floating-popover")

final class StickyWindow: NSWindow {
    var lockedField: NSTextField?
    override func makeFirstResponder(_ responder: NSResponder?) -> Bool {
        if let tf = lockedField, let ed = tf.currentEditor(), firstResponder === ed {
            if responder !== ed && responder !== tf {
                return false
            }
        }
        return super.makeFirstResponder(responder)
    }
}

final class FallbackTrackingPopUpButton: NSPopUpButton {
    var suppressMenuOpen = false
    var onFallbackPress: (() -> Void)?
    override func accessibilityPerformPress() -> Bool {
        if suppressMenuOpen {
            onFallbackPress?()
            return false
        }
        return super.accessibilityPerformPress()
    }
}

final class Delegate: NSObject, NSApplicationDelegate, NSTextFieldDelegate, NSWindowDelegate {
    var window: StickyWindow!
    var popup: FallbackTrackingPopUpButton!
    var stickyField: NSTextField?
    var popoverBtn: NSButton!
    var popover: NSPopover?
    var menuOpens = 0
    var fallbackPresses = 0
    var popoverActionClicks = 0
    var mainClosed = false

    func dump() {
        let popWid = popover?.contentViewController?.view.window?.windowNumber ?? 0
        let fr = window?.firstResponder.map { String(describing: type(of: $0)) } ?? ""
        let stickyVal = stickyField?.currentEditor()?.string ?? stickyField?.stringValue ?? ""
        let state: [String: Any] = [
            "mainWid": window?.windowNumber ?? 0,
            "mainClosed": mainClosed,
            "mainX": window?.frame.origin.x ?? 0,
            "mainY": window?.frame.origin.y ?? 0,
            "mainW": window?.frame.size.width ?? 0,
            "mainH": window?.frame.size.height ?? 0,
            "selected": popup?.titleOfSelectedItem ?? "",
            "stickyText": stickyVal,
            "firstResponder": fr,
            "menuOpens": menuOpens,
            "fallbackPresses": fallbackPresses,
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

        let base = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled, .closable, .resizable])
        window = StickyWindow(contentRect: base.contentRect(forFrameRect: base.frame),
                              styleMask: [.titled, .closable, .resizable],
                              backing: .buffered, defer: false)
        window.setFrame(base.frame, display: false)
        window.title = "EvalPopup"
        window.delegate = self
        let v = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: frame.h))

        popup = FallbackTrackingPopUpButton(frame: NSRect(x: 20, y: frame.h - 70, width: 240, height: 32), pullsDown: false)
        popup.setAccessibilityLabel("Fruit")
        popup.addItems(withTitles: ["Alpha", "Banana", "Cherry", "Delta"])
        popup.selectItem(at: 0)
        popup.target = self
        popup.action = #selector(onSelect)
        if stickyFieldMode {
            // Suppress menu tracking on fallback so the E2E test stays 100% undisturbed
            // while still recording that silent type-ahead fell back to AXPress.
            popup.suppressMenuOpen = true
            popup.onFallbackPress = { [weak self] in
                self?.fallbackPresses += 1
                self?.dump()
            }
        }

        popoverBtn = NSButton(title: "Show Popover", target: self, action: #selector(showPopover))
        popoverBtn.frame = NSRect(x: 20, y: 24, width: 140, height: 32)

        v.addSubview(popup)
        v.addSubview(popoverBtn)
        if stickyFieldMode {
            let tf = NSTextField(frame: NSRect(x: 20, y: frame.h - 114, width: 240, height: 28))
            tf.setAccessibilityLabel("Sticky")
            tf.stringValue = "KEEP_ME"
            tf.delegate = self
            v.addSubview(tf)
            stickyField = tf
        }
        window.contentView = v
        window.orderFrontRegardless()
        if let tf = stickyField {
            _ = window.makeFirstResponder(tf)
            tf.selectText(nil)
            window.lockedField = tf
        }
        dump()
    }

    func control(_ control: NSControl, textShouldEndEditing fieldEditor: NSText) -> Bool {
        // Simulates a form field whose validation rejects leaving focus.
        return false
    }

    func controlTextDidChange(_ obj: Notification) { dump() }
    func windowWillClose(_ notification: Notification) { mainClosed = true; dump() }
    func windowDidMove(_ notification: Notification) { dump() }
    func windowDidResize(_ notification: Notification) { dump() }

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
        if floatingPopoverMode {
            // Put the popover window at the standard popup-menu level so it is not listed
            // among layer-0 normal windows (exercising unowned popup host resolution).
            p.contentViewController?.view.window?.level = .popUpMenu
        }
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
