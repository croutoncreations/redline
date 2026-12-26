import Foundation

public actor DemoInbox: InboxService {
    private var item = Followup(
        id: "demo-followup", runId: "demo-run-2", title: "Validate the release configuration", severity: "high",
        proposedPrompt: "Check the release settings and add a test for missing configuration values.",
        finding: .init(summary: "A required setting is missing.", evidence: ["The example release check stopped during validation."], impact: "A release could fail."),
        taskName: "Check release configuration", kind: "Test", size: "Small", repository: "Example project",
        state: "proposed", prompt: "", read: false
    )
    public init() {}
    private var summary: FollowupSummary { .init(unread: item.state == "proposed" && !item.read ? 1 : 0) }
    private func json(_ value: some Encodable) throws -> String {
        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        return String(decoding: try encoder.encode(value), as: UTF8.self)
    }
    public func inbox(_ request: InboxRequest) throws -> String {
        switch request {
        case .list(let filter):
            let visible = filter.states.split(separator: ",").contains(Substring(item.state))
            return try json(FollowupList(items: visible ? [item] : [], summary: summary))
        case .summary: return try json(summary)
        case .settings: return #"{"require_review":true}"#
        case .targets:
            return #"{"default_profile_id":"local","default_target":"any","targets":[{"profile_id":"local","account_label":"Studio","available":true,"known":true,"weekly_remaining":0.78}]}"#
        case .read:
            item.read = true
            return try json(summary)
        case .queue(_, let profile, let prompt, _, let reviewed):
            guard reviewed else { throw InboxFailure.reviewRequired }
            item.state = "queued"; item.queuedProfileId = profile.isEmpty ? "local" : profile
            if !prompt.isEmpty { item.prompt = prompt }
            return try json(FollowupQueueResult(followup: item))
        case .save(_, let prompt): item.prompt = prompt
        case .reset: item.prompt = item.proposedPrompt
        case .dismiss: item.state = "dismissed"
        case .snooze(_, let duration):
            item.state = "snoozed"
            let days = Int(duration.dropLast()) ?? 1
            item.snoozedUntil = ISO8601DateFormatter().string(from: Date().addingTimeInterval(Double(days) * 86400))
        case .undo, .restore:
            item.state = "proposed"; item.queuedProfileId = nil; item.snoozedUntil = nil
        }
        return try json(item)
    }
}
