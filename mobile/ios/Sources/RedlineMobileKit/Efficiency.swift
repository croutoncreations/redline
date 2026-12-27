import Foundation

// GET /v1/metrics/efficiency. Fractions are 0...1 of one window's allowance;
// sums (lost, redline) are in windows. A nil redline means the desktop could
// not measure it and must show as "—", never as zero. Mirrors Android's EfficiencyModels.kt.

public struct EfficiencyCurvePoint: Decodable, Sendable, Equatable {
    public var at: String
    public var used: Double
    public var redline = 0.0
}

public struct EfficiencyWindow: Decodable, Sendable, Equatable {
    public var startedAt: String
    public var endedAt: String
    public var kind = "scheduled"
    public var used: Double
    public var lost: Double
    public var redline: Double?
    public var redlineRuns = 0
    public var curve: [EfficiencyCurvePoint] = []
    public var isEarly: Bool { kind == "early" }
}

public struct EfficiencyAccount: Decodable, Sendable, Equatable, Identifiable {
    public var providerAccountId: String
    public var label: String
    public var provider: String
    public var windows: Int
    public var earlyWindows = 0
    public var used: Double
    public var lost: Double
    public var redline: Double?
    public var history: [EfficiencyWindow] = []
    public var lastWindow: EfficiencyWindow?
    public var id: String { providerAccountId }
}

public struct EfficiencyTotals: Decodable, Sendable, Equatable {
    public var windows: Int
    public var earlyWindows = 0
    public var used: Double
    public var lost: Double
    public var redline: Double?
}

public struct EfficiencyGroup: Decodable, Sendable, Equatable {
    public var period: String
    public var unit: String
    public var totals: EfficiencyTotals
    public var accounts: [EfficiencyAccount] = []
}

public struct EfficiencyReport: Decodable, Sendable, Equatable {
    public var range = "last"
    /// The report left early windows out; only reports that agree are compared.
    public var excludeEarly = false
    public var groups: [EfficiencyGroup] = []
    public var weekly: EfficiencyGroup? { groups.first { $0.period == "weekly" && !$0.accounts.isEmpty } }
    /// Monthly quotas (Cursor) are never mixed into the weekly totals.
    public var monthly: EfficiencyGroup? { groups.first { $0.period == "monthly" && !$0.accounts.isEmpty } }
    public var isEmpty: Bool { weekly == nil && monthly == nil }
    func find(_ id: String) -> (group: EfficiencyGroup, account: EfficiencyAccount)? {
        for group in groups { if let account = group.accounts.first(where: { $0.providerAccountId == id }) { return (group, account) } }
        return nil
    }
    /// The open account from this report or [other]; the unit of its group.
    public static func account(_ id: String, in reports: [EfficiencyReport?]) -> (account: EfficiencyAccount, unit: String)? {
        reports.lazy.compactMap { $0?.find(id) }.first.map { ($0.account, $0.group.unit) }
    }
}

private extension KeyedDecodingContainer {
    func value<T: Decodable>(_ key: Key, or fallback: T) throws -> T { try decodeIfPresent(T.self, forKey: key) ?? fallback }
}
extension EfficiencyCurvePoint {
    enum CodingKeys: String, CodingKey { case at, used, redline }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        at = try c.decode(String.self, forKey: .at); used = try c.decode(Double.self, forKey: .used)
        redline = try c.value(.redline, or: 0)
    }
}
extension EfficiencyWindow {
    enum CodingKeys: String, CodingKey { case startedAt, endedAt, kind, used, lost, redline, redlineRuns, curve }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        startedAt = try c.decode(String.self, forKey: .startedAt); endedAt = try c.decode(String.self, forKey: .endedAt)
        kind = try c.value(.kind, or: "scheduled"); used = try c.decode(Double.self, forKey: .used)
        lost = try c.decode(Double.self, forKey: .lost); redline = try c.decodeIfPresent(Double.self, forKey: .redline)
        redlineRuns = try c.value(.redlineRuns, or: 0); curve = try c.value(.curve, or: [])
    }
}
extension EfficiencyAccount {
    enum CodingKeys: String, CodingKey { case providerAccountId, label, provider, windows, earlyWindows, used, lost, redline, history, lastWindow }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        providerAccountId = try c.decode(String.self, forKey: .providerAccountId); label = try c.decode(String.self, forKey: .label)
        provider = try c.decode(String.self, forKey: .provider); windows = try c.decode(Int.self, forKey: .windows)
        earlyWindows = try c.value(.earlyWindows, or: 0); used = try c.decode(Double.self, forKey: .used)
        lost = try c.decode(Double.self, forKey: .lost); redline = try c.decodeIfPresent(Double.self, forKey: .redline)
        history = try c.value(.history, or: []); lastWindow = try c.decodeIfPresent(EfficiencyWindow.self, forKey: .lastWindow)
    }
}
extension EfficiencyTotals {
    enum CodingKeys: String, CodingKey { case windows, earlyWindows, used, lost, redline }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        windows = try c.decode(Int.self, forKey: .windows); earlyWindows = try c.value(.earlyWindows, or: 0)
        used = try c.decode(Double.self, forKey: .used); lost = try c.decode(Double.self, forKey: .lost)
        redline = try c.decodeIfPresent(Double.self, forKey: .redline)
    }
}
extension EfficiencyGroup {
    enum CodingKeys: String, CodingKey { case period, unit, totals, accounts }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        period = try c.decode(String.self, forKey: .period); unit = try c.decode(String.self, forKey: .unit)
        totals = try c.decode(EfficiencyTotals.self, forKey: .totals); accounts = try c.value(.accounts, or: [])
    }
}
extension EfficiencyReport {
    enum CodingKeys: String, CodingKey { case range, excludeEarly, groups }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        range = try c.value(.range, or: "last"); excludeEarly = try c.value(.excludeEarly, or: false)
        groups = try c.value(.groups, or: [])
    }
}

/// The range picker, in display order. Numbered ranges count each account's
/// own windows: weeks, or months for a monthly quota (Cursor).
public enum EfficiencyRange: String, CaseIterable, Sendable, Identifiable {
    case last, four = "4", twelve = "12", all
    public var id: String { rawValue }
    private var count: Int { self == .four ? 4 : self == .twelve ? 12 : 0 }
    public var short: String {
        switch self { case .last: "Last"; case .four: "4 wk"; case .twelve: "12 wk"; case .all: "All" }
    }
    /// The range's name for accounts reported in [unit] ("wk" or "mo").
    public func title(unit: String = "wk") -> String {
        switch self {
        case .last: "Last window"
        case .all: "All time"
        default: "Last \(count) \(unit == "mo" ? "months" : "weeks")"
        }
    }
    public var accessibilityLabel: String { count == 0 ? title() : "\(title()) (\(count) months for monthly quotas)" }
}

/// What the list draws, by range and number of weekly accounts.
public enum EfficiencyLayout: Sendable {
    case fillCharts, rankedList, historyBars, leaderboard
    public init(range: EfficiencyRange, accounts: Int) {
        self = range == .last ? (accounts <= 2 ? .fillCharts : .rankedList) : (accounts <= 2 ? .historyBars : .leaderboard)
    }
}

/// Judged on the rounded percent so the colour agrees with the number shown.
public enum UsedTone: Sendable {
    case good, mid, bad
    public init(used: Double) {
        let percent = Efficiency.percent(used)
        self = percent >= 80 ? .good : percent >= 60 ? .mid : .bad
    }
}

/// One bar's three segments, as fractions of the bar that sum to 1.
public struct EfficiencySplit: Sendable, Equatable {
    public let you: Double, redline: Double, lost: Double
    init(used: Double, redline: Double) {
        let u = min(max(used, 0), 1)
        let rl = min(max(redline, 0), u)
        you = u - rl; self.redline = rl; lost = 1 - u
    }
}

extension EfficiencyAccount {
    /// The average window: Redline's share is its total over the windows.
    public var split: EfficiencySplit { EfficiencySplit(used: used, redline: windows > 0 ? (redline ?? 0) / Double(windows) : 0) }
    /// The text alternative for an account's chart or bar.
    public var accessibilityDescription: String {
        let redlineText = redline == nil ? "Redline use unknown" : "Redline jobs used \(Efficiency.percentText(split.redline))"
        return "\(label): \(Efficiency.percentText(used)) used, \(Efficiency.percentText(split.lost)) lost at reset, \(redlineText)"
    }
}

extension EfficiencyWindow {
    /// An unknown Redline share is 0 here and drawn as unsplit usage.
    public var split: EfficiencySplit { EfficiencySplit(used: used, redline: redline ?? 0) }
}

/// What one account's detail view shows, in the range on screen.
public struct EfficiencyDetail: Sendable {
    public let account: EfficiencyAccount
    public let period: String
    public let unit: String
    public let range: EfficiencyRange
    /// One bar per window, oldest first.
    public let history: [EfficiencyWindow]
    /// The timeline came from the all-time report (the range is the last window).
    public let historyIsAllTime: Bool
    /// The all-time average used; nil on "all" or until known.
    public let allTimeUsed: Double?

    /// Nil when the account has no window in [report]'s range. On the last
    /// window the timeline is the all-time history; other ranges chart their own.
    public init?(report: EfficiencyReport, id: String, allTime: EfficiencyReport?) {
        guard let (group, account) = report.find(id) else { return nil }
        let range = EfficiencyRange(rawValue: report.range) ?? .last
        // An all-time report built with the other early-window choice compares different windows.
        let comparable = allTime?.excludeEarly == report.excludeEarly ? allTime : nil
        let lifetime = range == .all ? nil : comparable?.find(id)?.account
        let allTimeHistory = range == .last ? lifetime.map(\.history).flatMap { $0.isEmpty ? nil : $0 } : nil
        self.account = account; period = group.period; unit = group.unit; self.range = range
        history = allTimeHistory ?? account.history; historyIsAllTime = allTimeHistory != nil; allTimeUsed = lifetime?.used
    }
}

public struct FillPoint: Sendable, Equatable { public let t: Double, used: Double, you: Double }
public struct HistoryBar: Sendable, Equatable {
    public let start: Double, end: Double, you: Double, redline: Double, lost: Double, early: Bool
    /// False when the Redline share is unknown: [you] is total usage, not split.
    public let measured: Bool
}
public struct FillMargins: Sendable, Equatable { public let left: Double, right: Double, showSide: Bool }
public enum FillPart: Sendable { case you, redline, total, lost }
public struct FillSegment: Sendable, Equatable {
    public let v0: Double, v1: Double, label: String, part: FillPart
}
public struct LegendMeasure: Sendable, Equatable { public let unmeasured: Bool, noneMeasured: Bool }
public struct AxisTick: Sendable, Equatable { public let at: Double, label: String }

public enum Efficiency {
    static let months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
    static let weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
    /// Kotlin's roundToInt: half rounds up, including for negatives.
    static func round(_ value: Double) -> Int { Int((value + 0.5).rounded(.down)) }
    static func percent(_ fraction: Double) -> Int { round(fraction * 100) }
    static func fixed(_ value: Double, _ decimals: Int) -> String { String(format: "%.\(decimals)f", value) }
    public static func date(_ timestamp: String) -> Date { DisplayTime.date(timestamp) ?? Date(timeIntervalSince1970: 0) }
    static func calendar(_ zone: TimeZone) -> Calendar { var c = Calendar(identifier: .gregorian); c.timeZone = zone; return c }

    public static func percentText(_ fraction: Double) -> String { "\(percent(fraction))%" }
    /// Hero amounts: hundredths for one window, tenths across many.
    public static func amountText(_ value: Double, unit: String, lastWindow: Bool) -> String { "\(fixed(value, lastWindow ? 2 : 1)) \(unit)" }
    /// Redline's share, or "—" when the desktop could not measure it.
    public static func redlineText(_ value: Double?, unit: String, lastWindow: Bool) -> String {
        value.map { "+" + amountText($0, unit: unit, lastWindow: lastWindow) } ?? "—"
    }
    /// Row amounts: as many digits as the size of the number warrants.
    public static func compactAmountText(_ value: Double, unit: String) -> String {
        value < 1 ? "\(fixed(value, 2)) \(unit)" : value < 10 ? "\(fixed(value, 1)) \(unit)" : "\(round(value)) \(unit)"
    }
    /// Explains the hero's Redline figure when some accounts are uncalibrated; nil when all are measured.
    public static func redlineNote(_ accounts: [EfficiencyAccount]) -> String? {
        let measured = accounts.filter { $0.redline != nil }.count
        if measured == accounts.count { return nil }
        if measured == 0 { return "— Redline use isn't measured until an account has a calibrated allowance" }
        return "Redline use measured on \(measured) of \(accounts.count) accounts; — means not measured yet"
    }
    /// "0.50 wk lost · +0.2 Redline"; Redline is named only when it did something.
    public static func leaderboardDetail(_ account: EfficiencyAccount, unit: String) -> String {
        let lost = "\(compactAmountText(account.lost, unit: unit)) lost"
        let redline = account.redline ?? 0
        return redline >= 0.05 ? "\(lost) · +\(fixed(redline, 1)) Redline" : lost
    }
    /// "▲ 5 pts": the range's used against the all-time average, in whole points.
    public static func allTimeDeltaText(used: Double, allTimeUsed: Double) -> String {
        let delta = round((used - allTimeUsed) * 100)
        return "\(delta >= 0 ? "▲" : "▼") \(abs(delta)) pts"
    }
    public static func openDetailLabel(_ account: EfficiencyAccount) -> String { "Open details for \(account.label)" }

    /// The window's cumulative usage split into you and Redline. Usage never
    /// shrinks; Redline is its own running total capped at usage.
    public static func fillSeries(_ window: EfficiencyWindow) -> [FillPoint] {
        guard !window.curve.isEmpty else { return [] }
        let start = date(window.startedAt).timeIntervalSince1970
        let span = max(0.001, date(window.endedAt).timeIntervalSince1970 - start)
        var prevUsed = 0.0, prevRl = 0.0
        return window.curve.map { point in
            let t = min(max((date(point.at).timeIntervalSince1970 - start) / span, 0), 1)
            let used = max(prevUsed, min(max(point.used, 0), 1))
            let rl = min(used, max(prevRl, point.redline))
            prevUsed = used; prevRl = rl
            return FillPoint(t: t, used: used, you: used - rl)
        }
    }
    /// One bar per window on a real time axis (0...1).
    public static func historyBars(_ history: [EfficiencyWindow]) -> [HistoryBar] {
        guard let first = history.first, let last = history.last else { return [] }
        let t0 = date(first.startedAt).timeIntervalSince1970
        let span = max(0.001, date(last.endedAt).timeIntervalSince1970 - t0)
        return history.map { window in
            let split = window.split
            return HistoryBar(start: (date(window.startedAt).timeIntervalSince1970 - t0) / span,
                              end: (date(window.endedAt).timeIntervalSince1970 - t0) / span,
                              you: split.you, redline: split.redline, lost: split.lost, early: window.isEarly, measured: window.redline != nil)
        }
    }
    /// Margins grow with text size; when the plot would fall under 120pt the
    /// final-split column is dropped and the left margin shrinks.
    public static func fillMargins(width: Double, textScale: Double) -> FillMargins {
        let scale = max(1, textScale)
        let left = 34 * scale, right = 104 * scale
        if width - left - right >= 120 { return FillMargins(left: left, right: right, showSide: true) }
        let compactRight = min(8, width * 0.05)
        return FillMargins(left: min(left, max(width * 0.12, width - compactRight - 120)), right: compactRight, showSide: false)
    }
    /// The final column's bands, bottom up. An unmeasured window is one "used in total" band.
    public static func fillSegments(_ window: EfficiencyWindow, finalUsed: Double, finalYou: Double) -> [FillSegment] {
        window.redline == nil ? [
            FillSegment(v0: 0, v1: finalUsed, label: "used in total", part: .total),
            FillSegment(v0: finalUsed, v1: 1, label: "expired at reset", part: .lost),
        ] : [
            FillSegment(v0: 0, v1: finalYou, label: "used by you", part: .you),
            FillSegment(v0: finalYou, v1: finalUsed, label: "Redline jobs", part: .redline),
            FillSegment(v0: finalUsed, v1: 1, label: "expired at reset", part: .lost),
        ]
    }
    public static func legendMeasure(_ windows: [EfficiencyWindow]) -> LegendMeasure {
        LegendMeasure(unmeasured: windows.contains { $0.redline == nil }, noneMeasured: windows.allSatisfy { $0.redline == nil })
    }
    /// Weekly history charts draw each window; weekly bars and monthly rows draw account totals.
    public static func listLegendMeasure(weekly: [EfficiencyAccount], monthly: [EfficiencyAccount], weeklyHistory: Bool) -> LegendMeasure {
        let known = (weeklyHistory ? weekly.flatMap(\.history).map { $0.redline != nil } : weekly.map { $0.redline != nil })
            + monthly.map { $0.redline != nil }
        return LegendMeasure(unmeasured: known.contains(false), noneMeasured: !known.contains(true))
    }
    public static func legendKeys(early: Bool, measure: LegendMeasure) -> [String] {
        var keys: [String] = []
        if !measure.noneMeasured { keys += ["Used by you", "Used by Redline jobs"] }
        if measure.unmeasured { keys.append("Used (not split)") }
        keys.append("Lost at reset")
        if early { keys.append("Reset came early") }
        return keys
    }
    public static func monthTicks(start: Date, end: Date, timeZone: TimeZone = .current) -> [AxisTick] {
        let span = end.timeIntervalSince(start)
        guard span > 0 else { return [] }
        let calendar = calendar(timeZone)
        guard let first = calendar.date(from: calendar.dateComponents([.year, .month], from: start)) else { return [] }
        var ticks: [AxisTick] = [], offset = 1
        while let month = calendar.date(byAdding: .month, value: offset, to: first), month < end {
            ticks.append(AxisTick(at: month.timeIntervalSince(start) / span, label: months[calendar.component(.month, from: month) - 1]))
            offset += 1
        }
        return ticks
    }
    /// "Nov 27" for card subtitles, in the phone's time zone.
    public static func shortDate(_ timestamp: String, timeZone: TimeZone = .current) -> String {
        let parts = calendar(timeZone).dateComponents([.month, .day], from: date(timestamp))
        return "\(months[(parts.month ?? 1) - 1]) \(parts.day ?? 1)"
    }
    /// Every day for a week, every other on a narrow chart, about four dates across a month.
    public static func fillLabelEvery(ticks: Int, spanDays: Double, narrow: Bool) -> Int {
        spanDays > 10 ? max(1, Int((Double(ticks) / 4).rounded(.up))) : narrow && spanDays > 3 ? 2 : 1
    }
    /// Weekday names for a week, dates for a month, "Dec 2, 5 AM" for a short
    /// (early-reset) window. The last tick is "reset".
    public static func fillAxisLabels(start: Date, end: Date, ticks: Int, timeZone: TimeZone = .current) -> [String] {
        let span = end.timeIntervalSince(start), spanDays = span / 86400
        let calendar = calendar(timeZone)
        return (0...ticks).map { i in
            if i == ticks { return "reset" }
            let at = calendar.dateComponents([.month, .day, .weekday, .hour], from: start.addingTimeInterval(span * Double(i) / Double(ticks)))
            let day = "\(months[(at.month ?? 1) - 1]) \(at.day ?? 1)"
            if spanDays > 10 { return day }
            if spanDays > 3 { return weekdays[(at.weekday ?? 1) - 1] }
            let hour = at.hour ?? 0
            return "\(day), \(hour % 12 == 0 ? 12 : hour % 12) \(hour < 12 ? "AM" : "PM")"
        }
    }
}
