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

extension TrayMeter {
    private init(label: String, percent: Int?, deadline: Date?, mark: Int?, stale: Bool, now: Date) {
        self.label = label
        let time = TrayTime(now: now, calendar: .current, locale: .current)
        let reset = !stale ? deadline.map { time.countdown(to: $0) } ?? "" : ""
        self.mark = stale || percent == nil ? nil : mark
        window = AccountTrayWindow(value: percent.map { "\($0)%" } ?? "—", reset: reset, detail: "", spoken: "",
                                   percent: stale ? nil : percent, outOfDate: stale)
    }

    /// Match the phone's per-grant rounding before weighting by promotional dollars.
    public static func promotional(_ account: ProviderSummary, card: APICreditsCard, now: Date) -> TrayMeter {
        let balance = account.snapshot?.credits
        let reported = account.snapshot?.weekly?.periodSeconds ?? 0
        let fallback = Double(reported > 0 ? reported : 604800)
        let expiry = TrayTime.parse(balance?.expiresAt)
        let active = !card.attention && account.snapshot?.weeklyUnavailable != true && (balance?.promoRemaining ?? 0) > 0
        func elapsed(_ start: String?, _ end: Date) -> Double {
            let duration = TrayTime.parse(start).map { end.timeIntervalSince($0) } ?? 0
            let fraction = 1 - end.timeIntervalSince(now) / (duration > 0 ? duration : fallback)
            return (min(1, max(0, fraction)) * 100).rounded()
        }
        var mark: Int?
        if active, let balance, let expiry {
            var weighted = 0.0
            var total = 0.0
            for grant in balance.grants where grant.kind == "promo" && grant.amount > 0 {
                guard let end = TrayTime.parse(grant.expiresAt) else { continue }
                weighted += grant.amount * elapsed(grant.effectiveAt, end)
                total += grant.amount
            }
            let used = total > 0 ? (weighted / total).rounded() : elapsed(balance.effectiveAt, expiry)
            if used > 0 && used <= 100 { mark = 100 - Int(used) }
        }
        return TrayMeter(label: "Promo", percent: active ? card.progress.map { Int(($0 * 100).rounded()) } : nil,
                         deadline: active ? expiry : nil, mark: mark, stale: card.attention, now: now)
    }

    public static func grok(_ meter: CursorMeter, stale: Bool, now: Date) -> TrayMeter {
        let deadline = TrayTime.parse(meter.resetsAt)
        let fallback = meter.group == "monthly" ? 2592000 : meter.group == "weekly" ? 604800 : 0
        let period = Double(meter.windowSeconds.flatMap { $0 > 0 ? $0 : nil } ?? fallback)
        var mark: Int?
        if let deadline, deadline > now, period > 0 {
            let elapsed = (100 * (1 - deadline.timeIntervalSince(now) / period)).rounded()
            if elapsed > 0 { mark = 100 - Int(elapsed) }
        }
        return TrayMeter(label: meter.label, percent: meter.remainingPercent.map { Int($0.rounded()) },
                         deadline: deadline, mark: mark, stale: stale, now: now)
    }
}
