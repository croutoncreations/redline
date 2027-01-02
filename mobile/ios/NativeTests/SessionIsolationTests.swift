import XCTest
import SwiftUI
import RedlineMobileKit
@testable import Redline

@MainActor
final class SessionIsolationTests: XCTestCase {
    func testBackgroundResponseCompletesOnMainAfterHandling() async {
        let handled = XCTestExpectation(description: "Action finished")
        let completed = XCTestExpectation(description: "UIKit notified")
        completed.assertForOverFulfill = true
        await Task.detached {
            PushAppDelegate.processResponse {
                await Task.yield()
                handled.fulfill()
            } completion: {
                XCTAssertTrue(Thread.isMainThread)
                completed.fulfill()
            }
        }.value
        await fulfillment(of: [handled, completed], timeout: 3, enforceOrder: true)
    }

    func testUnavailableHostedSessionOffersOfflineDemoWithoutEnteringIt() async {
        let model = AppModel(service: DemoService())
        model.unpair()
        await model.pair("invalid", hosted: true)
        XCTAssertFalse(model.connected)
        XCTAssertFalse(model.isDemo)
        XCTAssertTrue(model.pairingError?.contains("Explore demo") == true)
        await model.pair("invalid")
        XCTAssertFalse(model.pairingError?.contains("Explore demo") == true)
    }

    func testHostedQueueStartsOnPersonalAndPreservesExplicitSelection() throws {
        let view = try MobileJSON.decode(UsageView.self, from: #"{"providers":[{"id":"view","provider":"claude","label":"Status line"},{"id":"side","provider":"codex","label":"Side","stale":true},{"id":"codex-main","provider":"codex","label":"Personal"}]}"#)
        XCTAssertEqual(AppModel.queueAccount(in: view, selected: "", hosted: true), "codex-main")
        XCTAssertEqual(AppModel.queueAccount(in: view, selected: "view", hosted: false), "side")
        XCTAssertEqual(AppModel.queueAccount(in: view, selected: "side", hosted: true), "side")
        XCTAssertEqual(AppModel.queueAccount(in: view, selected: "", hosted: false), "side")
    }

    func testStatusLineOnlyDesktopHasNoQueueSelection() throws {
        let view = try MobileJSON.decode(UsageView.self, from: #"{"providers":[{"id":"only","provider":"claude","label":"Status line"}]}"#)
        XCTAssertEqual(AppModel.queueAccount(in: view, selected: "only", hosted: false), "")
    }

    func testPendingNotificationNavigatesExactlyOnceOnSessionAppearance() async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        let push = PushState(defaults: UserDefaults(suiteName: UUID().uuidString)!, unregister: {})
        let model = AppModel(service: DemoService())
        model.enterDemo()
        push.opened = ("job", UUID())
        window.rootViewController = UIHostingController(rootView: SessionView(model: model, push: push))
        window.isHidden = false
        defer { window.isHidden = true; window.rootViewController = nil }
        let consumed = await waitUntil { model.tab == .runs && push.opened == nil }
        XCTAssertTrue(consumed, "A tap delivered before the session appeared must open Runs")
        model.tab = .usage
        window.rootViewController = UIHostingController(rootView: SessionView(model: model, push: push))
        try await Task.sleep(for: .milliseconds(100))
        XCTAssertEqual(model.tab, .usage, "Reattaching must not consume an old tap")
        push.opened = ("job", UUID())
        let repeated = await waitUntil { model.tab == .runs && push.opened == nil }
        XCTAssertTrue(repeated, "A later tap of the same kind must still navigate")
    }

    func testRepeatedNotificationOfTheSameKindIsANewNavigationEvent() {
        // onChange only fires on a changed value: two job alerts in a row must differ.
        let push = PushState.shared
        push.opened = ("job", UUID()); let first = push.opened?.id
        push.opened = nil
        push.opened = ("job", UUID())
        XCTAssertNotEqual(first, push.opened?.id)
        push.opened = nil
        let model = AppModel(service: ControlledService())
        model.tab = .usage; model.openNotification(kind: "job")
        XCTAssertEqual(model.tab, .runs)
        model.openNotification(kind: "reset")
        XCTAssertEqual(model.tab, .usage)
    }

    func testResetAlertOpensItsResetAndUnpairClosesIt() {
        let model = AppModel(service: DemoService())
        model.tab = .runs
        model.openNotification(kind: "reset", resets: "announcement:1")
        XCTAssertEqual(model.tab, .usage)
        XCTAssertEqual(model.resetsRequest?.target, "announcement:1")
        let first = model.resetsRequest
        model.openNotification(kind: "reset", resets: nil)
        XCTAssertEqual(model.resetsRequest?.target, "")
        XCTAssertNotEqual(model.resetsRequest, first)
        model.openNotification(kind: "job")
        XCTAssertNil(model.resetsRequest)
        model.openNotification(kind: "firesale", resets: "announcement:1")
        model.unpair()
        XCTAssertNil(model.resetsRequest)
        XCTAssertNil(model.resetsModel)
    }

    func testCancelledRefreshCannotSupersedeAnActiveRead() async throws {
        let source = ControlledService()
        let model = AppModel(service: source)
        let active = Task { await model.refreshUsage() }
        await source.waitForRequest()
        let cancelled = Task { await model.refreshUsage() }
        cancelled.cancel(); await cancelled.value
        try await source.succeed(); await active.value
        XCTAssertFalse(model.snapshotStale)
        let cancelledCalls = await source.cancelledUsageCalls
        XCTAssertEqual(cancelledCalls, 0)
    }

    func testResumeAutomaticallyRefetchesTheSnapshotAndIgnoresLateSuspendedRead() async throws {
        let source = ControlledService(holdStream: true)
        let model = AppModel(service: source)
        let initial = Task { await model.refreshUsage() }
        await source.waitForRequest(); try await source.succeed(); await initial.value
        let late = Task { await model.refreshUsage() }
        await source.waitForRequest()
        model.suspendForeground()
        XCTAssertTrue(model.snapshotStale)
        let resumed = Task { await model.runForeground(pollInterval: .seconds(600)) }
        await source.waitForRequest()
        try await source.resolve(at: 2, empty: false)
        await source.waitForStream()
        XCTAssertFalse(model.snapshotStale)
        try await source.resolve(at: 1, empty: true); await late.value
        XCTAssertFalse(model.usageData?.providers.isEmpty ?? true)
        XCTAssertFalse(model.snapshotStale)
        resumed.cancel(); await resumed.value
    }

    func testDirectPollAfterRelayRestartsLiveStream() async throws {
        let source = ControlledService(holdStream: true)
        let model = AppModel(service: source)
        let loop = Task { await model.runForeground(pollInterval: .milliseconds(100)) }
        await source.waitForRequest()
        try await source.succeed()
        await source.waitForStream()
        await source.finishWithRelay()
        await source.waitForRequest()
        try await source.succeed()
        let restarted = await waitUntil { await source.streamCount == 2 }
        loop.cancel()
        await source.finishPending()
        await loop.value
        XCTAssertTrue(restarted)
    }

    func testLiveStreamWithoutFreshDataDoesNotPreventAutomaticRecovery() async throws {
        let source = ControlledService(holdStream: true)
        let model = AppModel(service: source)
        let loop = Task { await model.runForeground(pollInterval: .milliseconds(10)) }
        await source.waitForRequest(); try await source.succeed()
        await source.waitForStream()
        await source.emit(.state("reconnecting"))
        await source.emit(.state("live"))
        let requested = await waitUntil { await source.usageCount >= 2 }
        XCTAssertTrue(requested, "A stale snapshot must be fetched even if the socket says live")
        if requested { try await source.succeed() }
        let recovered = await waitUntil { !model.snapshotStale }
        XCTAssertTrue(recovered)
        loop.cancel(); await loop.value
    }

    private func waitUntil(_ condition: () async -> Bool) async -> Bool {
        let clock = ContinuousClock(), deadline = ContinuousClock.now.advanced(by: .seconds(2))
        while clock.now < deadline {
            if await condition() { return true }
            try? await Task.sleep(for: .milliseconds(1))
        }
        return await condition()
    }

    func testLateUsageResultCannotRestoreDataAfterUnpairing() async throws {
        let source = ControlledService()
        let model = AppModel(service: source)
        let pending = Task { await model.refreshUsage() }
        await source.waitForRequest()
        model.unpair()
        try await source.succeed()
        await pending.value
        XCTAssertNil(model.usageData)
        XCTAssertFalse(model.connected)
        XCTAssertFalse(model.usageLoading)
    }

    func testConnectionFailureKeepsLastSnapshotButMarksItOutOfDate() async throws {
        let source = ControlledService()
        let model = AppModel(service: source)
        let first = Task { await model.refreshUsage() }
        await source.waitForRequest(); try await source.succeed(); await first.value
        XCTAssertFalse(model.snapshotStale)
        let second = Task { await model.refreshUsage() }
        await source.waitForRequest(); await source.fail(); await second.value
        XCTAssertNotNil(model.usageData)
        XCTAssertTrue(model.snapshotStale)
        XCTAssertNotNil(model.usageError)
        XCTAssertTrue(model.connectionLabel.contains("Last received"))
    }

    func testSupersededRefreshCannotOverwriteTheNewerSnapshot() async throws {
        let source = ControlledService()
        let model = AppModel(service: source)
        let first = Task { await model.refreshUsage() }
        await source.waitForRequest()
        let second = Task { await model.refreshUsage() }
        await source.waitForRequest()
        try await source.resolve(at: 1, empty: true); await second.value
        try await source.resolve(at: 0, empty: false); await first.value
        XCTAssertEqual(model.usageData?.providers.count, 0)
        XCTAssertFalse(model.usageLoading)
    }

    func testLateTaskAndFiresaleReadsCannotRestoreDataAfterUnpairing() async throws {
        let source = ControlledService()
        let model = AppModel(service: source)
        let tasks = Task { await model.refreshTasks() }, sales = Task { await model.refreshFiresales() }
        await source.waitForTasks(); await source.waitForFiresales()
        model.unpair()
        try await source.resolveOperations()
        await tasks.value; await sales.value
        XCTAssertNil(model.taskData); XCTAssertNil(model.firesaleData)
        XCTAssertFalse(model.tasksLoading); XCTAssertFalse(model.firesalesLoading)
    }

    func testFailedFiresaleActionStaysVisibleAndDoesNotRetry() async throws {
        let source = ControlledService()
        let model = AppModel(service: source)
        let usage = Task { await model.refreshUsage() }
        await source.waitForRequest(); try await source.succeed(); await usage.value
        let sales = Task { await model.refreshFiresales() }
        await source.waitForFiresales(); try await source.resolveOperations(); await sales.value
        let result = await model.startFiresale(account: "studio", duration: .fifteenMinutes)
        XCTAssertFalse(result)
        XCTAssertNotNil(model.firesaleData)
        XCTAssertNotNil(model.firesalesError)
        XCTAssertFalse(model.firesaleActionsAvailable)
        _ = await model.startFiresale(account: "studio", duration: .fifteenMinutes)
        let count = await source.startCount
        XCTAssertEqual(count, 1, "A failed or uncertain mutation must not be retried automatically")
    }
    func testRetryForOneReadMarkerNeverClearsOtherUnreadRuns() async {
        let source = ControlledService()
        let model = AppModel(service: source)
        await model.markRunsRead(run: "demo-run-1")
        XCTAssertNotNil(model.readError)
        await model.retryMarkingRead()
        let requests = await source.markedRuns
        XCTAssertEqual(requests.count, 2)
        XCTAssertEqual(requests.compactMap { $0 }, ["demo-run-1", "demo-run-1"])
    }
}

private actor ControlledService: MobileService {
    private let holdStream: Bool
    private var stream: AsyncStream<UsageEvent>.Continuation?
    private var streamWaiter: CheckedContinuation<Void, Never>?
    private(set) var cancelledUsageCalls = 0
    var usageCount: Int { requests.count }
    init(holdStream: Bool = false) { self.holdStream = holdStream }
    func waitForStream() async { if stream == nil { await withCheckedContinuation { streamWaiter = $0 } } }
    private(set) var streamCount = 0
    func finishWithRelay() {
        stream?.yield(.state("relayed"))
        stream?.finish()
    }
    func finishPending() {
        for request in requests { request?.resume(throwing: CancellationError()) }
        requests.removeAll()
    }
    func emit(_ event: UsageEvent) { stream?.yield(event) }
    private var requests: [CheckedContinuation<UsageView, Error>?] = []
    private var waiter: CheckedContinuation<Void, Never>?
    private var observed = 0
    private var pendingTasks: CheckedContinuation<TaskList, Error>?
    private var pendingFiresales: CheckedContinuation<FiresalesView?, Error>?
    private var tasksWaiter: CheckedContinuation<Void, Never>?
    private var firesalesWaiter: CheckedContinuation<Void, Never>?
    private(set) var startCount = 0
    private(set) var markedRuns: [String?] = []
    func usage() async throws -> UsageView {
        if Task.isCancelled { cancelledUsageCalls += 1; return try await DemoService().usage() }
        return try await withCheckedThrowingContinuation { continuation in
            requests.append(continuation)
            waiter?.resume(); waiter = nil
        }
    }
    func waitForRequest() async {
        if requests.count > observed { observed = requests.count; return }
        await withCheckedContinuation { waiter = $0 }
        observed = requests.count
    }
    func succeed() throws { try resolve(at: requests.count - 1, empty: false) }
    func resolve(at index: Int, empty: Bool) throws {
        let view = try MobileJSON.decode(UsageView.self, from: empty ? #"{"providers":[]}"# : DemoService.fixture("usage"))
        requests[index]?.resume(returning: view); requests[index] = nil
    }
    func fail() {
        if let pending = requests.last, let pending { pending.resume(throwing: URLError(.notConnectedToInternet)) }
        requests[requests.count - 1] = nil
    }
    func queue(account: String) async throws -> QueueView { try await DemoService().queue(account: account) }
    func runs() async throws -> RunList { try await DemoService().runs() }
    func logs(run: String, stream: String) -> String { "" }
    func dispatch(task: String) async throws -> DispatchResult { try await DemoService().dispatch(task: task) }
    func control(account: String, action: String) {}
    func tasks() async throws -> TaskList {
        try await withCheckedThrowingContinuation { pendingTasks = $0; tasksWaiter?.resume(); tasksWaiter = nil }
    }
    func waitForTasks() async { if pendingTasks == nil { await withCheckedContinuation { tasksWaiter = $0 } } }
    func waitForFiresales() async { if pendingFiresales == nil { await withCheckedContinuation { firesalesWaiter = $0 } } }
    func resolveOperations() async throws {
        let demo = DemoService()
        let tasks = try await demo.tasks(), sales = try await demo.firesales()
        pendingTasks?.resume(returning: tasks); pendingTasks = nil
        pendingFiresales?.resume(returning: sales); pendingFiresales = nil
    }
    func setTaskEnabled(task: String, enabled: Bool) {}
    func firesales() async throws -> FiresalesView? {
        if holdStream { return try await DemoService().firesales() }
        return try await withCheckedThrowingContinuation { pendingFiresales = $0; firesalesWaiter?.resume(); firesalesWaiter = nil }
    }
    func startFiresale(account: String, duration: FiresaleDuration) throws { startCount += 1; throw URLError(.notConnectedToInternet) }
    func stopFiresale(account: String) {}
    func runEvents(run: String) async throws -> RunEventsView { try await DemoService().runEvents(run: run) }
    func markRunsRead(run: String?) throws {
        markedRuns.append(run)
        if markedRuns.count == 1 { throw URLError(.notConnectedToInternet) }
    }
    func usageEvents() -> AsyncStream<UsageEvent> {
        guard holdStream else { return AsyncStream { $0.finish() } }
        streamCount += 1
        return AsyncStream { stream = $0; streamWaiter?.resume(); streamWaiter = nil }
    }
    func close() {}
}

private actor RegistrationSpy: PushRegistrationService {
    private(set) var tokens: [String] = []
    var delivery: String
    private(set) var filters: [String] = []
    init(delivery: String = "push_unavailable") { self.delivery = delivery }
    private(set) var removals = 0
    func registerPush(token: String, sandbox: Bool, muted: String) throws -> String {
        filters.append(muted)
        tokens.append(token)
        defer { delivery = "configured" }
        return delivery
    }
    func unregisterPush() throws {
        removals += 1
        if removals == 1 { throw URLError(.notConnectedToInternet) }
    }
}

extension SessionIsolationTests {
    func testPushCategoriesRequireSupportAndResetAfterUnpair() async throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set(true, forKey: "notificationsEnabled")
        let push = PushState(defaults: defaults, unregister: {})
        let desktop = RegistrationSpy(delivery: "unknown|unfiltered")
        push.receivedToken("a")
        await push.synchronize(with: desktop)
        XCTAssertFalse(push.supportsFilters)
        push.setTopic(.jobs, enabled: false)
        XCTAssertTrue(push.muted.isEmpty)
        push.receivedToken("a")
        await push.synchronize(with: desktop)
        XCTAssertTrue(push.supportsFilters)
        push.setTopic(.jobs, enabled: false)
        push.setTopic(.errors, enabled: false)
        await push.synchronize(with: desktop)
        let filters = await desktop.filters
        XCTAssertEqual(filters, ["", "", "errors,jobs"])
        XCTAssertEqual(PushState(defaults: defaults, unregister: {}).muted, [.jobs, .errors])
        push.forgetPairing()
        XCTAssertTrue(PushState(defaults: defaults, unregister: {}).muted.isEmpty)
        XCTAssertFalse(PushState(defaults: defaults, unregister: {}).supportsFilters)
    }

    func testOfflineRelaunchAndFilterDowngradePreserveDeliveryStatus() async throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set(true, forKey: "notificationsEnabled")
        let push = PushState(defaults: defaults, unregister: {})
        push.receivedToken("a")
        await push.synchronize(with: RegistrationSpy())
        let reopened = PushState(defaults: defaults, unregister: {})
        XCTAssertTrue(reopened.supportsFilters)
        reopened.setTopic(.errors, enabled: false)
        XCTAssertTrue(reopened.muted.contains(.errors))
        for (delivery, hint) in [("push_unavailable", "Set up push"), ("notifications_disabled", "Enable notifications"), ("configured", "configured")] {
            let older = RegistrationSpy(delivery: delivery + "|unfiltered")
            reopened.receivedToken("a")
            await reopened.synchronize(with: older)
            let filters = await older.filters
            XCTAssertEqual(filters, ["errors"])
            XCTAssertTrue(reopened.status.contains(hint))
            XCTAssertTrue(reopened.status.contains("filters"))
            XCTAssertFalse(reopened.supportsFilters)
            XCTAssertFalse(PushState(defaults: defaults, unregister: {}).supportsFilters)
        }
    }

    func testRefreshWithSameTokenRechecksSettingsAndUnpairForgetsResults() async throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set(true, forKey: "notificationsEnabled")
        let push = PushState(defaults: defaults, unregister: {})
        let desktop = RegistrationSpy()
        push.receivedToken("a")
        await push.synchronize(with: desktop)
        XCTAssertTrue(push.status.contains("Set up push"))
        await push.synchronize(with: desktop)
        push.receivedToken("a")
        await push.synchronize(with: desktop)
        let registrations = await desktop.tokens
        XCTAssertEqual(registrations, ["a", "a"])
        XCTAssertTrue(push.status.contains("configured"))
        push.opened = ("job", UUID())
        push.actionResult("Firesale started")
        push.forgetPairing()
        push.receivedToken("late")
        await push.synchronize(with: desktop)
        XCTAssertFalse(push.enabled)
        XCTAssertNil(push.opened)
        XCTAssertNil(push.lastActionResult)
        XCTAssertFalse(defaults.bool(forKey: "notificationsEnabled"))
        XCTAssertNil(defaults.string(forKey: "lastNotificationActionResult"))
        let finalTokens = await desktop.tokens
        XCTAssertEqual(finalTokens, registrations)
    }

    func testMissingTokenTimesOutAndDeniedPermissionRequestsCleanup() async throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set(true, forKey: "notificationsEnabled")
        let push = PushState(defaults: defaults, unregister: {})
        push.waitForToken(timeout: .milliseconds(1))
        let timedOut = await waitUntil { push.status.contains("Still waiting") }
        XCTAssertTrue(timedOut)
        let desktop = RegistrationSpy()
        push.receivedToken("late")
        await push.synchronize(with: desktop)
        XCTAssertTrue(push.status.contains("Set up push"))
        push.permissionDenied()
        XCTAssertFalse(push.enabled)
        XCTAssertTrue(push.needsRemoteRemoval)
        await push.synchronize(with: desktop)
        let removals = await desktop.removals
        XCTAssertEqual(removals, 1)
    }

    func testUnpairOnlyRequestsRemovalForEnabledOrPendingAlerts() throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        XCTAssertFalse(PushState(defaults: defaults, unregister: {}).needsRemoteRemoval)
        defaults.set(true, forKey: "notificationsEnabled")
        let push = PushState(defaults: defaults, unregister: {})
        XCTAssertTrue(push.needsRemoteRemoval)
        push.disable()
        XCTAssertTrue(push.needsRemoteRemoval)
        push.forgetPairing()
        XCTAssertFalse(push.needsRemoteRemoval)
    }

    func testOfflineDisableWarnsAndRetriesWhenMacReturns() async throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set(true, forKey: "notificationsEnabled")
        let push = PushState(defaults: defaults, unregister: {})
        let desktop = RegistrationSpy()
        push.disable()
        await push.synchronize(with: desktop)
        XCTAssertTrue(push.status.contains("could not confirm"))
        let reopened = PushState(defaults: defaults, unregister: {})
        await reopened.synchronize(with: desktop)
        await reopened.synchronize(with: desktop)
        let attempts = await desktop.removals
        XCTAssertEqual(attempts, 2)
        XCTAssertEqual(reopened.status, "Notifications are off")
    }
}

extension SessionIsolationTests {
    func testAbsentSchedulingStatusNeverPermitsAnEdit() async throws {
        let service = ControlledService()
        let model = AppModel(service: service)
        let initial = Task { await model.refreshUsage() }
        await service.waitForRequest()
        try await service.resolve(at: 0, empty: true)
        await initial.value
        XCTAssertFalse(model.snapshotStale)
        XCTAssertFalse(model.supportsScheduling)
        XCTAssertFalse(model.canSetScheduling(true))
        XCTAssertFalse(model.canSetScheduling(false))
    }

    func testAutomaticSchedulingRequiresFreshStateAndRechecksAfterChanging() async throws {
        let service = DemoService()
        let model = AppModel(service: service)
        XCTAssertFalse(model.canSetScheduling(false))
        await model.refreshUsage()
        XCTAssertTrue(model.canSetScheduling(false))
        await model.setScheduling(false)
        XCTAssertEqual(model.usageData?.schedulingEnabled, false)
        XCTAssertFalse(model.schedulingUnconfirmed)
        model.suspendForeground()
        await model.setScheduling(true)
        let actual = try await service.usage()
        XCTAssertEqual(actual.schedulingEnabled, false)
    }

    func testRejectedSchedulingEditReloadsActualStateWithoutReportingAnOutage() async throws {
        let service = ControlledService()
        let model = AppModel(service: service)
        let initial = Task { await model.refreshUsage() }
        await service.waitForRequest()
        try await service.returnScheduling(false)
        await initial.value
        let edit = Task { await model.setScheduling(true) }
        await service.waitForRequest()
        try await service.returnScheduling(false)
        await edit.value
        XCTAssertEqual(model.usageData?.schedulingEnabled, false)
        XCTAssertTrue(model.schedulingUnconfirmed)
        XCTAssertFalse(model.snapshotStale)
        model.unpair()
        XCTAssertFalse(model.schedulingUnconfirmed)
    }
}

extension ControlledService: SchedulingService {
    func setScheduling(_ enabled: Bool) throws { throw URLError(.badServerResponse) }
    func returnScheduling(_ enabled: Bool) throws {
        let view = try MobileJSON.decode(UsageView.self, from: "{\"providers\":[],\"scheduling_enabled\":\(enabled)}")
        requests[requests.count - 1]?.resume(returning: view)
        requests[requests.count - 1] = nil
    }
}
