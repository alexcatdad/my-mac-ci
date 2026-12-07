import AppKit

enum QuitChoice {
    case finish, stop, cancel
}

@MainActor
enum QuitCoordinator {
    static func shouldQuit(
        command: (String) async -> QuitResult?,
        choose: () -> QuitChoice,
        quitWithoutStatus: () -> Bool,
        wait: () async -> Void = { try? await Task.sleep(for: .seconds(1)) },
        waiting: (Bool) -> Void = { _ in },
        request: () -> QuitChoice? = { nil }
    ) async -> Bool {
        defer { waiting(false) }
        var operation = "quit-prepare"
        var choice: QuitChoice?
        while true {
            let result = await command(operation)
            operation = "quit-prepare"
            switch result {
            case .ready:
                return true
            case .busy where choice == nil:
                choice = choose()
                if choice == .stop { operation = "quit-stop" }
                if choice == .cancel {
                    _ = await command("quit-resume")
                    return false
                }
            case .busy, .pending:
                if choice != nil { waiting(true) }
                await wait()
                switch request() {
                case .cancel:
                    _ = await command("quit-resume")
                    return false
                case .stop: operation = "quit-stop"
                default: break
                }
            case .unavailable, nil:
                if quitWithoutStatus() { return true }
                _ = await command("quit-resume")
                return false
            }
        }
    }

    static func choose() -> QuitChoice {
        let alert = NSAlert()
        alert.messageText = "Jobs are running"
        alert.informativeText = "MMC can wait for these jobs to finish before quitting."
        alert.addButton(withTitle: "Finish jobs and quit")
        alert.addButton(withTitle: "Stop jobs and quit").hasDestructiveAction = true
        alert.addButton(withTitle: "Cancel").keyEquivalent = "\u{1b}"
        NSApp.activate(ignoringOtherApps: true)
        switch alert.runModal() {
        case .alertFirstButtonReturn: return .finish
        case .alertSecondButtonReturn: return .stop
        default: return .cancel
        }
    }

    /// Shown when Quit is chosen again while MMC waits for jobs to finish.
    static func chooseWhileWaiting() -> QuitChoice {
        let alert = NSAlert()
        alert.messageText = "MMC is waiting for jobs to finish"
        alert.informativeText = "New jobs are paused. MMC quits when the running jobs end."
        alert.addButton(withTitle: "Keep waiting")
        alert.addButton(withTitle: "Stop jobs and quit").hasDestructiveAction = true
        alert.addButton(withTitle: "Cancel quit")
        NSApp.activate(ignoringOtherApps: true)
        switch alert.runModal() {
        case .alertFirstButtonReturn: return .finish
        case .alertSecondButtonReturn: return .stop
        default: return .cancel
        }
    }

    static func quitWithoutStatus() -> Bool {
        let alert = NSAlert()
        alert.messageText = "Active jobs could not be checked"
        alert.informativeText = "Quitting will leave any running jobs to finish."
        alert.addButton(withTitle: "Cancel")
        alert.addButton(withTitle: "Quit")
        NSApp.activate(ignoringOtherApps: true)
        return alert.runModal() == .alertSecondButtonReturn
    }
}
