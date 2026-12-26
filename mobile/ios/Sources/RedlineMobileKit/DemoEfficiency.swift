import Foundation

/// Synthetic efficiency history for the offline demo, in the desktop's report
/// shape: deterministic, relative to [now], and filtered by range like the Mac.
enum DemoEfficiency {
    private struct Spec { let id, label, provider: String; let base: Double; let redline: Bool; let early: Int?; let monthly: Bool }
    private static let specs = [
        Spec(id: "studio", label: "Studio", provider: "claude", base: 0.86, redline: true, early: 5, monthly: false),
        Spec(id: "research", label: "Research", provider: "codex", base: 0.74, redline: true, early: nil, monthly: false),
        Spec(id: "nightly", label: "Nightly builds", provider: "claude", base: 0.63, redline: true, early: 11, monthly: false),
        Spec(id: "client", label: "Client work", provider: "codex", base: 0.49, redline: false, early: nil, monthly: false),
        Spec(id: "build", label: "Build agent", provider: "cursor", base: 0.31, redline: false, early: nil, monthly: true),
    ]

    static func report(range: EfficiencyRange, excludeEarly: Bool, empty: Bool, now: Date = Date()) -> EfficiencyReport {
        guard !empty else { return EfficiencyReport(range: range.rawValue, excludeEarly: excludeEarly, groups: []) }
        var weekly: [EfficiencyAccount] = [], monthly: [EfficiencyAccount] = []
        for (index, spec) in specs.enumerated() {
            var windows = history(spec, seed: index, now: now)
            if excludeEarly { windows.removeAll(where: \.isEarly) }
            let count = range == .four ? 4 : range == .twelve ? 12 : range == .last ? 1 : windows.count
            windows = Array(windows.suffix(count))
            guard !windows.isEmpty else { continue }
            windows[windows.count - 1].curve = curve(windows[windows.count - 1], seed: index)
            let lost = windows.reduce(0) { $0 + $1.lost }
            let redline: Double? = spec.redline ? windows.reduce(0) { $0 + ($1.redline ?? 0) } : nil
            let account = EfficiencyAccount(providerAccountId: spec.id, label: spec.label, provider: spec.provider, windows: windows.count,
                                            earlyWindows: windows.filter(\.isEarly).count, used: 1 - lost / Double(windows.count), lost: lost,
                                            redline: redline, history: windows, lastWindow: windows.last)
            if spec.monthly { monthly.append(account) } else { weekly.append(account) }
        }
        func group(_ period: String, _ unit: String, _ accounts: [EfficiencyAccount]) -> EfficiencyGroup? {
            guard !accounts.isEmpty else { return nil }
            let windows = accounts.reduce(0) { $0 + $1.windows }, lost = accounts.reduce(0) { $0 + $1.lost }
            let known = accounts.compactMap(\.redline)
            let totals = EfficiencyTotals(windows: windows, earlyWindows: accounts.reduce(0) { $0 + $1.earlyWindows },
                                          used: 1 - lost / Double(windows), lost: lost, redline: known.isEmpty ? nil : known.reduce(0, +))
            let sorted = accounts.sorted { a, b in
                Efficiency.percent(a.used) != Efficiency.percent(b.used) ? a.used > b.used : a.lost < b.lost
            }
            return EfficiencyGroup(period: period, unit: unit, totals: totals, accounts: sorted)
        }
        return EfficiencyReport(range: range.rawValue, excludeEarly: excludeEarly,
                                groups: [group("weekly", "wk", weekly), group("monthly", "mo", monthly)].compactMap { $0 })
    }

    /// A stable pseudo-random value in 0..<1 for a seed and index.
    private static func noise(_ seed: Int, _ index: Int) -> Double {
        var x = UInt64(truncatingIfNeeded: seed &* 7919 &+ index &* 104_729 &+ 1)
        x ^= x << 13; x ^= x >> 7; x ^= x << 17
        return Double(x % 10_000) / 10_000
    }

    private static func history(_ spec: Spec, seed: Int, now: Date) -> [EfficiencyWindow] {
        let day = 86400.0, period = spec.monthly ? 30 * day : 7 * day
        let count = spec.monthly ? 6 : 20
        // Each account resets on its own day, the latest one to three days ago.
        var end = Calendar(identifier: .gregorian).startOfDay(for: now).addingTimeInterval(-Double(1 + seed % 3) * day)
        var windows: [EfficiencyWindow] = []
        for index in 0..<count {
            let early = spec.early.map { count - 1 - index == $0 } ?? false
            let start = end.addingTimeInterval(-(early ? 2.5 * day : period))
            let trend = Double(index - count) * 0.004
            let used = min(0.99, max(0.08, spec.base + trend + (noise(seed, index) - 0.5) * 0.24 - (early ? 0.3 : 0)))
            let redline = spec.redline ? min(used, 0.04 + noise(seed + 17, index) * 0.16) : nil
            windows.append(EfficiencyWindow(startedAt: ISO8601DateFormatter().string(from: start), endedAt: ISO8601DateFormatter().string(from: end),
                                            kind: early ? "early" : "scheduled", used: used, lost: 1 - used,
                                            redline: redline, redlineRuns: redline == nil ? 0 : 1 + Int(noise(seed, index + 50) * 6)))
            end = start
        }
        return windows.reversed()
    }

    private static func curve(_ window: EfficiencyWindow, seed: Int) -> [EfficiencyCurvePoint] {
        guard let start = DisplayTime.date(window.startedAt), let end = DisplayTime.date(window.endedAt) else { return [] }
        let steps = 48, finalRedline = window.redline ?? 0
        return (0...steps).map { step in
            let t = Double(step) / Double(steps)
            // Front-loaded human use with a slower finish; Redline accrues late in the week.
            let shape = min(1, pow(t, 0.8) + (noise(seed, step) - 0.5) * 0.03)
            let redline = t < 0.55 ? 0 : finalRedline * min(1, (t - 0.55) / 0.4)
            let at = start.addingTimeInterval(end.timeIntervalSince(start) * t)
            return EfficiencyCurvePoint(at: ISO8601DateFormatter().string(from: at), used: step == steps ? window.used : window.used * max(0, shape),
                                        redline: step == steps ? finalRedline : min(redline, window.used * max(0, shape)))
        }
    }
}
