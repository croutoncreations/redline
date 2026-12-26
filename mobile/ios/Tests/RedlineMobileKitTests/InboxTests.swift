import XCTest
@testable import RedlineMobileKit

@MainActor
final class InboxTests: XCTestCase {
    func testOpenDraftAndQueueLifecycle() async throws {
        let inbox = InboxModel(service: DemoInbox())
        await inbox.refresh()
        let first = try XCTUnwrap(inbox.items.first)
        XCTAssertEqual(inbox.unread, 1)
        XCTAssertTrue(inbox.requireReview)
        let saved = await inbox.perform(.save(first.id, "New draft"))
        XCTAssertTrue(saved)
        XCTAssertEqual(inbox.items.first?.prompt, "New draft")
        let rejected = await inbox.perform(.queue(first.id, "", "", "", false))
        XCTAssertFalse(rejected)
        let queued = await inbox.perform(.queue(first.id, "local", "New draft", "Please review", true))
        XCTAssertTrue(queued)
        XCTAssertEqual(inbox.unread, 0)
        XCTAssertTrue(inbox.items.isEmpty)
        inbox.filter = .done
        await inbox.refresh()
        XCTAssertEqual(inbox.items.first?.state, "queued")
        _ = await inbox.perform(.undo(first.id))
        inbox.filter = .open
        await inbox.refresh()
        _ = await inbox.perform(.reset(first.id))
        XCTAssertEqual(inbox.items.first?.prompt, first.proposedPrompt)
    }

    func testMarkReadDoesNotQueueAndSnoozeAndRestoreMoveBetweenFilters() async throws {
        let inbox = InboxModel(service: DemoInbox())
        await inbox.refresh()
        let id = try XCTUnwrap(inbox.items.first?.id)
        _ = await inbox.perform(.read(nil))
        XCTAssertEqual(inbox.unread, 0)
        XCTAssertEqual(inbox.items.first?.state, "proposed")
        _ = await inbox.perform(.snooze(id, "3d"))
        XCTAssertTrue(inbox.items.isEmpty)
        inbox.filter = .snoozed
        await inbox.refresh()
        XCTAssertEqual(inbox.items.first?.id, id)
        _ = await inbox.perform(.dismiss(id))
        _ = await inbox.perform(.restore(id))
        inbox.filter = .open
        await inbox.refresh()
        XCTAssertEqual(inbox.items.first?.id, id)
        inbox.invalidate()
        let stale = await inbox.perform(.dismiss(id))
        XCTAssertFalse(stale)
    }

    func testUnavailableDefaultRequiresAnExplicitAvailableProfile() throws {
        let options = try MobileJSON.decode(FollowupTargets.self, from: """
        {"default_target":"source","default_error":"Offline","targets":[
          {"profile_id":"a","available":false,"reason":"Offline"},
          {"profile_id":"b","available":true,"known":true,"weekly_remaining":0.3}]}
        """)
        XCTAssertFalse(options.canQueue(on: ""))
        XCTAssertFalse(options.canQueue(on: "a"))
        XCTAssertFalse(options.canQueue(on: "missing"))
        XCTAssertTrue(options.canQueue(on: "b"))
        XCTAssertEqual(options.defaultDetail, "Offline")
    }
}
