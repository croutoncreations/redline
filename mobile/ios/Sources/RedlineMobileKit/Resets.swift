import Foundation
import Observation

/// GET /v1/resets: announced and banked resets, pending and past.
public struct ResetsView: Decodable, Sendable {
    public let monitoring: Bool
    public let lastCheckedAt: String?
    /// No tracker answered the last check, so an empty list may be out of date.
    public let checkFailed: Bool?
    public let announced: AnnouncedResets
    public let banked: BankedResets
    public let notices: [ResetNotice]

    /// Deadlines that went by since the page was read. Each new one is worth one reread.
    public func outdated(now: Date = Date()) -> [String] {
        (announced.pending.map(\.expectedBy) + banked.available.flatMap { $0.resets.map(\.expiresAt) })
            .compactMap { $0 }.filter { resetPassed($0, now: now) }
    }
    /// Why nothing is pending, and how current that is.
    public var emptyPending: (title: String, detail: String) {
        let checked = resetTime(lastCheckedAt)
        if checkFailed == true {
            return ("Could not check for announcements", checked.isEmpty ? "No check has succeeded yet." : "Last successful check: \(checked).")
        }
        if !monitoring { return ("Reset monitoring is off", "Turn on reset_signals in the config file on your Mac.") }
        return ("No announced resets pending", checked.isEmpty ? "Waiting for the first check." : "Last checked \(checked).")
    }
}
public func resetPassed(_ value: String?, now: Date) -> Bool { DisplayTime.date(value).map { $0 <= now } ?? false }
public struct AnnouncedResets: Decodable, Sendable {
    public let pending: [AnnouncedReset]
    public let recent: [AnnouncedReset]
}
public struct BankedResets: Decodable, Sendable {
    public let available: [BankedResetAccount]
    public let recent: [PastBankedReset]
    /// This phone is not shown every account's resets.
    public let limited: Bool?
    public var held: Int { available.reduce(0) { $0 + $1.count } }
}
/// Whether a reset changes scheduling now, in the desktop's words.
public struct ResetEffect: Decodable, Sendable {
    public let affectsSchedule: Bool
    public let detail: String?
    public let at: String?
    public let atLabel: String?
}
public struct AnnouncedReset: Decodable, Sendable, Identifiable {
    public let key: String
    public let product: String
    public let status: String
    public let author: String?
    public let url: String?
    public let feeds: [String]
    public let publishedAt: String?
    public let expectedBy: String?
    public let firstSeenAt: String
    public let resolvedAt: String?
    public let effect: ResetEffect
    public let canStartFiresale: Bool
    public var id: String { key }

    /// The desktop may name a post but not send the phone elsewhere: only
    /// X posts, which is where every announcement is made, are opened.
    public var post: URL? {
        guard let url = url.flatMap(URL.init(string:)), url.scheme == "https", url.host() == "x.com",
              url.user() == nil, url.port == nil, url.path().contains("/status/") else { return nil }
        return url
    }
    public var trackers: [ResetTracker] { feeds.compactMap(ResetTracker.init(rawValue:)) }
    /// The firesale button offered: stop a running one, start one, or none.
    public var firesaleOperation: NotificationOperation? { effect.affectsSchedule ? .stop : canStartFiresale ? .start : nil }
    public var explanation: String {
        switch status {
        case "completed": "Trackers reported this reset complete. That does not confirm it reached your accounts."
        case "superseded": "Trackers later reported a completed reset."
        case "withdrawn": "The announcement was withdrawn or corrected."
        default: expectedBy == nil ? "No time was given, and no completion was reported." : "The deadline passed without a completion report."
        }
    }
}
public struct BankedResetEntry: Decodable, Sendable {
    public let count: Int
    public let kind: String?
    public let expiresAt: String?
    public let note: String?
    public var kindLabel: String? {
        ["full": "Full", "weekly": "Weekly", "session": "5-hour", "fable": "Fable", "opus": "Opus", "sonnet": "Sonnet"][kind ?? ""]
    }
}
public struct BankedResetAccount: Decodable, Sendable, Identifiable {
    public let account: String
    public let label: String?
    public let provider: String
    public let title: String
    public let count: Int
    public let stale: Bool
    public let resets: [BankedResetEntry]
    public let effect: ResetEffect
    public var id: String { account }
    public var name: String { resetAccountName(provider, label, account) }
}
public struct PastBankedReset: Decodable, Sendable, Identifiable {
    public let id: String
    public let account: String
    public let label: String?
    public let provider: String
    public let status: String
    public let at: String
    public let detail: String
    public var name: String { resetAccountName(provider, label, account) }
}
private func resetAccountName(_ provider: String, _ label: String?, _ account: String) -> String {
    provider.prefix(1).uppercased() + provider.dropFirst() + " · " + (label.flatMap { $0.isEmpty ? nil : $0 } ?? account)
}

/// Something worth a banner. Its ID changes when the deadline does.
public struct ResetNotice: Decodable, Sendable, Identifiable {
    public let id: String
    public let section: String
    public let text: String
    public let at: String?
}

public func resetStatusLabel(_ status: String) -> (text: String, tone: StatusTone) {
    switch status {
    case "promised": ("Promised", .muted)
    case "scheduled": ("Scheduled", .muted)
    case "completed": ("Reported complete", .good)
    case "superseded": ("Later reset reported", .good)
    case "redeemed": ("Redeemed", .good)
    case "unconfirmed": ("Not confirmed", .warn)
    case "expired": ("Expired", .warn)
    case "withdrawn": ("Withdrawn", .muted)
    case "gone": ("No longer available", .muted)
    default: (status, .muted)
    }
}

/// "Dec 28, 2:40 PM" in the phone's own zone and locale; "" when unreadable.
public func resetTime(_ value: String?, zone: TimeZone = .current, locale: Locale = .current) -> String {
    guard let date = DisplayTime.date(value) else { return "" }
    var style = Date.FormatStyle(locale: locale, timeZone: zone)
    style = style.month(.abbreviated).day().hour().minute()
    return date.formatted(style)
}

public protocol ResetsService: Sendable {
    /// nil when the desktop predates the endpoint (404).
    func resets() async throws -> ResetsView?
    func announcementFiresale(key: String, start: Bool) async throws
}

@MainActor @Observable
public final class ResetsModel {
    public private(set) var view: ResetsView?
    public private(set) var loading = false
    public private(set) var working = false
    public private(set) var error: String?
    public private(set) var notSupported = false
    private var dismissed: Set<String>
    private let service: any ResetsService
    private let defaults: UserDefaults?
    private var request = UUID()
    private var active = true
    private var loadedAt: Date?
    private var signature: [String]?
    private var reread: [String] = []
    private static let key = "dismissedResets"

    /// defaults is nil in the demo, whose dismissals are forgotten.
    public init(service: any ResetsService, defaults: UserDefaults? = nil) {
        self.service = service; self.defaults = defaults
        dismissed = Set(defaults?.stringArray(forKey: Self.key) ?? [])
    }
    public func invalidate() { active = false; request = UUID(); view = nil; error = nil; loading = false; working = false }

    /// Dismissals name accounts on this Mac, so unpairing removes them.
    public func forgetDismissals() { dismissed = []; defaults?.removeObject(forKey: Self.key) }

    /// Notices not dismissed and not already past.
    public func notices(now: Date = Date()) -> [ResetNotice] {
        (view?.notices ?? []).filter { notice in
            !dismissed.contains(notice.id) && (DisplayTime.date(notice.at).map { $0 > now } ?? true)
        }
    }
    public func bannerText(now: Date = Date()) -> String? {
        let shown = notices(now: now)
        guard let first = shown.first else { return nil }
        return first.text + (first.at == nil ? "" : " " + resetTime(first.at)) + (shown.count > 1 ? " · \(shown.count - 1) more" : "")
    }
    /// Hides what is listed now. A new reset or a moved deadline has a new ID.
    public func dismissNotices() {
        // Earlier dismissals stay: a notice can drop out of one reading.
        let current = Set((view?.notices ?? []).map(\.id))
        dismissed.formUnion(current)
        if dismissed.count > 200 { dismissed = current }
        defaults?.set(Array(dismissed), forKey: Self.key)
    }

    public func refresh() async {
        guard active, !working else { return }
        await load()
    }
    /// Called with every usage reading, which is often: resets change rarely,
    /// so reread only when usage names a different one or the page is old.
    public func refresh(for usage: UsageView?, now: Date = Date()) async {
        let current = (usage?.providers ?? []).map { account in
            ([account.id, account.pendingReset?.expectedBy ?? "", "\(account.resetCredits?.available ?? 0)"] + (account.resetCredits?.expiries ?? [])).joined(separator: " ")
        }
        if current == signature, let loadedAt, now.timeIntervalSince(loadedAt) < 300 { return }
        // Only an answer settles it, so a failed read is retried at the next poll.
        guard active, !working else { return }
        if await load() { signature = current }
    }
    /// Rereads once as a deadline passes, not at every tick after it.
    public func refreshIfOutdated(now: Date) async {
        let late = view?.outdated(now: now) ?? []
        guard !late.isEmpty, late != reread, active, !working else { return }
        // Only an answer settles it, so a failed read is tried again.
        if await load() { reread = view?.outdated(now: now) ?? [] }
    }
    public func firesale(_ reset: AnnouncedReset, _ operation: NotificationOperation) async {
        guard active, !working, operation != .queue else { return }
        working = true
        var failure: (any Error)?
        do { try await service.announcementFiresale(key: reset.key, start: operation == .start) } catch { failure = error }
        guard active else { return }
        // Reread after a failure too: the outcome may be unknown.
        await load()
        guard active else { return }
        working = false
        if let failure { error = failure.localizedDescription }
    }
    /// Whether the desktop answered this read.
    @discardableResult private func load() async -> Bool {
        let current = UUID()
        request = current; loading = true
        let result: Result<ResetsView?, any Error>
        do { result = .success(try await service.resets()) } catch { result = .failure(error) }
        guard active, current == request else { return false }
        loading = false
        switch result {
        case .success(let fetched?): view = fetched; error = nil; notSupported = false; loadedAt = Date()
        case .success(nil): notSupported = true; error = nil; loadedAt = Date()
        case .failure(let failure): 
            if !(failure is CancellationError) { error = failure.localizedDescription }
            return false
        }
        return true
    }
}

public extension NotificationDelivery {
    /// What the Resets page opens on: an announcement key, "banked", or "" for
    /// the page itself; nil for alerts about something else.
    var resetsTarget: String? {
        let event = eventType ?? ""
        if event == "reset.announced" { return data?["key"] ?? "" }
        if event.hasPrefix("reset.") { return "banked" }
        if event.hasPrefix("firesale."), let key = data?["announcement_key"], !key.isEmpty { return key }
        return nil
    }
}

extension DemoService: ResetsService {
    public func resets() throws -> ResetsView? {
        let formatter = ISO8601DateFormatter()
        func at(_ hours: Double) -> String { formatter.string(from: started.addingTimeInterval(hours * 3600)) }
        func post(_ key: String, _ status: String, posted: Double, due: Double?, resolved: Double? = nil) -> [String: Any] {
            var row: [String: Any] = ["key": key, "product": "Codex", "status": status, "author": "sample_author", "feeds": ["codex-reset"],
                                      "published_at": at(posted), "first_seen_at": at(posted), "can_start_firesale": false, "effect": ["affects_schedule": false]]
            if let due { row["expected_by"] = at(due) }
            if let resolved { row["resolved_at"] = at(resolved) }
            return row
        }
        let running = announcementSale
        var pending = post("demo-reset", "promised", posted: -2, due: 20)
        pending["can_start_firesale"] = !running
        pending["effect"] = ["affects_schedule": running, "detail": running ? "A simulated firesale is running so queued jobs can use the remaining allowance."
            : "Start a firesale to use the remaining allowance before the reset."]
        let object: [String: Any] = [
            "monitoring": true,
            "announced": ["pending": [pending], "recent": [post("demo-done", "completed", posted: -100, due: -97, resolved: -96),
                                                           post("demo-missed", "unconfirmed", posted: -250, due: -240)]],
            "banked": ["available": [["account": "studio", "label": "Studio", "provider": "codex", "title": "3 resets", "count": 3, "stale": false,
                                      "resets": [["count": 1, "expires_at": at(20)], ["count": 2, "expires_at": at(192)]],
                                      "effect": ["affects_schedule": false, "detail": "Redline will remind you before these expire."]] as [String: Any]],
                       "recent": [["id": "demo-used", "account": "studio", "label": "Studio", "provider": "codex", "status": "redeemed",
                                   "at": at(-190), "detail": "Redeemed from Redline."]]],
            "notices": [["id": "demo-reset", "section": "announced", "text": "Codex reset expected by", "at": at(20)],
                        ["id": "demo-banked", "section": "banked", "text": "Studio banked reset expires", "at": at(20)]],
        ]
        return try MobileJSON.decode(ResetsView.self, from: String(decoding: JSONSerialization.data(withJSONObject: object), as: UTF8.self))
    }
    public func announcementFiresale(key: String, start: Bool) { announcementSale = start }
}
