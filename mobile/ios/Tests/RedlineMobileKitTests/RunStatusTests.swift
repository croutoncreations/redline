import XCTest
@testable import RedlineMobileKit

final class RunStatusTests: XCTestCase {
    private func run(_ fields: String) throws -> RunSummary {
        try MobileJSON.decode(RunSummary.self, from: """
        {"id":"id","name":"","task_id":"task","short_id":"abc","relative_label":"1m ago","duration_label":"30s",\(fields)}
        """)
    }

    func testQueuedRetryIsPausedThroughoutHistoryAndTimeline() throws {
        let paused = try run(#""state":"failed","outcome":"usage_limit_waiting","waiting":true,"running":false,"succeeded":false,"error":"Limit reached""#)
        XCTAssertEqual(paused.status.label, "Paused at usage limit")
        XCTAssertEqual(paused.status.tone, .warn)
        XCTAssertEqual(paused.status.detailHeading, "Reason")
        XCTAssertEqual(paused.displayName, "task")
        XCTAssertEqual(paused.shortId, "abc")
        let event = try MobileJSON.decode(RunEvent.self, from: #"{"type":"run.failed","label":"Run failed"}"#)
        XCTAssertEqual(event.displayLabel(for: paused.status), "Paused at usage limit")
        XCTAssertEqual(event.tone(for: paused.status), .warn)
        XCTAssertEqual(event.displayLabel(for: .failed), "Run failed")
        XCTAssertEqual(event.tone(for: .failed), .danger)
    }

    func testTerminalLimitAndManifestFailuresStayFailed() throws {
        for fields in [#""state":"failed","outcome":"usage_limited","waiting":false"#, #""state":"completed","outcome":"failed""#] {
            let failed = try run(fields + #","running":false,"succeeded":false"#)
            XCTAssertEqual(failed.status.label, "Failed")
            XCTAssertEqual(failed.status.tone, .danger)
            XCTAssertEqual(failed.status.detailHeading, "Error")
        }
    }

    func testHandoffUsesCoreSuccessDespiteExitCodeAndRunningUsesWarning() throws {
        let handoff = try run(#""state":"completed","outcome":"handed_off","exit_code":1,"running":false,"succeeded":true"#)
        XCTAssertEqual(handoff.status.label, "Succeeded")
        XCTAssertEqual(handoff.status.tone, .good)
        let active = try run(#""state":"running","running":true,"succeeded":false"#)
        XCTAssertEqual(active.status.label, "Running")
        XCTAssertEqual(active.status.tone, .warn)
        let unknown = try MobileJSON.decode(RunEvent.self, from: #"{"type":"future.event","label":""}"#)
        XCTAssertEqual(unknown.displayLabel(for: handoff.status), "future.event")
    }

    @MainActor
    func testFailedDemoLogsAgreeWithTimelineAndRunCounts() async throws {
        let demo = DemoService()
        let history = try await demo.runs()
        XCTAssertEqual(history.countsLabel, "2 recent · 1 failed")
        let failed = try XCTUnwrap(history.runs.first { $0.status == .failed })
        let output = try await demo.logs(run: failed.id, stream: "stdout")
        let errors = try await demo.logs(run: failed.id, stream: "stderr")
        let events = try await demo.runEvents(run: failed.id)
        XCTAssertFalse(output.contains("Completed the simulated job"))
        XCTAssertEqual(errors, failed.error)
        XCTAssertEqual(events.events.last?.type, "run.failed")
    }
}
