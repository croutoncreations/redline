import Foundation

public struct RunList: Decodable, Sendable {
    public let runs: [RunSummary]
}
public struct RunSummary: Decodable, Sendable, Identifiable {
    public let id: String
    public let name: String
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
}
