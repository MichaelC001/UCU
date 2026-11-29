// SwiftUI fixture: digit buttons with + and =, and a TextField bound to the model.
// The model is mirrored to a JSON file, so a value that only reached the view (not the
// binding) shows up as a failure. Arguments: <state.json> <x> <y> (global top-left).
import SwiftUI

let args = CommandLine.arguments
let statePath = args[1]
let origin = (x: Double(args[2])!, y: Double(args[3])!)

final class Model: ObservableObject {
    @Published var display = "0" { didSet { dump() } }
    @Published var note = "" { didSet { dump() } }
    private var acc = 0, cur = 0
    func dump() {
        try? JSONSerialization.data(withJSONObject: ["display": display, "note": note]).write(to: URL(fileURLWithPath: statePath))
    }
    func digit(_ d: Int) { cur = cur * 10 + d; display = "\(cur)" }
    func plus() { acc += cur; cur = 0; display = "\(acc)" }
    func equals() { acc += cur; cur = 0; display = "\(acc)"; acc = 0 }
}

struct CalcView: View {
    @ObservedObject var model: Model
    var body: some View {
        VStack(spacing: 8) {
            Text(model.display).font(.system(size: 30, design: .monospaced)).frame(maxWidth: .infinity, alignment: .trailing)
            ForEach([[7, 8, 9], [4, 5, 6], [1, 2, 3]], id: \.self) { row in
                HStack { ForEach(row, id: \.self) { d in Button("\(d)") { model.digit(d) }.frame(width: 56) } }
            }
            HStack {
                Button("0") { model.digit(0) }
                Button("+") { model.plus() }
                Button("=") { model.equals() }
            }
            TextField("Note", text: $model.note)
        }
        .padding()
        .frame(width: 260, height: 290)
    }
}

final class Delegate: NSObject, NSApplicationDelegate {
    var window: NSWindow!
    let model = Model()
    func applicationDidFinishLaunching(_ n: Notification) {
        window = makeWindow(origin.x, origin.y, 260, 290, [.titled])
        window.title = "EvalCalc"
        window.contentView = NSHostingView(rootView: CalcView(model: model))
        window.orderFrontRegardless()
        model.dump()
    }
}

let app = NSApplication.shared
let delegate = Delegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
