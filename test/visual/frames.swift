// Turns a screen recording into a contact sheet to review cursor motion frame by frame.
// Usage: frames <movie.mov> <sheet.png> [fps=20] [start=0] [seconds=all] [columns=6]
import AVFoundation
import AppKit

let a = CommandLine.arguments
if a.count < 3 {
    FileHandle.standardError.write("usage: frames <movie.mov> <sheet.png> [fps=20] [start=0] [seconds=all] [columns=6]\n".data(using: .utf8)!)
    exit(2)
}
let asset = AVURLAsset(url: URL(fileURLWithPath: a[1]))
let fps = a.count > 3 ? Double(a[3])! : 20
let start = a.count > 4 ? Double(a[4])! : 0
let total = CMTimeGetSeconds(asset.duration)
let span = a.count > 5 ? min(Double(a[5])!, total - start) : total - start
let columns = a.count > 6 ? Int(a[6])! : 6

let generator = AVAssetImageGenerator(asset: asset)
generator.requestedTimeToleranceBefore = .zero
generator.requestedTimeToleranceAfter = .zero
generator.appliesPreferredTrackTransform = true

// Each frame keeps its own time: a frame the generator cannot give is left out, and the
// frames after it must not take over its label.
var frames: [(image: CGImage, time: Double)] = []
var t = start
while t < start + span {
    if let img = try? generator.copyCGImage(at: CMTime(seconds: t, preferredTimescale: 600), actualTime: nil) {
        frames.append((img, t))
    }
    t += 1 / fps
}
guard let first = frames.first?.image else {
    FileHandle.standardError.write("no frames in \(a[1])\n".data(using: .utf8)!)
    exit(1)
}
let cellW = 360.0, cellH = cellW * Double(first.height) / Double(first.width)
let rows = (frames.count + columns - 1) / columns
let sheet = NSImage(size: NSSize(width: cellW * Double(columns), height: cellH * Double(rows)))
sheet.lockFocus()
for (i, f) in frames.enumerated() {
    let x = Double(i % columns) * cellW, y = Double(rows - 1 - i / columns) * cellH
    NSImage(cgImage: f.image, size: .zero).draw(in: NSRect(x: x, y: y, width: cellW, height: cellH))
    let label = String(format: "%.2fs", f.time) as NSString
    label.draw(at: NSPoint(x: x + 4, y: y + 4), withAttributes: [.foregroundColor: NSColor.red, .font: NSFont.boldSystemFont(ofSize: 12)])
}
sheet.unlockFocus()
let rep = NSBitmapImageRep(data: sheet.tiffRepresentation!)!
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: a[2]))
print("\(frames.count) frames -> \(a[2])")
