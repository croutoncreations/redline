import XCTest
@testable import RedlineMobileKit

@MainActor
final class SchedulingTests: XCTestCase {
    func testOnlyExplicitSchedulingStatusEnablesControlsAndOlderEventsCannotRollback() throws {
        let legacy = try MobileJSON.decode(UsageView.self, from: #"{"providers":[]}"#)
        let old = try MobileJSON.decode(UsageView.self, from: #"{"providers":[],"generated_at":"2026-12-21T12:00:00Z","scheduling_enabled":false}"#)
        let new = try MobileJSON.decode(UsageView.self, from: #"{"providers":[],"generated_at":"2026-12-21T12:00:00.123456789Z","scheduling_enabled":true}"#)
        XCTAssertNil(legacy.schedulingEnabled)
        XCTAssertEqual(old.schedulingEnabled, false)
        XCTAssertEqual(new.schedulingEnabled, true)
        XCTAssertFalse(old.canReplace(new))
        XCTAssertFalse(legacy.canReplace(new))
        XCTAssertTrue(new.canReplace(old))
        XCTAssertTrue(new.canReplace(legacy))
    }

    func testDemoSchedulingIsLocalAndDoesNotBlockManualRuns() async throws {
        let demo = DemoService()
        await demo.setScheduling(false)
        let disabled = try await demo.usage()
        XCTAssertEqual(disabled.schedulingEnabled, false)
        let queue = try await demo.queue(account: "studio")
        XCTAssertTrue(queue.canDispatch(task: "docs"))
        XCTAssertFalse(queue.canDispatch(task: "tests"))
        await demo.setScheduling(true)
        let enabled = try await demo.usage()
        XCTAssertEqual(enabled.schedulingEnabled, true)
    }

    func testStaleQueueCannotDispatchEvenWhenEligible() throws {
        let queue = try MobileJSON.decode(QueueView.self, from: #"{"provider_account_id":"a","snapshot_stale":true,"dispatch_available":true,"candidates":[{"task_id":"t","name":"Docs","eligible":true}]}"#)
        XCTAssertFalse(queue.canDispatch(task: "t"))
    }
}
