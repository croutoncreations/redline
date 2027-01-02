import Foundation

// Pure rules behind the ring-tile capacity layout, ported from Android's
// CapacityRingsModels.kt so the wording, ordering and pace arithmetic match
// and the drawn arcs, tile footers and VoiceOver sentences share one source.
// `stale` parameters mark the whole snapshot as last received (the phone lost
// its Mac), which the Android core folds into each account instead.

public extension PaceGap {
    /// The gap in words, for the detail screen and VoiceOver. Never a run-out time.
    var words: String {
        switch self {
        case .spare(let n): "\(n) pts ahead · ~\(n)% spare before reset"
        case .behind(let n): "\(n) pts behind pace"
        case .onPace: "on pace"
        case .unknown: "pace unknown"
        }
    }
    /// The gap on a compact tile footer: "+5", "−12", "on" or "?".
    var short: String {
        switch self {
        case .spare(let n): "+\(n)"
        case .behind(let n): "\u{2212}\(n)"
        case .onPace: "on"
        case .unknown: "?"
        }
    }
}

/// Seconds from `now` to an RFC 3339 instant, or the core's countdown when the instant is missing.
/// Measured on this clock so a screen left open never shows a countdown frozen at the last read.
public func secondsUntil(_ iso: String?, fallback: Int?, now: Date) -> Int {
    if let date = DisplayTime.date(iso), date.timeIntervalSince1970 > 0 { return max(0, Int(date.timeIntervalSince(now))) }
    return max(0, fallback ?? 0)
}

/// One window as a ring or bar draws it.
public struct RingWindow: Equatable, Sendable {
    public let remainingPercent: Int
    public let elapsedPercent: Int
    public let gap: PaceGap
    public let resetsInSeconds: Int
    public let outOfDate: Bool
    public let notStarted: Bool
    /// Where an even spend would leave the allowance.
    public var paceMark: Int { min(100, max(0, 100 - elapsedPercent)) }
}

private func clampPercent(_ value: Int) -> Int { min(100, max(0, value)) }

public func ringWindow(_ window: AllowanceWindow?, outOfDate: Bool, now: Date = Date()) -> RingWindow? {
    guard let window else { return nil }
    let elapsed = window.elapsedPercent ?? 0, notStarted = window.notStarted == true
    return RingWindow(remainingPercent: clampPercent(window.remainingPercent), elapsedPercent: elapsed,
                      gap: .calculate(remaining: window.remainingPercent, elapsed: elapsed, known: !outOfDate && !notStarted),
                      resetsInSeconds: secondsUntil(window.resetsAt, fallback: window.resetsInSeconds, now: now),
                      outOfDate: outOfDate, notStarted: notStarted)
}

public func ringWindow(_ pool: UsagePool, outOfDate: Bool, now: Date = Date()) -> RingWindow {
    let elapsed = pool.elapsedPercent ?? 0
    return RingWindow(remainingPercent: clampPercent(pool.remainingPercent), elapsedPercent: elapsed,
                      gap: .calculate(remaining: pool.remainingPercent, elapsed: elapsed, known: !outOfDate),
                      resetsInSeconds: secondsUntil(pool.resetsAt, fallback: pool.resetsInSeconds, now: now),
                      outOfDate: outOfDate, notStarted: false)
}

/// The pace of a credit grant's promotional balance across its life.
public func creditsWindow(_ credits: CreditsView, outOfDate: Bool) -> RingWindow? {
    if credits.signedOut == true || credits.noPromo == true { return nil }
    let stale = outOfDate || credits.stale == true, elapsed = credits.elapsedPercent ?? 0
    return RingWindow(remainingPercent: clampPercent(credits.remainingPercent), elapsedPercent: elapsed,
                      gap: .calculate(remaining: credits.remainingPercent, elapsed: elapsed, known: !stale),
                      resetsInSeconds: 0, outOfDate: stale, notStarted: false)
}

/// A Cursor meter with a limit, as a ring window. Spend with no limit has no ring.
public func cursorWindow(_ meter: CursorMeter, stale: Bool, now: Date = Date()) -> RingWindow? {
    guard meter.hasLimit else { return nil }
    let elapsed = meter.elapsedPercent ?? 0
    return RingWindow(remainingPercent: clampPercent(meter.remainingPercent), elapsedPercent: elapsed,
                      gap: .calculate(remaining: meter.remainingPercent, elapsed: elapsed, known: !stale),
                      resetsInSeconds: secondsUntil(meter.resetsAt, fallback: meter.resetsInSeconds, now: now),
                      outOfDate: stale, notStarted: false)
}

public enum StatusTone: Sendable { case good, warn, danger, muted }

/// The badge in a tile's corner: dispatch state in one or two words.
public struct TileStatus: Equatable, Sendable {
    public let label: String
    public let tone: StatusTone
}

public func tileStatus(_ account: ProviderUsage, stale: Bool = false) -> TileStatus {
    if !account.allowsControls && !stale { return TileStatus(label: "View only", tone: .muted) }
    if account.accountStatus == "signed_out" || account.credits?.signedOut == true { return TileStatus(label: "Sign in", tone: .warn) }
    if account.paused == true { return TileStatus(label: "Paused", tone: .muted) }
    if stale || account.isOutOfDate { return TileStatus(label: "Out of date", tone: .warn) }
    if account.accountStatus == "error" { return TileStatus(label: "No data", tone: .danger) }
    if account.scheduling?.admits == true { return TileStatus(label: "Eligible", tone: .good) }
    if account.weekly?.remainingPercent == 0 || account.session?.remainingPercent == 0 { return TileStatus(label: "Held · used up", tone: .danger) }
    if account.accountStatus == "no_data" || (account.weekly == nil && account.session == nil && account.credits == nil) {
        return TileStatus(label: "No usage yet", tone: .muted)
    }
    return TileStatus(label: "Waiting", tone: .warn)
}

/// The lowest live number an account shows, or nil when it shows none.
public func tightestRemaining(_ account: ProviderUsage, stale: Bool = false) -> Int? {
    if stale || account.isOutOfDate { return nil }
    if let credits = account.credits {
        return credits.signedOut == true || credits.noPromo == true || credits.stale == true ? nil : credits.remainingPercent
    }
    return [account.session?.remainingPercent, account.weekly?.remainingPercent].compactMap { $0 }.min()
}

/// Below this much left, a tile's edge turns amber. Low usage alone is not "needs attention".
public let attentionRemaining = 35

/// Broken accounts first, then everything else; within each, the desktop's order.
public func capacitySections(_ accounts: [ProviderUsage]) -> (attention: [ProviderUsage], rest: [ProviderUsage]) {
    (accounts.filter(\.needsAttention), accounts.filter { !$0.needsAttention })
}

/// The numbers behind the summary strip. A count and a minimum: never a sum or an average.
public struct CapacitySummary: Equatable, Sendable {
    public let dispatching: Int
    public let total: Int
    public let heldLine: String
    public let lowest: LowestRunning?
}

public struct LowestRunning: Equatable, Sendable {
    public let accountName: String
    public let window: String
    public let remainingPercent: Int
    public let resetsInSeconds: Int
}

public func capacitySummary(_ accounts: [ProviderUsage], stale: Bool = false, now: Date = Date()) -> CapacitySummary {
    let running = accounts.filter { tileStatus($0, stale: stale).tone == .good }
    let held = accounts.filter { tileStatus($0, stale: stale).tone != .good }
    var reasons: [String] = []
    for account in held {
        let label = tileStatus(account, stale: stale).label
        let reason = (label.hasPrefix("Held · ") ? String(label.dropFirst("Held · ".count)) : label).lowercased()
        if !reasons.contains(reason) { reasons.append(reason) }
    }
    let heldLine = held.isEmpty ? "Nothing held" : "\(held.count) held: " + reasons.joined(separator: ", ")
    let candidates = running.flatMap { account in
        [account.session.map { LowestRunning(accountName: account.name, window: "5-hour", remainingPercent: $0.remainingPercent, resetsInSeconds: secondsUntil($0.resetsAt, fallback: $0.resetsInSeconds, now: now)) },
         account.weekly.map { LowestRunning(accountName: account.name, window: "weekly", remainingPercent: $0.remainingPercent, resetsInSeconds: secondsUntil($0.resetsAt, fallback: $0.resetsInSeconds, now: now)) }].compactMap { $0 }
    }
    let lowest = candidates.reduce(nil as LowestRunning?) { best, next in best.map { $0.remainingPercent <= next.remainingPercent ? $0 : next } ?? next }
    return CapacitySummary(dispatching: running.count, total: accounts.count, heldLine: heldLine, lowest: lowest)
}

/// Columns in the tile grid: big tiles while they fit, three across for a fleet, one at large text.
/// `fontScale` is the body text size relative to the default (1.3 is about iOS's xxxLarge).
public func tileColumns(count: Int, fontScale: Double) -> Int {
    if fontScale >= 1.3 || count <= 1 { return 1 }
    return count <= 6 ? 2 : 3
}

/// OpenAI and Claude (Anthropic) API credits accounts: a dollar balance, not windows.
public func isAPICreditsProvider(_ provider: String) -> Bool {
    ["openai-api-credits", "anthropic-api-credits"].contains(provider.lowercased())
}

/// The provider's name as people know it.
public func providerDisplayName(_ provider: String) -> String {
    switch provider.lowercased() {
    case "claude": "Claude"
    case "codex": "Codex"
    case "cursor": "Cursor"
    case "antigravity": "Antigravity"
    case "openai-api-credits": "OpenAI API credits"
    case "anthropic-api-credits": "Claude API credits"
    default: provider.prefix(1).uppercased() + provider.dropFirst()
    }
}

/// The provider's name on the ring layout. Cursor is shown as Grok, the name it is
/// moving to ("Cursor is now Grok Build"); the provider id is unchanged.
public func ringProviderName(_ provider: String) -> String {
    provider.lowercased() == "cursor" ? "Grok" : providerDisplayName(provider)
}

/// The provider filter chip an account belongs to. Both API credit providers share one chip.
public func providerFilterKey(_ account: ProviderUsage) -> String {
    isAPICreditsProvider(account.provider) ? "credits" : account.provider.lowercased()
}

public func providerFilterLabel(_ key: String) -> String { key == "credits" ? "Credits" : ringProviderName(key) }

/// Filter chips earn their space only for a fleet that mixes providers.
public func showProviderFilters(_ accounts: [ProviderUsage]) -> Bool {
    accounts.count >= 7 && Set(accounts.map(providerFilterKey)).count > 1
}

/// Cursor's usage card split into tiles: each group with a limited meter is its own tile.
/// On-demand spend and credits have no limit and stay as text in the detail.
public struct CursorTile: Sendable {
    public let key: String
    public let title: String
    public let group: CursorGroup
}

public func cursorGroupTitle(_ group: CursorGroup) -> String {
    group.key == "monthly" ? "Grok models" : group.meters.count == 1 ? group.meters[0].label : group.heading
}

public func cursorTiles(_ cursor: CursorUsage) -> [CursorTile] {
    (cursor.groups ?? []).filter { $0.meters.contains(where: \.hasLimit) }.map { CursorTile(key: $0.key, title: cursorGroupTitle($0), group: $0) }
}

/// Formats a countdown, e.g. "5h 12m" or "1d 6h". Minutes are dropped past a day.
public func formatCountdown(_ seconds: Int) -> String {
    if seconds <= 0 { return "now" }
    let minutes = seconds / 60, hours = minutes / 60, days = hours / 24
    if days >= 1 { return hours % 24 == 0 ? "\(days)d" : "\(days)d \(hours % 24)h" }
    if hours >= 1 { return minutes % 60 == 0 ? "\(hours)h" : "\(hours)h \(minutes % 60)m" }
    return minutes >= 1 ? "\(minutes)m" : "under a minute"
}

/// "50% arms in 1d 22h · 20% arms in 3d 22h", or "50% armed". Empty without floors.
public func weeklyFloorsLine(_ scheduling: Scheduling) -> String {
    (scheduling.weeklyFloors ?? []).map { floor in
        floor.armed == true ? "\(floor.percent)% armed" : "\(floor.percent)% arms in \(formatCountdown(floor.armsInSeconds ?? 0))"
    }.joined(separator: " · ")
}

/// When a window reopens, in the reader's timezone: "6:19 PM", "Tomorrow 6:19 PM", "Sun 6:19 PM", "Dec 21, 6:19 PM".
public func formatResetAt(_ iso: String?, zone: TimeZone = .current, now: Date = Date()) -> String {
    guard let date = DisplayTime.date(iso), date.timeIntervalSince1970 > 0 else { return "" }
    var calendar = Calendar(identifier: .gregorian); calendar.timeZone = zone
    let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: now), to: calendar.startOfDay(for: date)).day ?? 0
    func format(_ pattern: String) -> String {
        let formatter = DateFormatter(); formatter.locale = Locale(identifier: "en_US_POSIX"); formatter.timeZone = zone
        formatter.dateFormat = pattern; return formatter.string(from: date)
    }
    let time = format("h:mm a")
    if days <= 0 { return time }
    if days == 1 { return "Tomorrow \(time)" }
    return days < 7 ? format("EEE") + " \(time)" : format("MMM d,") + " \(time)"
}

/// A credit expiry as a UTC calendar date: "Thu, Nov 26", or with the year when it is not this year.
/// Grants lapse at 00:00 UTC, so the phone's own timezone would show the day before in the Americas.
public func creditDateLabel(_ iso: String?, now: Date = Date()) -> String {
    guard let date = DisplayTime.date(iso), date.timeIntervalSince1970 > 0 else { return "" }
    var calendar = Calendar(identifier: .gregorian); calendar.timeZone = TimeZone(identifier: "UTC")!
    let formatter = DateFormatter(); formatter.locale = Locale(identifier: "en_US_POSIX"); formatter.timeZone = calendar.timeZone
    formatter.dateFormat = calendar.component(.year, from: date) == calendar.component(.year, from: now) ? "EEE, MMM d" : "EEE, MMM d, yyyy"
    return formatter.string(from: date)
}

/// The line under a credits headline: "Expires in 18 days · Sun, Dec 20".
public func creditsExpiryLine(_ credits: CreditsView, now: Date = Date()) -> String {
    if credits.signedOut == true || credits.noPromo == true || credits.stale == true { return credits.detail }
    return [credits.detail, creditDateLabel(credits.expiresAt, now: now)].filter { !$0.isEmpty }.joined(separator: " · ")
}

public func creditGrantExpiry(_ grant: CreditGrant, now: Date = Date()) -> String {
    let date = creditDateLabel(grant.expiresAt, now: now)
    return date.isEmpty ? "no expiry" : "expires \(date)"
}

/// One kind's deadlines on a single line: "expires Dec 6 ×2 · Dec 14". "Expires", never
/// "resets": a credit's deadline is not the window's reset. At most three dates, then "+N more".
public func kindExpiryLine(_ group: ResetKind, formatDate: (String) -> String = { creditDateLabel($0) }) -> String {
    var byDate: [(date: String, count: Int)] = []
    for date in (group.expiries ?? []).map(formatDate) where !date.isEmpty {
        if let i = byDate.firstIndex(where: { $0.date == date }) { byDate[i].count += 1 } else { byDate.append((date, 1)) }
    }
    if byDate.isEmpty { return "" }
    let shown = byDate.prefix(3).map { $0.count > 1 ? "\($0.date) ×\($0.count)" : $0.date }.joined(separator: " · ")
    let hidden = byDate.dropFirst(3).reduce(0) { $0 + $1.count }
    return "expires \(shown)" + (hidden > 0 ? " · +\(hidden) more" : "")
}

/// "3 available · next expires Tomorrow 6:19 PM", or "Not reported".
public func resetCreditsLine(_ account: ProviderUsage, formatTime: (String) -> String = { formatResetAt($0) }) -> String {
    guard account.allowsControls, let count = account.resetCredits?.available ?? account.bankedResets else { return "Not reported" }
    let base = count == 1 ? "1 available" : "\(count) available"
    guard count > 0, let first = account.resetCredits?.expiries?.first else { return base }
    let next = formatTime(first)
    return next.isEmpty ? base : "\(base) · next expires \(next)"
}

/// Within this long of expiry, a banked reset is called out on its tile.
public let resetExpirySoonSeconds = 24 * 3600

/// The banked-reset chip on a tile: how many the account holds and, when the soonest
/// lapses within a day, how long it has.
public struct ResetChip: Equatable, Sendable {
    public let count: Int
    public let soonSeconds: Int?
    public init(count: Int, soonSeconds: Int?) { self.count = count; self.soonSeconds = soonSeconds }
    /// "2" normally; "2 · 18h" when one lapses within a day.
    public var label: String { soonSeconds.map { "\(count) · \(shortCountdown($0))" } ?? "\(count)" }
}

/// "18h" or "40m": rounded up, so a chip never says less time than is left.
public func shortCountdown(_ seconds: Int) -> String {
    // Past 59m the rounded-up minutes would read "60m".
    if seconds > 59 * 60 { return "\((seconds + 3599) / 3600)h" }
    if seconds >= 60 { return "\((seconds + 59) / 60)m" }
    return "<1m"
}

/// Nil when none are reported or none are held: an empty chip would only add noise.
public func resetChip(_ account: ProviderUsage, stale: Bool = false, now: Date = Date()) -> ResetChip? {
    guard account.allowsControls, let count = account.resetCredits?.available ?? account.bankedResets, count > 0 else { return nil }
    // Out of date, the deadlines are the last read; never claim urgency from them.
    if stale || account.isOutOfDate { return ResetChip(count: count, soonSeconds: nil) }
    let next = (account.resetCredits?.expiries ?? []).compactMap { DisplayTime.date($0) }.filter { $0 > now }.min()
    let seconds = next.map { Int($0.timeIntervalSince(now)) }
    return ResetChip(count: count, soonSeconds: seconds.flatMap { $0 <= resetExpirySoonSeconds ? $0 : nil })
}

/// What VoiceOver says for the chip. Expiry is "expires", never "resets".
public func resetChipSentence(_ chip: ResetChip) -> String {
    (chip.count == 1 ? "1 banked reset" : "\(chip.count) banked resets") + (chip.soonSeconds.map { ", one expires in \(shortCountdown($0))" } ?? "")
}

/// The monogram on a tile for a provider without a published mark; API credits get a dollar sign.
public func providerGlyph(_ provider: String) -> String {
    if isAPICreditsProvider(provider) { return "$" }
    switch provider.lowercased() {
    case "claude": return "Cl"
    case "codex": return "Cx"
    case "cursor": return "G"
    case "antigravity": return "Ag"
    default: return provider.prefix(1).uppercased() + provider.dropFirst().prefix(1)
    }
}

/// The dollar figure for a credits ring's centre, taken from the core's headline, never re-computed.
public func creditsAmount(_ credits: CreditsView) -> String {
    if credits.signedOut == true { return "—" }
    guard let match = credits.headline.firstMatch(of: try! Regex(#"\$[0-9][0-9,]*(\.[0-9]+)?"#)) else { return "$" }
    let amount = String(credits.headline[match.range])
    // Cents are noise at a glance once the balance is in the hundreds.
    let whole = String(amount.prefix { $0 != "." })
    return whole.count >= 4 ? whole : amount
}

/// What VoiceOver reads for one window.
public func windowSentence(_ label: String, _ window: RingWindow) -> String {
    var text = window.outOfDate ? "\(label) was \(window.remainingPercent) percent left, out of date" : "\(label) \(window.remainingPercent) percent left"
    if !window.outOfDate && !window.notStarted && window.resetsInSeconds > 0 { text += ", resets in \(formatCountdown(window.resetsInSeconds))" }
    if window.gap != .unknown { text += ", \(window.gap.words)" }
    return text
}

/// The whole tile as one VoiceOver sentence.
public func tileSentence(_ account: ProviderUsage, stale: Bool = false, now: Date = Date()) -> String {
    let old = stale || account.displayOutOfDate(at: now)
    var text = "\(account.name), \(ringProviderName(account.provider))" + (account.plan.map { $0.isEmpty ? "" : " \($0)" } ?? "")
    text += ". \(tileStatus(account, stale: stale).label). "
    if let chip = resetChip(account, stale: stale, now: now) { text += resetChipSentence(chip) + ". " }
    if let credits = account.credits {
        text += credits.headline + ". "
        if let window = creditsWindow(credits, outOfDate: old) { text += windowSentence("Promotional credit", window) + ". " }
    }
    let weekly = ringWindow(account.weekly, outOfDate: old, now: now)
    if let weekly { text += windowSentence(account.windowName, weekly) + ". " }
    if weekly == nil && account.weeklyNotReported == true { text += "Weekly not reported. " }
    if let session = ringWindow(account.session, outOfDate: old, now: now) { text += windowSentence("5-hour", session) + ". " }
    return text.trimmingCharacters(in: .whitespaces)
}

/// What Redline is doing with an account, in the order a person would ask.
public func schedulingLine(_ scheduling: Scheduling, formatTime: (String) -> String = { formatResetAt($0) }) -> String {
    guard let decision = scheduling.decision, !decision.isEmpty else { return "" }
    let reason = scheduling.reason ?? ""
    if scheduling.admits { return "Eligible · \(reason)" }
    if let trigger = scheduling.projectedTriggerAt, !trigger.isEmpty {
        let at = formatTime(trigger)
        if !at.isEmpty { return "Waiting · jobs from \(at) if usage stays flat" }
    }
    if let floor = scheduling.armedFloor { return "Waiting · runs while weekly stays above \(floor.percent)%" }
    if let floor = scheduling.nextFloor { return "Waiting · \(floor.percent)% floor arms in \(formatCountdown(floor.armsInSeconds ?? 0))" }
    return "Waiting · \(reason)"
}

/// The scheduling sentence for the ring layout. A paused account never says
/// "Eligible", whatever decision the core last copied, so the text agrees
/// with the tile's "Paused" badge.
public func ringSchedulingLine(_ account: ProviderUsage, _ scheduling: Scheduling, formatTime: (String) -> String = { formatResetAt($0) }) -> String {
    if scheduling.decision?.isEmpty != false { return "" }
    if account.paused == true { return "Paused · no new jobs start until you resume" }
    return schedulingLine(scheduling, formatTime: formatTime)
}

public let outOfDateDispatchLine = "Scheduler waits for fresh numbers"

/// The problem line under an account's name, or "" when there is none.
public func providerProblem(_ account: ProviderUsage) -> String {
    if !account.allowsControls || account.credits?.signedOut == true { return "" }
    if let reason = account.staleReason, !reason.isEmpty { return reason }
    return account.error ?? ""
}

/// "Announced reset by 4:00 PM (in 3h)". "By": the deadline, not confirmation it happened.
public func pendingResetLine(_ reset: PendingReset, secondsLeft: Int, formatTime: (String) -> String = { formatResetAt($0) }) -> String {
    let at = formatTime(reset.expectedBy)
    return "Announced reset by \(at.isEmpty ? "deadline" : at) (in \(formatCountdown(secondsLeft)))"
}

public func pendingResetSourceLine(_ reset: PendingReset) -> String {
    "Announced by " + ((reset.source ?? "").isEmpty ? "a public post" : "@\(reset.source!)") + " · not confirmed for this account"
}

/// A paired desktop can name feeds but cannot choose link destinations.
public enum ResetTracker: String, CaseIterable, Sendable {
    case codexReset = "codex-reset", resetBeacon = "resetbeacon", willReset = "willreset"
    case geminiReset = "geminireset", antigravityReset = "antigravityreset"
    /// Who a Codex announcement could have come from when the desktop does not say.
    static let codex: [ResetTracker] = [.codexReset, .resetBeacon, .willReset]

    public var url: URL {
        switch self {
        case .codexReset: URL(string: "https://codex-reset.com/")!
        case .resetBeacon: URL(string: "https://resetbeacon.com/")!
        case .willReset: URL(string: "https://willreset.com/")!
        case .geminiReset: URL(string: "https://geminireset.com/")!
        case .antigravityReset: URL(string: "https://antigravityreset.app/")!
        }
    }

    public var label: String { "Data: " + url.host()! }
}

public extension PendingReset {
    private var contributors: [ResetTracker] {
        ResetTracker.allCases.filter { feeds?.contains($0.rawValue) == true }
    }

    // Older desktops only identify the original post. Credit all possible trackers
    // without implying that they independently confirmed the announcement.
    var usesFallbackTrackers: Bool { contributors.isEmpty }
    var trackers: [ResetTracker] { usesFallbackTrackers ? ResetTracker.codex : contributors }
}

/// The line under a Cursor meter. A used-up pool says when it is available again.
public func cursorMeterDetail(_ meter: CursorMeter, now: Date = Date(), formatTime: (String) -> String = { formatResetAt($0) }) -> String {
    guard let resetsAt = meter.resetsAt, !resetsAt.isEmpty else { return meter.hasLimit ? "Reset date not reported" : "No limit reported" }
    let seconds = secondsUntil(resetsAt, fallback: meter.resetsInSeconds, now: now)
    let lead = meter.exhausted == true ? "Available again" : "Resets"
    let timing = seconds <= 0 ? "\(lead) now" : "\(lead) in \(formatCountdown(seconds))"
    let at = formatTime(resetsAt)
    return at.isEmpty ? timing : "\(timing) · \(at)"
}
