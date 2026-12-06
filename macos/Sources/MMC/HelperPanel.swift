import AppKit
import MenubarKit
import SwiftUI

extension HelperState {
    var presentation: MenubarStatus {
        switch self {
        case .stopped:
            MenubarStatus(tone: .off, word: "Stopped", headline: "Helper stopped")
        case .starting:
            MenubarStatus(tone: .off, word: "Starting", headline: "Starting helper…")
        case .awaitingCredentials:
            MenubarStatus(
                tone: .warning, word: "Waiting for credentials", headline: "Waiting for GitHub App credentials",
                detail: "The helper is ready. Job dispatch is paused.")
        case .authenticating:
            MenubarStatus(tone: .off, word: "Connecting", headline: "Loading GitHub App credentials…")
        case .dispatching:
            MenubarStatus(tone: .ok, word: "Running", headline: "Dispatch service running")
        case .dispatchFailed:
            MenubarStatus(
                tone: .error, word: "Dispatch failed", headline: "Dispatch service stopped",
                detail: "Check the local configuration and runtime, then try again.")
        case .invalidCredentials:
            MenubarStatus(
                tone: .warning, word: "Invalid credentials", headline: "GitHub App credentials rejected",
                detail: "Check the App identifiers and Keychain private key, then try again.")
        case .credentialError(let message):
            MenubarStatus(
                tone: .warning, word: "Credentials unavailable", headline: "GitHub App credentials unavailable",
                detail: message)
        case .unavailable:
            MenubarStatus(tone: .error, word: "Helper unavailable", headline: "Helper unavailable")
        case .alreadyRunning:
            MenubarStatus(
                tone: .warning, word: "Helper already running", headline: "Another helper is running",
                detail: "Try again once the other helper exits.")
        }
    }

    func presentation(health: HealthSnapshot?) -> MenubarStatus {
        guard self == .dispatching else { return presentation }
        return health?.presentation
            ?? MenubarStatus(tone: .off, word: "Starting dispatch", headline: "Starting dispatch service…")
    }
}

struct HelperPanel: View {
    @ObservedObject var helper: HelperSupervisor

    var body: some View {
        MenubarPanel {
            StatusHeader(helper.state.presentation(health: helper.health))
            if helper.state == .dispatching, let health = helper.health {
                BoundedScrollView(maxHeight: 360) {
                    VStack(alignment: .leading, spacing: 8) {
                        RunningJobsSection(jobs: health.jobs ?? [])
                        ForEach(health.labels, id: \.name) { label in
                            LabelHealthRow(label: label) { enabled in
                                Task { await helper.setLabel(label, enabled: enabled) }
                            }
                        }
                        ConfigurationRow(health: health)
                        IsolationHealthRow(check: health.isolation)
                    }
                }
            }
            if helper.quitWaiting {
                PanelNotice("Quitting when the running jobs finish. New jobs are paused.")
                Button("Cancel Quit") { helper.quitRequest = .cancel }
                Button("Stop Jobs and Quit") { helper.quitRequest = .stop }
            }
            if let reloadError = helper.reloadError { PanelNotice(reloadError) }
            if let configError = helper.health?.configError, !configError.isEmpty {
                PanelNotice("Configuration not applied: " + configError)
            }
            Text(verbatim: "MMC " + AppVersion.summary(app: AppVersion.current, helper: helper.health?.version))
                .font(.caption2).foregroundStyle(.secondary).textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 10)
            if let labelError = helper.labelError { PanelNotice(labelError) }
            MenuSection(quitTitle: "Quit MMC") {
                if helper.state == .dispatching {
                    Button(helper.reloading ? "Reloading…" : "Reload Configuration") {
                        Task { await helper.reload() }
                    }.disabled(helper.reloading)
                }
                OpenSettingsButton()
                if helper.state.canRetry {
                    Button("Try Again") { helper.retry() }
                }
            }
        }
    }
}

private struct RunningJobsSection: View {
    let jobs: [JobHealth]

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Running now").font(.headline)
            if jobs.isEmpty {
                Text("No jobs running").font(.caption).foregroundStyle(.secondary)
            }
            ForEach(jobs) { job in
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(verbatim: job.title).font(.caption.weight(.semibold)).lineLimit(1)
                        Spacer(minLength: 8)
                        Text(job.startedDate, style: .timer).font(.caption.monospacedDigit())
                    }
                    Text(verbatim: job.repo).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    Text(verbatim: job.detail).font(.caption2).foregroundStyle(.secondary).lineLimit(1)
                }
                .accessibilityElement(children: .combine)
            }
        }
        .padding(.horizontal, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .groupedTile()
    }
}

private struct LabelHealthRow: View {
    let label: LabelHealth
    let setEnabled: (Bool) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text(verbatim: label.label).font(.headline)
                Spacer(minLength: 8)
                Text(verbatim: label.activity).font(.caption)
            }
            Text(verbatim: label.repo).foregroundStyle(.secondary)
            Toggle(
                "Accept jobs",
                isOn: Binding(get: { label.isEnabled }, set: { setEnabled($0) })
            )
            .toggleStyle(.switch)
            .help("Off stops new runners for this label. Running jobs finish and queued jobs wait.")
            if label.lastContact > 0 {
                LabeledContent("GitHub contact") {
                    Text(Date(timeIntervalSince1970: Double(label.lastContact)), style: .relative)
                }
            } else {
                LabeledContent("GitHub contact", value: "No contact yet")
            }
            Text(verbatim: label.digest).font(.caption.monospaced()).foregroundStyle(.secondary)
                .textSelection(.enabled).accessibilityLabel("Image digest \(label.digest)")
            ForEach(label.observations.filter { $0.active == true }, id: \.key) { issue in
                PanelNotice(issue.title)
            }
        }
        .font(.caption)
        .padding(.horizontal, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .groupedTile()
    }
}

private struct IsolationHealthRow: View {
    let check: HealthSnapshot.Isolation
    @State private var expanded = false

    var body: some View {
        DisclosureGroup(isExpanded: $expanded) {
            if check.checkedAt > 0 {
                let date = Date(timeIntervalSince1970: Double(check.checkedAt))
                LabeledContent("Last checked") { Text(date.formatted(date: .abbreviated, time: .standard)) }
            }
            ForEach(Array(check.targets.enumerated()), id: \.offset) { _, target in
                StatusRowView(
                    MenubarStatusRow(title: target.name, value: target.status.title, tone: target.status.tone))
            }
        } label: {
            LabeledContent("Network isolation", value: check.lastStatus?.title ?? "Awaiting check")
        }
        .font(.caption)
        .padding(.horizontal, 10)
        .groupedTile()
    }
}

private struct ConfigurationRow: View {
    let health: HealthSnapshot
    @State private var expanded = false

    private var configFile: URL {
        FileManager.default.homeDirectoryForCurrentUser.appending(path: ".config/mmc/config.json")
    }

    var body: some View {
        DisclosureGroup(isExpanded: $expanded) {
            VStack(alignment: .leading, spacing: 4) {
                if let cap = health.cap {
                    LabeledContent("Limit", value: cap.summary)
                }
                ForEach(health.labels, id: \.name) { label in
                    LabeledContent(label.label) {
                        Text(verbatim: label.isEnabled ? label.sizing : "Off · " + label.sizing)
                            .multilineTextAlignment(.trailing)
                    }
                }
                Text("Read-only here. Edit the file, then choose Reload Configuration.")
                    .foregroundStyle(.secondary)
                Button("Show Configuration File") {
                    NSWorkspace.shared.activateFileViewerSelecting([configFile])
                }
            }
        } label: {
            LabeledContent("Configuration", value: health.cap.map { "\($0.cpus) CPU · \(ByteCountFormatter.memory($0.memoryBytes))" } ?? "")
        }
        .font(.caption)
        .padding(.horizontal, 10)
        .groupedTile()
    }
}
