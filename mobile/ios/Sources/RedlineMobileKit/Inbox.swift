import Foundation
import Observation

public enum InboxFilter: String, CaseIterable, Sendable {
    case open = "Open", snoozed = "Snoozed", done = "Done"
    public var states: String {
        switch self {
        case .open: "proposed"
        case .snoozed: "snoozed"
        case .done: "queued,dismissed,expired"
        }
    }
}

public struct Followup: Codable, Sendable, Identifiable {
    public struct Finding: Codable, Sendable {
        public let summary: String
        public let evidence: [String]?
        public let impact: String?
    }
    public let id, runId, title, severity, proposedPrompt: String
    public let finding: Finding
    public var taskName, kind, size, repository, reportUrl, expiresAt: String?
    public var seenCount: Int?
    public var snoozedUntil, queuedProfileId, dismissedReason: String?
    public var state, prompt: String
    public var read: Bool
    public var isOpen: Bool { state == "proposed" || state == "snoozed" }
    public var currentPrompt: String { prompt.isEmpty ? proposedPrompt : prompt }
}

public struct FollowupSummary: Codable, Sendable {
    public let unread: Int
    public var unreadHigh: Int?
    var launcherBadge: Int { (unreadHigh ?? 0) > 0 ? unread : 0 }
}
public struct FollowupList: Codable, Sendable {
    public let items: [Followup]?
    public let summary: FollowupSummary
}
public struct FollowupTargets: Decodable, Sendable {
    public struct Target: Decodable, Sendable, Identifiable {
        public var id: String { profileId }
        public let profileId: String
        public let accountLabel, accountId, reason, model, harnessType: String?
        public let weeklyRemaining: Double?
        public let available, known, source, runsNow: Bool?
        public let waiting: String?
        public var label: String { [accountLabel, accountId, profileId].compactMap { $0 }.first { !$0.isEmpty } ?? profileId }
        public var detail: String {
            guard available == true else { return reason ?? "Unavailable" }
            if runsNow == false {
                if let waiting, !waiting.isEmpty { return waiting }
                return "Waiting"
            }
            guard known == true, let weeklyRemaining else { return "Usage unknown" }
            return weeklyRemaining.formatted(.percent.precision(.fractionLength(0))) + " left"
        }
    }
    public let targets: [Target]?
    public let defaultProfileId, defaultError, defaultTarget: String?
    public func canQueue(on profile: String) -> Bool {
        let selection = profile.isEmpty ? defaultProfileId : profile
        return targets?.contains { $0.id == selection && $0.available == true } == true
    }
    public var defaultTitle: String {
        switch defaultTarget {
        case "source": "Same account as the source run"
        case "", "any", nil: "Any account with surplus"
        default: "Default account"
        }
    }
    public var defaultDetail: String {
        if let target = targets?.first(where: { $0.id == defaultProfileId }) { return "\(target.label) · \(target.detail)" }
        return defaultError ?? "No default account available"
    }
}
public struct FollowupSettings: Decodable, Sendable { public let requireReview: Bool }
public struct FollowupQueueResult: Codable, Sendable {
    public let followup: Followup
    public var dispatchError: String?
}

public enum InboxRequest: Sendable {
    case list(InboxFilter), summary, settings, targets(String)
    case read(String?), queue(String, String, String, String, Bool)
    case dismiss(String), snooze(String, String), restore(String), undo(String)
    case save(String, String), reset(String)
}
public protocol InboxService: Sendable {
    func inbox(_ request: InboxRequest) async throws -> String
}
public enum InboxFailure: LocalizedError {
    case unsupported, reviewRequired, unavailable

    public static func needsReview(_ reason: String) -> Bool {
        reason.hasPrefix("review required") ||
            reason.hasPrefix("record conflicts with current state: review required")
    }
    public var errorDescription: String? {
        switch self {
        case .unsupported: "Update Redline on your Mac to use the follow-up inbox."
        case .reviewRequired: "Review the prompt before queueing this follow-up."
        case .unavailable: "Follow-up unavailable. Refresh the inbox."
        }
    }
}

@MainActor @Observable
public final class InboxModel {
    private let service: any InboxService
    private var valid = true
    private var request = UUID()
    private var badgeRequest = UUID()
    public var filter: InboxFilter = .open {
        didSet {
            if oldValue != filter { items = []; request = UUID(); loading = false; error = nil }
        }
    }
    public private(set) var items: [Followup] = []
    public private(set) var unread = 0
    public private(set) var requireReview = true
    public private(set) var loading = false
    public private(set) var working = false
    public private(set) var error: String?
    public private(set) var message: String?
    public private(set) var undo: InboxRequest?
    public private(set) var labels: [String: String] = [:]
    public var onBadge: ((Int) -> Void)?
    public var groups: [[Followup]] {
        let grouped = Dictionary(grouping: items, by: \.runId)
        var seen = Set<String>()
        return items.compactMap { seen.insert($0.runId).inserted ? grouped[$0.runId] : nil }
    }

    public private(set) var supported: Bool
    public init(service: any InboxService) {
        self.service = service
        supported = service is DemoInbox
    }
    public func invalidate() { valid = false; items = []; onBadge = nil }

    private func fetch<T: Decodable>(_ request: InboxRequest) async throws -> T {
        guard valid else { throw CancellationError() }
        let raw = try await service.inbox(request)
        guard valid else { throw CancellationError() }
        return try MobileJSON.decode(T.self, from: raw)
    }
    private func apply(_ summary: FollowupSummary) {
        supported = true
        unread = summary.unread
        onBadge?(summary.launcherBadge)
    }
    public func refreshBadge() async {
        guard !loading, !working else { return }
        let token = UUID()
        badgeRequest = token
        if let summary: FollowupSummary = try? await fetch(.summary), token == badgeRequest { apply(summary) }
    }
    public func refresh() async {
        guard valid, !working, !Task.isCancelled else { return }
        let token = UUID()
        request = token; badgeRequest = UUID(); loading = true
        defer { if request == token { loading = false } }
        do {
            let list: FollowupList = try await fetch(.list(filter))
            guard token == request, !Task.isCancelled else { return }
            items = list.items ?? []; apply(list.summary); error = nil
            requireReview = true
            let settings: FollowupSettings? = try? await fetch(.settings)
            guard valid, token == request else { return }
            requireReview = settings?.requireReview ?? true
            if let queued = items.first(where: { $0.queuedProfileId != nil && labels[$0.queuedProfileId ?? ""] == nil }) {
                _ = try? await targets(queued.id)
            }
        } catch {
            if token == request, valid, !Task.isCancelled {
                if error as? InboxFailure == .unsupported { supported = false }
                self.error = error.localizedDescription
            }
        }
    }
    public func targets(_ id: String) async throws -> FollowupTargets {
        let result: FollowupTargets = try await fetch(.targets(id))
        for target in result.targets ?? [] { labels[target.id] = target.label }
        return result
    }

    @discardableResult
    public func perform(_ action: InboxRequest) async -> Bool {
        guard valid, !working, !Task.isCancelled else { return false }
        working = true; request = UUID(); loading = false; badgeRequest = UUID()
        message = nil; undo = nil; error = nil
        defer { working = false }
        do {
            switch action {
            case .read(let id):
                let summary: FollowupSummary = try await fetch(action)
                apply(summary)
                for index in items.indices where id == nil || items[index].id == id { items[index].read = true }
                message = "Marked as read"
                return true
            case .queue(let id, _, _, _, let reviewed):
                guard reviewed || !requireReview else { throw InboxFailure.reviewRequired }
                let result: FollowupQueueResult = try await fetch(action)
                let name = result.followup.queuedProfileId.flatMap { labels[$0] }
                message = (name.map { "Queued on \($0)" } ?? "Queued") + ((result.dispatchError ?? "").isEmpty ? "" : " · Couldn’t start now")
                undo = .undo(id)
            case .save, .reset:
                let item: Followup = try await fetch(action)
                if let index = items.firstIndex(where: { $0.id == item.id }) { items[index] = item }
                message = "Draft saved"
                return true
            case .dismiss(let id):
                let _: Followup = try await fetch(action)
                message = "Dismissed"; undo = .restore(id)
            case .snooze, .undo, .restore:
                let item: Followup = try await fetch(action)
                message = item.state == "snoozed" ? "Snoozed" : "Back in the inbox"
            default: return false
            }
            items = []
            working = false
            await refresh()
            return true
        } catch {
            if error as? InboxFailure == .reviewRequired { requireReview = true }
            if valid { self.error = error.localizedDescription }
            return false
        }
    }
}
