// Asks for the system's Touch ID or password dialog; prints how it ended.
import Foundation
import LocalAuthentication
let done = DispatchSemaphore(value: 0)
LAContext().evaluatePolicy(.deviceOwnerAuthentication, localizedReason: "UCU 测试") { ok, err in
    print(ok ? "ok" : "\(err.map { ($0 as NSError).code } ?? 0)")
    done.signal()
}
_ = done.wait(timeout: .now() + 120)
