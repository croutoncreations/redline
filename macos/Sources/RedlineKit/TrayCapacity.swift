import Foundation

/// One window on the remaining-allowance scale shared by bars and rings.
public struct TrayMeter: Sendable {
    public let window: AccountTrayWindow
    public let label: String
    public let mark: Int?
    public var percent: Int? { window.percent }
    public var gap: Int? {
        guard let percent, let mark else { return nil }
        return percent - mark
    }
    /// Percentage points relative to even spend, including small on-pace differences.
    public var signedGap: String {
        guard let gap else { return "—" }
        if gap == 0 { return "0" }
        return gap > 0 ? "+\(gap)" : "−\(-gap)"
    }

    public var resetText: String {
        if window.outOfDate { return "last known" }
        if window.reset == "first use" { return "not started" }
        if window.reset.isEmpty { return "—" }
        return window.reset
    }

    public var pace: String {
        guard let gap else { return "" }
        if gap >= 15 { return "\(gap) pts spare" }
        if gap < -5 { return "\(-gap) pts behind" }
        return "On pace"
    }

    public init(_ window: AccountTrayWindow, _ raw: UsageWindow?, label: String, period: Int, now: Date) {
        self.window = window
        self.label = label
        let duration = Double(raw?.periodSeconds ?? period)
        guard window.percent != nil, duration > 0, let reset = TrayTime.parse(raw?.resetsAt),
              reset > now, reset.timeIntervalSince(now) < duration else {
            mark = nil
            return
        }
        mark = Int((reset.timeIntervalSince(now) / duration * 100).rounded())
    }
}

public struct TrayResetBadge: Sendable {
    public let count: Int
    public let stale: Bool
    public let expiry: String?
    public let soon: Bool

    public init?(_ snapshot: UsageSnapshot?, status: AccountTrayStatus, now: Date) {
        guard status != .signedOut, let snapshot, let count = snapshot.bankedResets, count > 0 else { return nil }
        self.count = count
        stale = status != .ok
        let dates = snapshot.bankedResetsExpiries + [snapshot.bankedResetsExpireAt].compactMap { $0 }
            + snapshot.activeResetGrants(now: now).compactMap(\.expiresAt)
        guard !stale, let next = dates.compactMap(TrayTime.parse).filter({ $0 > now }).min() else {
            soon = false
            expiry = nil
            return
        }
        let seconds = next.timeIntervalSince(now)
        soon = seconds <= 86400
        if seconds < 60 { expiry = "<1m" }
        else if seconds < 3600 { expiry = "\(Int(ceil(seconds / 60)))m" }
        else if soon { expiry = "\(Int(ceil(seconds / 3600)))h" }
        else { expiry = TrayTime(now: now, calendar: .current, locale: .current).countdown(to: next) }
    }
}
