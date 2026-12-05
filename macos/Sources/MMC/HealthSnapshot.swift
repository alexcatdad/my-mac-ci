import Foundation
import MenubarKit

enum IsolationResult: String, Decodable {
    case pass, fail, inconclusive

    var title: String {
        switch self {
        case .pass: "Passed"
        case .fail: "Failed"
        case .inconclusive: "Inconclusive"
        }
    }

    var tone: StatusTone {
        switch self {
        case .pass: .ok
        case .fail: .error
        case .inconclusive: .warning
        }
    }
}

struct CapHealth: Decodable {
    let cpus: Int
    let memoryBytes: Int64
    let usedCpus: Int
    let usedMemoryBytes: Int64

    var summary: String {
        "\(usedCpus) of \(cpus) CPU · \(ByteCountFormatter.memory(usedMemoryBytes)) of \(ByteCountFormatter.memory(memoryBytes)) in use"
    }
}

struct JobHealth: Decodable, Identifiable {
    let runner: String
    let repo: String
    let label: String
    let state: String
    let workflow: String?
    let job: String?
    let event: String?
    let startedAt: Int64
    let cpus: Int
    let memoryBytes: Int64
    let recovered: Bool?

    var id: String { runner }
    var isRunning: Bool { state == "running" }
    var startedDate: Date { Date(timeIntervalSince1970: Double(startedAt)) }

    /// "ci.yml · test", or a waiting message until GitHub assigns the job.
    var title: String {
        let name = (workflow ?? "").split(separator: "/").last.map(String.init) ?? ""
        let parts = [name, job ?? ""].filter { !$0.isEmpty }
        return parts.isEmpty ? "Waiting for a job" : parts.joined(separator: " · ")
    }

    var detail: String {
        var parts = [label, "\(cpus) CPU · \(ByteCountFormatter.memory(memoryBytes))"]
        if let event, !event.isEmpty { parts.insert(event, at: 0) }
        if recovered == true { parts.append("recovered after restart") }
        return parts.joined(separator: " · ")
    }
}

extension ByteCountFormatter {
    static func memory(_ bytes: Int64) -> String { string(fromByteCount: bytes, countStyle: .memory) }
}

struct LabelHealth: Decodable {
    let repo: String
    let label: String
    let starting: Int
    let running: Int
    let queued: Int?
    let enabled: Bool?
    let cpus: Int?
    let memoryBytes: Int64?
    let max: Int?
    let digest: String
    let lastContact: Int64
    let stale: Bool
    let startFailed: Bool
    let sessionConflict: Bool
    let listenerFailure: Bool
    let versionBehind: Bool?
    let imageUnavailable: Bool?

    var name: String { "\(repo) · \(label)" }

    /// Labels from an older helper report no switch and count as on.
    var isEnabled: Bool { enabled ?? true }

    var activity: String {
        var parts = [String]()
        if running > 0 { parts.append("\(running) running") }
        if starting > 0 { parts.append("\(starting) starting") }
        if let queued, queued > 0 { parts.append("\(queued) queued") }
        if !isEnabled { return parts.isEmpty ? "Off" : "Off, " + parts.joined(separator: ", ") }
        return parts.isEmpty ? "Idle" : parts.joined(separator: ", ")
    }

    /// "2 CPU · 3 GB · up to 3 at once", empty from an older helper.
    var sizing: String {
        guard let cpus, let memoryBytes else { return "" }
        var text = "\(cpus) CPU · \(ByteCountFormatter.memory(memoryBytes))"
        if let max, max > 0 { text += " · up to \(max) at once" }
        return text
    }

    var observations: [HealthObservation] {
        [
            HealthObservation("GitHub contact overdue", active: stale, source: name),
            HealthObservation("Runner start failed", active: startFailed, source: name),
            HealthObservation("Listener session conflict", active: sessionConflict, source: name),
            HealthObservation("GitHub listener unavailable", active: listenerFailure && !sessionConflict, source: name),
            HealthObservation("Runner image out of date", active: versionBehind, source: name),
            HealthObservation("Runner image unavailable", active: imageUnavailable, source: name),
        ]
    }
}

struct HealthSnapshot: Decodable {
    struct Isolation: Decodable {
        struct Target: Decodable {
            let name: String
            let status: IsolationResult
        }
        let status: IsolationResult
        let lastStatus: IsolationResult?
        let checkedAt: Int64
        let targets: [Target]
    }
    let version: String?
    let configError: String?
    let labels: [LabelHealth]
    let jobs: [JobHealth]?
    let cap: CapHealth?
    let isolation: Isolation

    var presentation: MenubarStatus {
        if isolation.status != .pass {
            return MenubarStatus(
                tone: isolation.status.tone, word: "Isolation needs attention",
                headline: isolation.status == .fail ? "Isolation check failed" : "Isolation unconfirmed",
                detail: "New runner starts are paused.")
        }
        if let issue = labels.lazy.flatMap(\.observations).first(where: { $0.active == true }) {
            return MenubarStatus(tone: .warning, word: "Needs attention", headline: issue.title, detail: issue.source)
        }
        return HelperState.dispatching.presentation
    }

    var observations: [HealthObservation] {
        let isolationIssue = HealthObservation(
            "Isolation check needs attention",
            active: isolation.lastStatus.map { $0 != .pass }, source: "Network isolation")
        return [isolationIssue] + labels.flatMap(\.observations)
    }
}

struct HealthObservation {
    let title: String
    let active: Bool?
    let source: String
    var key: String { "\(title) · \(source)" }

    init(_ title: String, active: Bool?, source: String) {
        self.title = title
        self.active = active
        self.source = source
    }
}

struct HealthIncidents {
    private var tracker: IncidentDeduplicator<String>

    init(reported: Set<String> = []) {
        tracker = IncidentDeduplicator(reportedIncidents: reported)
    }

    var reported: Set<String> { tracker.reportedIncidents }

    mutating func observe(_ observations: [HealthObservation]) -> [MenubarNotification] {
        // Removing a label deliberately ends its incidents without a recovery notification.
        for removed in reported.subtracting(observations.map(\.key)) { tracker.reset(removed) }
        return observations.compactMap { observation in
            guard let active = observation.active,
                let change = tracker.observe(observation.key, isActive: active)
            else { return nil }
            let title: String
            switch change {
            case .incident: title = observation.title
            case .recovered: title = "Resolved · " + observation.title
            }
            return MenubarNotification(
                title: title, body: observation.source, threadIdentifier: observation.key,
                identifier: title + " · " + observation.source)
        }
    }
}
