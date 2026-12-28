import Foundation

public struct RunList: Decodable, Sendable {
    public let runs: [RunSummary]
    public let totalCount: Int?
    public let runningCount: Int?
    public let failedCount: Int?

    public var countsLabel: String {
        var parts = ["\(totalCount ?? runs.count) recent"]
        let active = runningCount ?? runs.filter { $0.status == .running }.count
        let failed = failedCount ?? runs.filter { $0.status == .failed }.count
        if active > 0 { parts.append("\(active) running") }
        if failed > 0 { parts.append("\(failed) failed") }
        return parts.joined(separator: " · ")
    }
}
public struct RunSummary: Decodable, Sendable, Identifiable {
    public let id: String
    public let name: String
    public let shortId: String?
    public let taskId: String?
    public let waiting: Bool?
    public let metaLabel: String?
    public let state: String
    public let running: Bool
    public let succeeded: Bool
    public let relativeLabel: String
    public let durationLabel: String
    public let summary: String?
    public let error: String?
    public let pullRequestUrl: String?
    public let unread: Bool?

    public var displayName: String {
        name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? (taskId ?? id) : name
    }

    // A successful handoff can carry the first process's nonzero exit code.
    // The core also distinguishes queued retries from terminal usage limits.
    public var status: RunStatus {
        if running { return .running }
        if succeeded { return .succeeded }
        return waiting == true ? .waiting : .failed
    }
}

public enum RunStatus: Sendable {
    case running, succeeded, waiting, failed

    public var label: String {
        switch self {
        case .running: "Running"
        case .succeeded: "Succeeded"
        case .waiting: "Paused at usage limit"
        case .failed: "Failed"
        }
    }

    public var tone: StatusTone {
        switch self {
        case .running, .waiting: .warn
        case .succeeded: .good
        case .failed: .danger
        }
    }

    public var detailHeading: String { self == .waiting ? "Reason" : "Error" }
}

public extension RunEvent {
    func displayLabel(for status: RunStatus) -> String {
        if type == "run.failed", status == .waiting { return status.label }
        return label.isEmpty ? type : label
    }

    func tone(for status: RunStatus) -> StatusTone {
        if type == "run.failed", status == .waiting { return .warn }
        if type.hasSuffix("failed") { return .danger }
        if type == "usage_limit.reached" || type == "usage_limit.retry" || type == "run.resume_scheduled" { return .warn }
        return .good
    }
}
