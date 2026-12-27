import Foundation
import RedlineCore
import RedlineMobileKit

/// Persistent claims contain opaque pairing hashes and IDs, never credentials,
/// titles or targets. Claim before sending so a duplicate callback cannot repeat
/// an action after an uncertain response or process restart.
final class NotificationActionLedger: @unchecked Sendable {
    private let lock = NSLock()
    private let defaults: UserDefaults
    init(defaults: UserDefaults = .standard) { self.defaults = defaults }
    func claim(_ request: NotificationActionRequest, now: Date = Date()) -> Bool {
        lock.lock(); defer { lock.unlock() }
        var records = (defaults.dictionary(forKey: "notificationActionClaims") as? [String: Double] ?? [:])
            .filter { now.timeIntervalSince1970 - $0.value <= 172800 }
        guard records[request.ledgerKey] == nil else { return false }
        // Fail closed at capacity; evicting a fresh claim would allow replay.
        guard records.count < 256 else { return false }
        records[request.ledgerKey] = now.timeIntervalSince1970
        defaults.set(records, forKey: "notificationActionClaims")
        return true
    }
}

actor NotificationActionCoordinator {
    enum Outcome: Sendable, Equatable { case success, failed, duplicate, stale }
    static let shared = NotificationActionCoordinator()
    private let ledger: NotificationActionLedger
    init(ledger: NotificationActionLedger = NotificationActionLedger()) { self.ledger = ledger }
    func execute(_ request: NotificationActionRequest, current: @Sendable () -> Bool, operation: @Sendable () async throws -> Void) async -> Outcome {
        guard current() else { return .stale }
        guard ledger.claim(request) else { return .duplicate }
        do { try await operation(); return current() ? .success : .stale }
        catch { return current() ? .failed : .stale }
    }
}

final class NotificationPairingGate: NSObject, CoreNotificationActionGateProtocol, @unchecked Sendable {
    private let pairing: PairingConfiguration
    private let store: KeychainPairingStore
    private let enabled: @Sendable () -> Bool
    private let expiresAt: Date?
    init(pairing: PairingConfiguration, store: KeychainPairingStore = KeychainPairingStore(), expiresAt: Date? = nil,
         enabled: @escaping @Sendable () -> Bool = { UserDefaults.standard.bool(forKey: "notificationsEnabled") }) {
        self.pairing = pairing; self.store = store; self.enabled = enabled; self.expiresAt = expiresAt
    }
    func allowed() -> Bool {
        (expiresAt.map { Date() < $0 } ?? true) && enabled() && (try? store.load()) == pairing
    }
}
