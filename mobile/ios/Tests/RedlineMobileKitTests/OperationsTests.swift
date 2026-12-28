import XCTest
@testable import RedlineMobileKit

final class OperationsTests: XCTestCase {
    func testFiresaleRequiresEligibleAccountAndKnownFutureWeeklyReset() throws {
        let now = try XCTUnwrap(DisplayTime.date("2026-12-02T12:00:00Z"))
        let view = try MobileJSON.decode(FiresalesView.self, from: #"{"manual":[],"eligible":[{"account":"ready","label":"Ready","weekly_resets_at":"2026-12-03T12:00:00Z"},{"account":"unknown","label":"Unknown"},{"account":"past","label":"Past","weekly_resets_at":"2026-12-01T12:00:00Z"},{"account":"paused","label":"Paused","reason_unavailable":"provider paused"}]}"#)
        XCTAssertTrue(view.canStart(account: "ready", duration: .weeklyReset, now: now))
        XCTAssertTrue(view.canStart(account: "unknown", duration: .twoHours, now: now))
        XCTAssertFalse(view.canStart(account: "unknown", duration: .weeklyReset, now: now))
        XCTAssertFalse(view.canStart(account: "past", duration: .weeklyReset, now: now))
        XCTAssertFalse(view.canStart(account: "paused", duration: .fifteenMinutes, now: now))
        XCTAssertFalse(view.canStart(account: "missing", duration: .fifteenMinutes, now: now))
    }
    func testExpiredSaleEndsAtDeadlineAndUnknownDeadlineCannotStartTwice() throws {
        let now = try XCTUnwrap(DisplayTime.date("2026-12-02T12:00:00Z"))
        let view = try MobileJSON.decode(FiresalesView.self, from: #"{"manual":[{"account":"expired","deadline":"2026-12-02T12:00:00Z"},{"account":"unknown","deadline":"invalid"},{"account":"active","deadline":"2026-12-02T12:00:01Z"}],"eligible":[{"account":"expired","label":"Expired"},{"account":"unknown","label":"Unknown"},{"account":"active","label":"Active"}]}"#)
        XCTAssertNil(view.active(account: "expired", now: now))
        XCTAssertTrue(view.canStart(account: "expired", duration: .fifteenMinutes, now: now))
        XCTAssertNotNil(view.active(account: "unknown", now: now))
        XCTAssertFalse(view.canStart(account: "unknown", duration: .fifteenMinutes, now: now))
        XCTAssertFalse(view.canStart(account: "active", duration: .fifteenMinutes, now: now))
    }
    func testDisabledOrNonqueuedTasksCannotBeDispatchedEvenIfServerFlagIsInconsistent() throws {
        let view = try MobileJSON.decode(TaskList.self, from: #"{"tasks":[{"id":"disabled","name":"Disabled","type":"one_off","state":"queued","enabled":false,"dispatchable":true},{"id":"done","name":"Done","type":"one_off","state":"completed","enabled":true,"dispatchable":true}]}"#)
        XCTAssertTrue(view.tasks.allSatisfy { !$0.canDispatch })
    }
    func testOfflineTaskControlsAndReadMarkersAreIsolatedAndAffectDispatch() async throws {
        let first = DemoService(), second = DemoService()
        try await first.setTaskEnabled(task: "docs", enabled: false)
        let tasks = try await first.tasks(), otherTasks = try await second.tasks()
        XCTAssertFalse(try XCTUnwrap(tasks.tasks.first { $0.id == "docs" }).enabled)
        XCTAssertTrue(try XCTUnwrap(otherTasks.tasks.first { $0.id == "docs" }).enabled)
        let queue = try await first.queue(account: "studio")
        XCTAssertFalse(try XCTUnwrap(queue.candidates.first { $0.taskId == "docs" }).eligible)
        do { _ = try await first.dispatch(task: "docs"); XCTFail("Disabled demo task ran") } catch {}
        try await first.setTaskEnabled(task: "docs", enabled: true)
        _ = try await first.dispatch(task: "docs")
        let runs = try await first.runs()
        let run = try XCTUnwrap(runs.runs.first)
        XCTAssertEqual(run.unread, true)
        let events = try await first.runEvents(run: run.id)
        XCTAssertEqual(events.events.first?.label, "Run started")
        try await first.markRunsRead(run: run.id)
        let read = try await first.runs(), untouched = try await second.runs()
        XCTAssertEqual(read.runs.first?.unread, false)
        XCTAssertEqual(untouched.runs.first?.unread, true)
        try await first.markRunsRead(run: nil)
        let allRead = try await first.runs()
        XCTAssertTrue(allRead.runs.allSatisfy { $0.unread == false })
    }
    func testOfflineFiresaleStartStopAreIsolatedAndPausedAccountsAreBlocked() async throws {
        let first = DemoService(), second = DemoService()
        try await first.startFiresale(account: "studio", duration: .fifteenMinutes)
        let active = try await first.firesales(), untouched = try await second.firesales()
        XCTAssertNotNil(active?.active(account: "studio"))
        XCTAssertNil(untouched?.active(account: "studio"))
        do { try await first.startFiresale(account: "studio", duration: .twoHours); XCTFail("Duplicate demo sale") } catch {}
        try await first.stopFiresale(account: "studio")
        await first.control(account: "studio", action: "pause")
        do { try await first.startFiresale(account: "studio", duration: .fifteenMinutes); XCTFail("Paused account started") } catch {}
        let ended = try await first.firesales()
        XCTAssertNil(ended?.active(account: "studio"))
    }
}
