import Foundation

/// The kinds of alert a person can switch on or off on this Mac.
public enum NotificationCategory: String, CaseIterable, Sendable, Identifiable {
    case bankedResets = "banked_resets"
    case resetAnnouncements = "reset_announcements"
    case accounts
    case jobFailed = "job_failed"
    case schedulerErrors = "scheduler_errors"
    case firesales
    case jobStarted = "job_started"
    case jobCompleted = "job_completed"

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .bankedResets: "Banked resets"
        case .resetAnnouncements: "Reset announcements"
        case .accounts: "Accounts needing attention"
        case .jobFailed: "Job failures"
        case .schedulerErrors: "Scheduler and primer errors"
        case .firesales: "Firesales"
        case .jobStarted: "Jobs starting"
        case .jobCompleted: "Jobs completing"
        }
    }

    public var detail: String {
        switch self {
        case .bankedResets: "Expiring, redeemed, or could not be redeemed"
        case .resetAnnouncements: "Codex and Antigravity resets promised, scheduled, completed or withdrawn"
        case .accounts: "Signed out, or a session key has expired"
        case .jobFailed: "A job stopped with an error"
        case .schedulerErrors: "Work could not be dispatched; can repeat until fixed"
        case .firesales: "Firesales starting and ending"
        case .jobStarted: "A queued job began running"
        case .jobCompleted: "A job finished, or paused at a usage limit"
        }
    }

    /// Scheduler errors were never shown on the Mac before this setting
    /// existed, so they are opt-in. Everything else keeps alerting.
    public var enabledByDefault: Bool { self != .schedulerErrors }

    /// The category of a recorded delivery the app displays. Nil for `run.*`,
    /// which the app alerts on from run history instead, and unknown events.
    public init?(deliveryEventType type: String) {
        if type == "reset.announced" {
            self = .resetAnnouncements
        } else if type.hasPrefix("reset.") {
            self = .bankedResets
        } else if type.hasPrefix("account.") {
            self = .accounts
        } else if type.hasPrefix("firesale.") {
            self = .firesales
        } else if type == "scheduler.error" || type == "primer.failed" {
            self = .schedulerErrors
        } else {
            return nil
        }
    }

    /// The category of a run state change. A run paused at a usage limit is
    /// recorded as failed but resumes by itself, so it is not a problem alert.
    public init(run event: RunNotificationEvent) {
        switch event.state {
        case "running": self = .jobStarted
        case "completed": self = .jobCompleted
        default: self = event.isUsageLimited ? .jobCompleted : .jobFailed
        }
    }
}

/// Which alerts this Mac shows. Stored locally: it does not change what the
/// service records, what a notification hook receives, or what phones show.
public struct NotificationPreferences {
    private let defaults: UserDefaults

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    public func isEnabled(_ category: NotificationCategory) -> Bool {
        defaults.object(forKey: Self.key(category)) as? Bool ?? category.enabledByDefault
    }

    public func setEnabled(_ enabled: Bool, for category: NotificationCategory) {
        defaults.set(enabled, forKey: Self.key(category))
    }

    public func allows(_ delivery: NotificationDelivery) -> Bool {
        delivery.category.map(isEnabled) ?? false
    }

    public func allows(_ event: RunNotificationEvent) -> Bool {
        isEnabled(NotificationCategory(run: event))
    }

    private static func key(_ category: NotificationCategory) -> String {
        "redline.notifications.category.\(category.rawValue)"
    }
}
