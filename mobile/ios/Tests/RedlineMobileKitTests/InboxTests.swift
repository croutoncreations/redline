import XCTest
@testable import RedlineMobileKit

@MainActor
final class InboxTests: XCTestCase {
    func testTabNeedsACompatibleDesktopOrLocalDemo() async {
        let legacy = InboxModel(service: LegacyInbox())
        await legacy.refreshBadge()
        XCTAssertFalse(legacy.supported)
        await legacy.refresh()
        XCTAssertFalse(legacy.supported)

        let modern = InboxModel(service: InboxStub())
        XCTAssertFalse(modern.supported)
        await modern.refresh()
        XCTAssertTrue(modern.supported)

        let desktop = InboxModel(service: DowngradedInbox())
        XCTAssertFalse(desktop.supported)
        await desktop.refreshBadge()
        XCTAssertTrue(desktop.supported)
        XCTAssertEqual(desktop.unread, 2)
        await desktop.refresh()
        XCTAssertFalse(desktop.supported)
        let demo = InboxModel(service: DemoInbox())
        XCTAssertTrue(demo.supported)
    }

    func testReviewGateRecognizesDesktopConflictEnvelope() {
        XCTAssertTrue(InboxFailure.needsReview("record conflicts with current state: review required: open the follow-up and queue it from its review"))
        XCTAssertTrue(InboxFailure.needsReview("review required: open the follow-up"))
        XCTAssertFalse(InboxFailure.needsReview("record conflicts with current state: follow-up is queued"))
    }

    func testLauncherBadgeRequiresImportantUnread() async throws {
        let quiet = try MobileJSON.decode(FollowupSummary.self, from: #"{"unread":3,"unread_high":0}"#)
        XCTAssertEqual(quiet.unread, 3)
        XCTAssertEqual(quiet.launcherBadge, 0)
        let important = try MobileJSON.decode(FollowupSummary.self, from: #"{"unread":3,"unread_high":1}"#)
        XCTAssertEqual(important.launcherBadge, 3)
    }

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

    func testDefaultCanQueueWhileWaitingForCapacity() throws {
        let options = try MobileJSON.decode(FollowupTargets.self, from: """
        {"default_profile_id":"studio","targets":[
          {"profile_id":"studio","available":true,"runs_now":false,"waiting":"Waiting for capacity"}]}
        """)
        XCTAssertTrue(options.canQueue(on: ""))
        XCTAssertEqual(options.defaultDetail, "studio · Waiting for capacity")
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

private actor InboxStub: InboxService {
    private var summary: CheckedContinuation<String, Never>?
    var waitingForSummary: Bool { summary != nil }
    func release() { summary?.resume(returning: #"{"unread":42}"#); summary = nil }
    func inbox(_ request: InboxRequest) async throws -> String {
        switch request {
        case .summary: return await withCheckedContinuation { summary = $0 }
        case .list:
            let items = ["a", "b", "a"].enumerated().map { index, run in
                #"{"id":"\#(index)","run_id":"\#(run)","title":"Title","severity":"low","finding":{"summary":"Finding"},"proposed_prompt":"Draft","prompt":"","read":false,"state":"proposed"}"#
            }.joined(separator: ",")
            return #"{"summary":{"unread":3},"items":[\#(items)]}"#
        case .settings: throw InboxFailure.unsupported
        default: throw InboxFailure.unavailable
        }
    }
}

extension InboxTests {
    func testStaleSummaryCannotReplaceInboxBadgeAndMissingSettingsRequireReview() async {
        let service = InboxStub()
        let inbox = InboxModel(service: service)
        let summary = Task { await inbox.refreshBadge() }
        while !(await service.waitingForSummary) { await Task.yield() }
        await inbox.refresh()
        await service.release()
        await summary.value
        XCTAssertEqual(inbox.unread, 3)
        XCTAssertTrue(inbox.requireReview)
        XCTAssertEqual(inbox.groups.map { $0.map(\.id) }, [["0", "2"], ["1"]])
    }
}

private struct LegacyInbox: InboxService {
    func inbox(_ request: InboxRequest) async throws -> String { throw InboxFailure.unsupported }
}

private struct DowngradedInbox: InboxService {
    func inbox(_ request: InboxRequest) async throws -> String {
        if case .summary = request { return #"{"unread":2}"# }
        throw InboxFailure.unsupported
    }
}
