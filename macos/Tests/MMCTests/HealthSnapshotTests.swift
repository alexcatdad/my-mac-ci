import Foundation
import Testing

@testable import MMC

@Test func statusSnapshotShowsLabelAndIsolationDetails() throws {
    let reply = try JSONDecoder().decode(
        HelperReply.self,
        from: Data(
            """
            {"state":"dispatching","health":{
                "labels":[{"repo":"example/project","label":"linux","digest":"sha256:example","starting":1,"running":2,
                "lastContact":1700000000,"stale":false,"startFailed":false,"sessionConflict":false,"listenerFailure":false,
                "versionBehind":true}],
                "isolation":{"status":"pass","lastStatus":"pass","checkedAt":1700000001,"targets":[{"name":"control to GitHub","status":"pass"}]}}}
            """.utf8))
    let health = try #require(reply.health)
    #expect(health.labels.first?.activity == "2 running, 1 starting")
    #expect(health.labels.first?.digest == "sha256:example")
    #expect(health.presentation.tone == .warning)
    #expect(health.presentation.headline == "Runner image out of date")
    #expect(health.isolation.targets.first?.status == .pass)
    #expect(health.isolation.checkedAt == 1_700_000_001)
}

@Test func healthIncidentsDeduplicateAcrossLaunchesAndForgetRemovedLabels() {
    let issue = HealthObservation("Runner start failed", active: true, source: "example · linux")
    var firstLaunch = HealthIncidents()
    #expect(firstLaunch.observe([issue]).count == 1)
    var secondLaunch = HealthIncidents(reported: firstLaunch.reported)
    #expect(secondLaunch.observe([issue]).isEmpty)
    #expect(secondLaunch.observe([HealthObservation(issue.title, active: nil, source: issue.source)]).isEmpty)
    let recovered = HealthObservation(issue.title, active: false, source: issue.source)
    #expect(secondLaunch.observe([recovered]).count == 1)
    #expect(secondLaunch.observe([recovered]).isEmpty)
    #expect(secondLaunch.observe([issue]).count == 1)
    #expect(secondLaunch.observe([]).isEmpty)
    #expect(secondLaunch.reported.isEmpty)
}

@Test func recheckPausesStartsWithoutReportingAnUnverifiedFailure() throws {
    let snapshot = try JSONDecoder().decode(
        HealthSnapshot.self,
        from: Data(
            """
            {"labels":[],"isolation":{"status":"inconclusive","lastStatus":"pass","checkedAt":1700000000,"targets":[]}}
            """.utf8))
    #expect(snapshot.presentation.tone == .warning)
    var incidents = HealthIncidents()
    #expect(incidents.observe(snapshot.observations).isEmpty)
}

@Test func snapshotShowsRunningJobsQueueSwitchAndSizing() throws {
    let snapshot = try JSONDecoder().decode(
        HealthSnapshot.self,
        from: Data(
            """
            {"labels":[{"repo":"example/project","label":"linux","digest":"sha256:example","starting":0,"running":1,"queued":2,
            "enabled":false,"cpus":2,"memoryBytes":3221225472,"max":3,
            "lastContact":1700000000,"stale":false,"startFailed":false,"sessionConflict":false,"listenerFailure":false}],
            "jobs":[{"runner":"mmc-a","repo":"example/project","label":"linux","state":"running",
            "workflow":".github/workflows/ci.yml","job":"test","event":"pull_request","startedAt":1700000000,
            "cpus":2,"memoryBytes":3221225472},
            {"runner":"mmc-b","repo":"example/project","label":"linux","state":"starting","startedAt":1700000001,
            "cpus":2,"memoryBytes":3221225472,"recovered":true}],
            "cap":{"cpus":12,"memoryBytes":19327352832,"usedCpus":4,"usedMemoryBytes":6442450944},
            "isolation":{"status":"pass","lastStatus":"pass","checkedAt":1700000001,"targets":[]}}
            """.utf8))
    let label = try #require(snapshot.labels.first)
    #expect(label.activity == "Off, 1 running, 2 queued")
    #expect(!label.isEnabled)
    #expect(label.sizing.contains("2 CPU") && label.sizing.hasSuffix("up to 3 at once"))
    let jobs = try #require(snapshot.jobs)
    #expect(jobs.count == 2)
    #expect(jobs[0].isRunning && jobs[0].title == "ci.yml · test")
    #expect(jobs[0].detail.hasPrefix("pull_request · linux"))
    #expect(!jobs[1].isRunning && jobs[1].title == "Waiting for a job")
    #expect(jobs[1].detail.hasSuffix("recovered after restart"))
    let cap = try #require(snapshot.cap)
    #expect(cap.summary.hasPrefix("4 of 12 CPU"))
}

@Test func olderHelperSnapshotWithoutNewFieldsStillDecodes() throws {
    let snapshot = try JSONDecoder().decode(
        HealthSnapshot.self,
        from: Data(
            """
            {"labels":[{"repo":"a/b","label":"x","digest":"d","starting":0,"running":0,"lastContact":0,"stale":false,
            "startFailed":false,"sessionConflict":false,"listenerFailure":false}],
            "isolation":{"status":"pass","checkedAt":0,"targets":[]}}
            """.utf8))
    #expect(snapshot.labels[0].isEnabled && snapshot.labels[0].activity == "Idle" && snapshot.labels[0].sizing.isEmpty)
    #expect(snapshot.jobs == nil && snapshot.cap == nil)
}

@Test func versionComesFromTheReleaseKeyAndNamesAMismatchedHelper() {
    #expect(AppVersion.display(info: ["ReleaseVersion": "2026.12.05.0", "CFBundleShortVersionString": "0.0.0"]) == "2026.12.05.0")
    #expect(AppVersion.display(info: ["CFBundleShortVersionString": "0.0.0"]) == "dev")
    #expect(AppVersion.display(info: nil) == "dev")
    #expect(AppVersion.summary(app: "2026.12.05.0", helper: "2026.12.05.0") == "2026.12.05.0")
    #expect(AppVersion.summary(app: "2026.12.05.0", helper: nil) == "2026.12.05.0")
    #expect(AppVersion.summary(app: "2026.12.05.0", helper: "dev-a525d74") == "2026.12.05.0 · helper dev-a525d74")
}

@Test func snapshotCarriesAConfigurationError() throws {
    let snapshot = try JSONDecoder().decode(
        HealthSnapshot.self,
        from: Data(
            """
            {"configError":"invalid configuration JSON or unknown field","labels":[],
            "isolation":{"status":"pass","checkedAt":0,"targets":[]}}
            """.utf8))
    #expect(snapshot.configError == "invalid configuration JSON or unknown field")
}
