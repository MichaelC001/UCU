// Runs a command as a child and passes on its output: an agent's process between the test
// and a system program, whose own environment macOS keeps from other processes.
import Foundation
let p = Process()
p.executableURL = URL(fileURLWithPath: CommandLine.arguments[1])
p.arguments = Array(CommandLine.arguments.dropFirst(2))
try! p.run()
p.waitUntilExit()
exit(p.terminationStatus)
