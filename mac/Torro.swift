import AppKit
import Foundation

final class TorroDelegate: NSObject, NSApplicationDelegate {
    private let requests = DispatchQueue(label: "app.torro.open")
    private var receivedDocuments = false

    func applicationDidFinishLaunching(_ notification: Notification) {
        if !receivedDocuments {
            enqueue([], reply: false)
        }
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        enqueue([], reply: false)
        return false
    }

    func application(_ sender: NSApplication, openFiles filenames: [String]) {
        receivedDocuments = true
        // Keep each Open Documents event pending until its socket reply.
        let suspension = NSAppleEventManager.shared().suspendCurrentAppleEvent()
        enqueue(filenames, reply: true, suspension: suspension)
    }

    private func enqueue(
        _ paths: [String], reply: Bool, suspension: NSAppleEventManager.SuspensionID? = nil
    ) {
        requests.async {
            let (success, alert) = self.forward(paths)
            DispatchQueue.main.async {
                if reply {
                    let manager = NSAppleEventManager.shared()
                    if let suspension {
                        manager.setCurrentAppleEventAndReplyEventWithSuspensionID(suspension)
                    }
                    NSApplication.shared.reply(toOpenOrPrint: success ? .success : .failure)
                    if let suspension {
                        manager.resume(withSuspensionID: suspension)
                    }
                }
                if let alert {
                    self.showError(alert)
                }
            }
        }
    }

    private func forward(_ paths: [String]) -> (Bool, String?) {
        guard let resources = Bundle.main.resourceURL else {
            return (false, "Torro.app is missing its bundled files.")
        }
        let process = Process()
        process.executableURL = resources.appendingPathComponent("torro")
        process.arguments = ["--finder", resources.appendingPathComponent("Torro.command").path] + paths
        let errors = Pipe()
        process.standardError = errors
        do {
            try process.run()
            let message = String(decoding: errors.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
                .trimmingCharacters(in: .whitespacesAndNewlines)
            process.waitUntilExit()
            if process.terminationReason == .exit {
                if process.terminationStatus == 0 { return (true, nil) }
                if process.terminationStatus == 3 { return (false, nil) }
            }
            return (false, message.isEmpty ? "Could not start Torro." : message)
        } catch {
            return (false, error.localizedDescription)
        }
    }

    private func showError(_ message: String) {
        NSApplication.shared.activate(ignoringOtherApps: true)
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "Torro"
        alert.informativeText = message
        alert.runModal()
    }
}

let application = NSApplication.shared
let delegate = TorroDelegate()
application.delegate = delegate
application.run()
