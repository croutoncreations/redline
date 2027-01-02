import Foundation

public struct NotificationDelivery: Decodable, Sendable {
    public let id: Int64
    public let eventType: String
    public let payload: Payload

    public struct Payload: Decodable, Sendable {
        public let title: String?
        public let message: String?
        public let data: [String: String]?
    }

    enum CodingKeys: String, CodingKey {
        case id, payload
        case eventType = "event_type"
    }

    public var title: String { payload.title.flatMap { $0.isEmpty ? nil : $0 } ?? eventType }
    public var message: String { payload.message.flatMap { $0.isEmpty ? nil : $0 } ?? eventType }

    /// The service writes reset times as "Thu 19:19 UTC". Show this Mac's own
    /// time first, then UTC unless the two are the same. macOS notifications
    /// are plain text, so UTC cannot be set in smaller type.
    /// A message without a recognised time is returned unchanged.
    public func localizedMessage(timeZone: TimeZone = .current, locale: Locale = .current) -> String {
        let utcZone = TimeZone(secondsFromGMT: 0)!
        func format(_ date: Date, _ zone: TimeZone, _ configure: (DateFormatter) -> Void) -> String {
            let formatter = DateFormatter()
            formatter.locale = locale
            formatter.timeZone = zone
            configure(formatter)
            return formatter.string(from: date)
                .replacingOccurrences(of: "\u{202F}", with: " ")
                .replacingOccurrences(of: "\u{00A0}", with: " ")
        }
        func written(_ date: Date, _ zone: TimeZone, _ pattern: String) -> String {
            format(date, zone) {
                $0.locale = Locale(identifier: "en_US_POSIX")
                $0.dateFormat = pattern
            }
        }
        let data = payload.data ?? [:]
        for key in ["expires_at", "deadline", "effective_reset_at", "window_end"] {
            // A completed announcement states no time; a match is quoted text.
            if key == "window_end" && data["kind"] == "COMPLETED" { continue }
            guard let date = TrayTime.parse(data[key]) else { continue }
            // Leave the quoted post alone: it comes before the time when it is
            // the original post, and after it when it is a tracker's summary.
            let options: String.CompareOptions = data["quote_source"] == "original_post" ? .backwards : []
            guard let range = message.range(of: written(date, utcZone, "EEE HH:mm 'UTC'"), options: options) else { continue }
            var time = format(date, timeZone) { $0.setLocalizedDateFormatFromTemplate("EEE") }
                + " " + format(date, timeZone) { $0.setLocalizedDateFormatFromTemplate("jmm") }
            if timeZone.secondsFromGMT(for: date) != 0 {
                let sameDay = written(date, timeZone, "EEE") == written(date, utcZone, "EEE")
                time += " · " + written(date, utcZone, sameDay ? "HH:mm 'UTC'" : "EEE HH:mm 'UTC'")
            }
            return message.replacingCharacters(in: range, with: time)
        }
        return message
    }

    /// The dashboard page that explains this alert, or nil for the dashboard.
    /// Resets open on their announcement, or on banked resets.
    public var dashboardRoute: String? {
        func route(_ target: String) -> String {
            let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-._~"))
            return "#Resets/" + (target.addingPercentEncoding(withAllowedCharacters: allowed) ?? "")
        }
        let data = payload.data ?? [:]
        if eventType == "reset.announced" { return route(data["key"] ?? "") }
        if eventType.hasPrefix("reset.") { return route("banked") }
        if eventType.hasPrefix("firesale."), let key = data["announcement_key"], !key.isEmpty { return route(key) }
        return nil
    }

    public var identifier: String { "redline-event-\(id)" }
    public var category: NotificationCategory? { NotificationCategory(deliveryEventType: eventType) }
    public var hasSound: Bool {
        // A seat that needs signing in, or a credits account that needs a
        // fresh session key, holds its work until someone acts.
        eventType == "reset.redeem_failed" || eventType == "account.needs_login"
            || eventType == "account.session_key_needed"
            || (eventType == "reset.expiring" && payload.data?["action"] == "redeem_now")
    }
}

public struct DeliveryNotificationTracker: Sendable {
    public static let pageLimit = 50
    public static let maxPagesPerPoll = 10
    public private(set) var highestID: Int64?

    public init(highestID: Int64? = nil) {
        self.highestID = highestID
    }

    public mutating func seed(_ deliveries: [NotificationDelivery]) {
        guard highestID == nil else { return }
        highestID = deliveries.map(\.id).max() ?? 0
    }

    public func pending(_ deliveries: [NotificationDelivery]) -> [NotificationDelivery] {
        guard let highestID else { return [] }
        var seen = Set<Int64>()
        return deliveries.sorted { $0.id < $1.id }.filter {
            $0.id > highestID && seen.insert($0.id).inserted
        }
    }

    // IDs may have gaps. Only the consecutive handled prefix of the fetched
    // deliveries is acknowledged; an enqueue failure must be retried first.
    @discardableResult
    public mutating func record(_ outcomes: [(id: Int64, handled: Bool)]) -> Bool {
        guard highestID != nil else { return false }
        for outcome in outcomes.sorted(by: { $0.id < $1.id }) {
            guard outcome.id > highestID! else { continue }
            guard outcome.handled else { return false }
            highestID = outcome.id
        }
        return true
    }
}
