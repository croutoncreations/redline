import CryptoKit
import Foundation

/// One instance per foreground session. Repeated polls never advance the baseline.
public final class ReviewPrompt {
    private let defaults: UserDefaults
    private let previous: Set<Data>
    private var eligible = false
    private static let historyKey = "review.completed"

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        previous = Set(defaults.array(forKey: Self.historyKey) as? [Data] ?? [])
    }

    public func observe(_ history: RunList, isDemo: Bool) -> Bool {
        eligible = false
        guard !isDemo else { return false }
        // Keep only fingerprints for the current recent history, never job names or logs.
        let completed = Set(history.runs.compactMap { run -> Data? in
            guard !run.id.isEmpty, run.status == .succeeded || run.status == .failed else { return nil }
            return Data(SHA256.hash(data: Data(run.id.utf8)))
        })
        defaults.set(Array(completed), forKey: Self.historyKey)
        eligible = !previous.isEmpty && completed.count >= 3 && !completed.isSubset(of: previous)
            && (history.runningCount ?? 0) == 0 && !history.runs.contains { $0.running }
        return eligible
    }

    public func forgetHistory() {
        defaults.removeObject(forKey: Self.historyKey)
        eligible = false
    }

    /// Record the attempt before invoking StoreKit, even if the system suppresses it.
    public func claim(version: String, now: Date = Date()) -> Bool {
        guard eligible, !version.isEmpty, defaults.string(forKey: "review.version") != version else { return false }
        if let last = defaults.object(forKey: "review.date") as? Date,
           now.timeIntervalSince(last) < 120 * 86_400 { return false }
        defaults.set(version, forKey: "review.version")
        defaults.set(now, forKey: "review.date")
        eligible = false
        return true
    }
}
