import Foundation

public enum FiresaleDuration: String, CaseIterable, Sendable, Identifiable {
    case fifteenMinutes = "15m", twoHours = "2h", weeklyReset = "weekly_reset"
    public var id: String { rawValue }
    public var label: String {
        switch self { case .fifteenMinutes: "15 minutes"; case .twoHours: "2 hours"; case .weeklyReset: "Until weekly reset" }
    }
}
public struct ManualFiresale: Decodable, Sendable {
    public let account: String
    public let deadline: String
}
public struct FiresaleAccount: Decodable, Sendable, Identifiable {
    public let account: String
    public let label: String
    public let weeklyResetsAt: String?
    public let reasonUnavailable: String?
    public var id: String { account }
    public func allows(_ duration: FiresaleDuration, now: Date = Date()) -> Bool {
        guard reasonUnavailable == nil else { return false }
        return duration != .weeklyReset || weeklyResetsAt.flatMap(DisplayTime.date).map { $0 > now } == true
    }
}
public struct FiresalesView: Decodable, Sendable {
    public let manual: [ManualFiresale]
    public let eligible: [FiresaleAccount]
    public func active(account: String, now: Date = Date()) -> ManualFiresale? {
        // Unknown deadlines remain active until refreshed, preventing a duplicate start.
        manual.first { $0.account == account && (DisplayTime.date($0.deadline).map { $0 > now } ?? true) }
    }
    public func canStart(account: String, duration: FiresaleDuration, now: Date = Date()) -> Bool {
        active(account: account, now: now) == nil && eligible.first { $0.account == account }?.allows(duration, now: now) == true
    }
}
public struct TaskList: Decodable, Sendable { public let tasks: [TaskSummary] }
public struct TaskSummary: Decodable, Sendable, Identifiable {
    public let id: String
    public let name: String
    public let type: String
    public let state: String
    public let enabled: Bool
    public let dispatchable: Bool
    public var canDispatch: Bool { enabled && state == "queued" && dispatchable }
}
public struct RunEventsView: Decodable, Sendable { public let events: [RunEvent] }
public struct RunEvent: Decodable, Sendable {
    public let type: String
    public let label: String
    public let occurredAt: String?
    public let sinceStartLabel: String?
}
