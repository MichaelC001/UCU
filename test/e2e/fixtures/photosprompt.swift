// Asks for Photos access, writes the answer to a file and exits. Reads no photo.
import AppKit
import Photos
let out = CommandLine.arguments[1]
PHPhotoLibrary.requestAuthorization(for: .readWrite) { status in
    try? "\(status.rawValue)".write(toFile: out, atomically: true, encoding: .utf8)
    exit(0)
}
DispatchQueue.main.asyncAfter(deadline: .now() + 120) { exit(1) }
NSApplication.shared.run()
