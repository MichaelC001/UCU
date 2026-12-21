// AppKit hover fixture: two cards implementing AXShowAlternateUI / AXShowDefaultUI so
// background hover reveals hidden action buttons without moving the real pointer or taking
// keyboard focus. Arguments: <state.json> <x> <y> <w> <h>
import AppKit

let args = CommandLine.arguments
let statePath = args[1]
let frame = (x: Double(args[2])!, y: Double(args[3])!, w: Double(args[4])!, h: Double(args[5])!)

final class HoverCard: NSView, NSAccessibilityGroup {
    let cardTitle: String
    let labelField: NSTextField
    let actionButton: NSButton
    var expanded = false
    var onToggle: (() -> Void)?

    init(frame: NSRect, title: String, subtitle: String, actionTitle: String, target: AnyObject, action: Selector) {
        self.cardTitle = title
        self.labelField = NSTextField(labelWithString: subtitle)
        self.actionButton = NSButton(title: actionTitle, target: target, action: action)
        super.init(frame: frame)
        wantsLayer = true
        layer?.cornerRadius = 8
        layer?.backgroundColor = NSColor.controlBackgroundColor.cgColor

        labelField.frame = NSRect(x: 16, y: 18, width: 160, height: 24)
        actionButton.frame = NSRect(x: frame.width - 130, y: 14, width: 114, height: 32)
        actionButton.isHidden = true
        addSubview(labelField)
        addSubview(actionButton)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func isAccessibilityElement() -> Bool { true }
    override func accessibilityRole() -> NSAccessibility.Role? { .group }
    override func accessibilityLabel() -> String? { cardTitle }
    override func accessibilityChildren() -> [Any]? {
        var kids: [Any] = [labelField.cell as Any]
        if expanded, let cell = actionButton.cell {
            kids.append(cell)
        }
        return kids
    }
    override func accessibilityPerformShowAlternateUI() -> Bool {
        expanded = true
        actionButton.isHidden = false
        NSAccessibility.post(element: self, notification: .layoutChanged)
        onToggle?()
        return true
    }
    override func accessibilityPerformShowDefaultUI() -> Bool {
        expanded = false
        actionButton.isHidden = true
        NSAccessibility.post(element: self, notification: .layoutChanged)
        onToggle?()
        return true
    }
}

final class Delegate: NSObject, NSApplicationDelegate {
    var window: NSWindow!
    var cardA: HoverCard!
    var cardB: HoverCard!
    var clicksA = 0
    var clicksB = 0

    func dump() {
        let state: [String: Any] = [
            "expandedA": cardA.expanded,
            "expandedB": cardB.expanded,
            "clicksA": clicksA,
            "clicksB": clicksB,
        ]
        try? JSONSerialization.data(withJSONObject: state).write(to: URL(fileURLWithPath: statePath))
    }

    func applicationDidFinishLaunching(_ n: Notification) {
        window = makeWindow(frame.x, frame.y, frame.w, frame.h, [.titled, .closable])
        window.title = "EvalHover"
        let v = NSView(frame: NSRect(x: 0, y: 0, width: frame.w, height: frame.h))
        cardA = HoverCard(frame: NSRect(x: 20, y: frame.h - 90, width: frame.w - 40, height: 60),
                          title: "Card Alpha", subtitle: "Alpha Row", actionTitle: "Reveal A", target: self, action: #selector(onA))
        cardB = HoverCard(frame: NSRect(x: 20, y: frame.h - 170, width: frame.w - 40, height: 60),
                          title: "Card Beta", subtitle: "Beta Row", actionTitle: "Reveal B", target: self, action: #selector(onB))
        cardA.onToggle = { [weak self] in self?.dump() }
        cardB.onToggle = { [weak self] in self?.dump() }
        v.addSubview(cardA)
        v.addSubview(cardB)
        window.contentView = v
        window.orderFrontRegardless()
        dump()
    }

    @objc func onA() { clicksA += 1; dump() }
    @objc func onB() { clicksB += 1; dump() }
}

let app = NSApplication.shared
let delegate = Delegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
