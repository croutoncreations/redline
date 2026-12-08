import Foundation

/// Mirrors `store.FollowupSummary`: the counts behind every follow-up badge.
/// `unread` is the badge; `unreadHigh` counts unread high and critical items.
public struct FollowupSummary: Decodable, Sendable, Equatable {
    public let open: Int
    public let unread: Int
    public let unreadHigh: Int
    public let snoozed: Int
    /// Keyed by severity name (`critical`, `high`, `medium`, `low`).
    public let bySeverity: [String: Int]

    enum CodingKeys: String, CodingKey {
        case open, unread, snoozed
        case unreadHigh = "unread_high"
        case bySeverity = "by_severity"
    }

    public init(open: Int, unread: Int, unreadHigh: Int, snoozed: Int, bySeverity: [String: Int]) {
        self.open = open
        self.unread = unread
        self.unreadHigh = unreadHigh
        self.snoozed = snoozed
        self.bySeverity = bySeverity
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        open = try container.decode(Int.self, forKey: .open)
        unread = try container.decode(Int.self, forKey: .unread)
        unreadHigh = try container.decode(Int.self, forKey: .unreadHigh)
        snoozed = try container.decode(Int.self, forKey: .snoozed)
        bySeverity = try container.decodeIfPresent([String: Int].self, forKey: .bySeverity) ?? [:]
    }
}

/// What the menu bar shows for follow-ups, kept as data so it can be checked
/// without driving the popover.
public enum FollowupInbox {
    /// "Inbox (3)" while anything is unread, plain "Inbox" otherwise.
    public static func rowTitle(_ summary: FollowupSummary) -> String {
        summary.unread > 0 ? "Inbox (\(summary.unread))" : "Inbox"
    }

    /// The trailing hint on the Inbox row, e.g. "1 high · Open".
    public static func rowDetail(_ summary: FollowupSummary) -> String {
        summary.unreadHigh > 0 ? "\(summary.unreadHigh) high · Open" : "Open"
    }

    /// The row only appears while something is waiting for a decision.
    public static func showsRow(_ summary: FollowupSummary?) -> Bool {
        (summary?.open ?? 0) > 0
    }

    public static func offersMarkAllRead(_ summary: FollowupSummary?) -> Bool {
        (summary?.unread ?? 0) > 0
    }

    /// The gauge dot stays off for low and medium items so the icon stays calm.
    public static func showsGaugeDot(_ summary: FollowupSummary?) -> Bool {
        (summary?.unreadHigh ?? 0) > 0
    }
}
