import XCTest
import RedlineCore
import RedlineMobileKit
import UserNotifications
@testable import Redline

@MainActor
final class RemainingParityTests: XCTestCase {
    func testLateAccountReadCannotRestoreAnInvalidatedSession() async throws {
        let source = DeferredAccounts()
        let model = AccountsModel(service: source)
        let task = Task { await model.refresh() }
        await source.wait()
        model.invalidate()
        try await source.finish()
        await task.value
        XCTAssertNil(model.data); XCTAssertNil(model.error); XCTAssertFalse(model.loading)
    }
    func testNotificationClaimsSurviveRestartAndDoNotReplayFailedActions() async {
        let name = "redline.action-tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: name)!
        defer { defaults.removePersistentDomain(forName: name) }
        let request = NotificationActionRequest(deliveryID: 42, operation: .start, pairingBinding: "test-binding")
        let first = NotificationActionCoordinator(ledger: NotificationActionLedger(defaults: defaults))
        let count = ActionCounter()
        let result = await first.execute(request, current: { true }) { await count.increment(); throw URLError(.timedOut) }
        XCTAssertEqual(result, .failed)
        let restarted = NotificationActionCoordinator(ledger: NotificationActionLedger(defaults: defaults))
        let duplicate = await restarted.execute(request, current: { true }) { await count.increment() }
        XCTAssertEqual(duplicate, .duplicate)
        let total = await count.total
        XCTAssertEqual(total, 1)
    }
    func testStaleNotificationActionsNeverExecute() async {
        let name = "redline.stale-action-tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: name)!
        defer { defaults.removePersistentDomain(forName: name) }
        let coordinator = NotificationActionCoordinator(ledger: NotificationActionLedger(defaults: defaults))
        let count = ActionCounter()
        let result = await coordinator.execute(.init(deliveryID: 42, operation: .start, pairingBinding: "old"), current: { false }) { await count.increment() }
        XCTAssertEqual(result, .stale)
        let total = await count.total; XCTAssertEqual(total, 0)
        let flag = CurrentPairingFlag()
        let late = await coordinator.execute(.init(deliveryID: 43, operation: .start, pairingBinding: "test-late"), current: { flag.current }) { flag.clear() }
        XCTAssertEqual(late, .stale, "An action finishing after unpair must not produce a new alert")
    }
    func testNotificationLedgerDoesNotEvictFreshClaimsOrReplayOnClockRollback() {
        let name = "redline.ledger-tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: name)!
        defer { defaults.removePersistentDomain(forName: name) }
        let ledger = NotificationActionLedger(defaults: defaults)
        let first = NotificationActionRequest(deliveryID: 1, operation: .start, pairingBinding: "test")
        XCTAssertTrue(ledger.claim(first, now: Date(timeIntervalSince1970: 1000)))
        XCTAssertFalse(ledger.claim(first, now: Date(timeIntervalSince1970: 900)))
        for id in 2...256 { XCTAssertTrue(ledger.claim(.init(deliveryID: Int64(id), operation: .start, pairingBinding: "test"), now: Date(timeIntervalSince1970: 1100))) }
        XCTAssertFalse(ledger.claim(.init(deliveryID: 257, operation: .start, pairingBinding: "test"), now: Date(timeIntervalSince1970: 1200)))
        XCTAssertFalse(ledger.claim(first, now: Date(timeIntervalSince1970: 1200)))
    }
    func testBackgroundCategoriesRequireUnlockAndDoNotOpenAppForMutations() async {
        let categories = await UNUserNotificationCenter.current().notificationCategories()
        for id in [NotificationPolicy.startCategory, NotificationPolicy.stopCategory] {
            let action = categories.first { $0.identifier == id }?.actions.first
            XCTAssertNotNil(action)
            XCTAssertEqual(action?.options.contains(.authenticationRequired), true)
            XCTAssertEqual(action?.options.contains(.foreground), false)
        }
    }
    func testNotificationPairingGateFollowsActualKeychainUnpairAndRePair() throws {
        let store = KeychainPairingStore(service: "redline.notification-gate.\(UUID().uuidString)")
        defer { try? store.clear() }
        let request = try MobileJSON.decode(PairingRequest.self, from: #"{"base_url":"http://127.0.0.1:17446","pairing_token":"fixture"}"#)
        let one = PairingConfiguration(request: request, token: "fixture-one"), two = PairingConfiguration(request: request, token: "fixture-two")
        try store.save(one)
        let expired = NotificationPairingGate(pairing: one, store: store, expiresAt: Date().addingTimeInterval(-1), enabled: { true })
        XCTAssertFalse(expired.allowed())
        let gate = NotificationPairingGate(pairing: one, store: store, enabled: { true })
        XCTAssertTrue(gate.allowed())
        try store.clear(); XCTAssertFalse(gate.allowed())
        try store.save(two); XCTAssertFalse(gate.allowed())
        let disabled = NotificationPairingGate(pairing: two, store: store, enabled: { false })
        XCTAssertFalse(disabled.allowed())
    }
    nonisolated func testNotificationGateKeepsItsDeclaredGoInterfaceAcrossNativeBridge() throws {
        let client = try XCTUnwrap(CoreNewClient("", "fixture-session"))
        let gate = DecliningGate()
        let bridge = RLRelayFallback { method, _, _, _, _ in
            XCTAssertEqual(method, "GET", "Gate must prevent mutation after its authenticated fetch")
            let data: [[String: Any]] = [["id":42,"event_type":"reset.announced","created_at":ISO8601DateFormatter().string(from: Date()),"payload":["data":["kind":"PROMISED","key":"known"]]]]
            let bytes = try! JSONSerialization.data(withJSONObject: data)
            return "200 " + String(decoding: bytes, as: UTF8.self)
        }
        client.setRelayFallback(bridge)
        XCTAssertThrowsError(try client.performNotificationAction(42, action: "start", gate: gate))
        XCTAssertEqual(gate.calls, 2)
    }
}

private actor ActionCounter {
    private(set) var total = 0
    func increment() { total += 1 }
}
private final class DecliningGate: NSObject, CoreNotificationActionGateProtocol {
    private let lock = NSLock()
    private var count = 0
    var calls: Int { lock.lock(); defer { lock.unlock() }; return count }
    func allowed() -> Bool { lock.lock(); defer { lock.unlock() }; count += 1; return count == 1 }
}
private final class CurrentPairingFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var value = true
    var current: Bool { lock.lock(); defer { lock.unlock() }; return value }
    func clear() { lock.lock(); value = false; lock.unlock() }
}
private actor DeferredAccounts: AccountService {
    private var continuation: CheckedContinuation<AccountsView, Error>?
    private var waiter: CheckedContinuation<Void, Never>?
    func accounts() async throws -> AccountsView {
        try await withCheckedThrowingContinuation { continuation = $0; waiter?.resume(); waiter = nil }
    }
    func wait() async { if continuation == nil { await withCheckedContinuation { waiter = $0 } } }
    func finish() async throws { continuation?.resume(returning: try await DemoAccountService().accounts()); continuation = nil }
    func discoverAccounts(provider: AccountProvider) async throws -> AccountDiscovery { try await DemoAccountService().discoverAccounts(provider: provider) }
    func changeAccount(_ change: AccountChange) async throws -> AccountsView { try await DemoAccountService().changeAccount(change) }
}
