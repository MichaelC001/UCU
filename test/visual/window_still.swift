// Captures a rect of a display with only one process's windows, at two pixels a point,
// composed by the window server. Apart from window_preview: ScreenCaptureKit refuses a
// process that has the windows itself (-3811).
// Usage: window_still <pid> <x> <y> <w> <h> <out.png>   (global coordinates, from the top left)
import AppKit
import ScreenCaptureKit

@main struct Still {
    static func main() async throws {
        let a = CommandLine.arguments
        let pid = pid_t(a[1])!
        let rect = CGRect(x: Double(a[2])!, y: Double(a[3])!, width: Double(a[4])!, height: Double(a[5])!)
        let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: false)
        guard let display = content.displays.first(where: { $0.frame.contains(rect) }) else {
            fatalError("no display is tall enough for the whole window")
        }
        let filter = SCContentFilter(display: display, including: content.applications.filter { $0.processID == pid }, exceptingWindows: [])
        let cfg = SCStreamConfiguration()
        cfg.sourceRect = rect.offsetBy(dx: -display.frame.minX, dy: -display.frame.minY)
        cfg.width = Int(rect.width * 2)
        cfg.height = Int(rect.height * 2)
        cfg.showsCursor = false
        cfg.colorSpaceName = CGColorSpace.sRGB
        let image = try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: cfg)
        try NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: a[6]))
    }
}
