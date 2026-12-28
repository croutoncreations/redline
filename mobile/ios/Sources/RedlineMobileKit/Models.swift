import Foundation

public enum MobileJSON {
    public static func decode<T: Decodable>(_ type: T.Type, from string: String) throws -> T {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return try decoder.decode(type, from: Data(string.utf8))
    }
}

public struct PairingRequest: Decodable, Sendable {
    public let baseUrl: String
    public let pairingToken: String
    public let relayUrl: String?
    public let desktopKey: String?
    public let relaySession: String?
    public var hasRelay: Bool {
        [relayUrl, desktopKey, relaySession].allSatisfy { !($0 ?? "").isEmpty }
    }
}

/// One Keychain record makes the credential and pinned routes an atomic pairing.
public struct PairingConfiguration: Codable, Sendable, Equatable {
    public let baseUrl: String
    public let token: String
    public let relayUrl: String
    public let desktopKey: String
    public let relaySession: String
    public init(request: PairingRequest, token: String) {
        baseUrl = request.baseUrl; self.token = token
        relayUrl = request.relayUrl ?? ""; desktopKey = request.desktopKey ?? ""
        relaySession = request.relaySession ?? ""
    }
    public var hasRelay: Bool { !relayUrl.isEmpty && !desktopKey.isEmpty && !relaySession.isEmpty }
    public var displayHost: String { URL(string: baseUrl)?.host ?? "Paired Mac via relay" }
}

public struct UsageView: Decodable, Sendable {
    public let generatedAt: String?
    public let schedulingEnabled: Bool?

    /// A poll and a stream frame can arrive in either order. Preserve the
    /// newer desktop state, including the global scheduling switch.
    public func canReplace(_ current: UsageView?) -> Bool {
        guard let previous = DisplayTime.date(current?.generatedAt) else { return true }
        guard let incoming = DisplayTime.date(generatedAt) else { return false }
        return incoming >= previous
    }
    public let providers: [ProviderUsage]
    public var queueAccounts: [ProviderUsage] { providers.filter(\.allowsControls) }
    public let relayed: Bool?
    public let sampledAgeSeconds: Int?
    public let cursor: CursorUsage?
}

public struct AllowanceWindow: Decodable, Sendable {
    public let remainingPercent: Int
    public let elapsedPercent: Int?
    public let resetsInSeconds: Int?
    public let resetsAt: String?
    public let notStarted: Bool?
}

public struct UsagePool: Decodable, Sendable, Identifiable {
    public let key: String
    public let label: String
    public let role: String?
    public let remainingPercent: Int
    public let elapsedPercent: Int?
    public let reservePercent: Int?
    public let resetsAt: String?
    public let resetsInSeconds: Int?
    public var id: String { key }
}

/// Keep user controls off restricted accounts even across an in-flight refresh.
public func allowsAccountControls(_ provider: String) -> Bool {
    switch provider.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
    case "", "claude", "duet", "anthropic", "anthropic-api-credits": false
    default: true
    }
}

public struct ProviderUsage: Decodable, Sendable, Identifiable {
    public let id: String
    public let provider: String
    public let label: String
    public let plan: String?
    public let accountStatus: String?
    public let paused: Bool?
    public let stale: Bool?
    public let error: String?
    public let staleReason: String?
    public let sourceLabel: String?
    public let session: AllowanceWindow?
    public let sessionUnknown: Bool?
    public let weekly: AllowanceWindow?
    public let weeklyLabel: String?
    public let weeklyNotReported: Bool?
    public let bankedResets: Int?
    public let resetCredits: ResetCredits?
    public let credits: CreditsView?
    public let pools: [UsagePool]?
    public let scheduling: Scheduling?
    public let pendingReset: PendingReset?
    public var name: String { label.isEmpty ? id : label }
    public var longWindowName: String { weeklyLabel?.isEmpty == false ? weeklyLabel! : "Weekly allowance" }
    /// "Weekly" or "Monthly": the long window's name without " allowance".
    public var windowName: String { longWindowName.hasSuffix(" allowance") ? String(longWindowName.dropLast(" allowance".count)) : longWindowName }
    public var shortWindowName: String { longWindowName.localizedCaseInsensitiveContains("monthly") ? "Mo" : "Wk" }
    public var providerName: String { ringProviderName(provider) }
    /// Scoped desktops only send Claude Code status-line readings for display.
    public var allowsControls: Bool { allowsAccountControls(provider) }
    /// A scoped desktop emits Claude only after validating the status-line sample's
    /// age and both windows. Its scheduler still marks that sample stale. Never
    /// use this presentation rule for an action or for dispatch eligibility.
    public func displayOutOfDate(at now: Date) -> Bool {
        guard provider == "claude" else { return isOutOfDate }
        guard let shortEnd = DisplayTime.date(session?.resetsAt),
              let longEnd = DisplayTime.date(weekly?.resetsAt) else { return true }
        return now >= shortEnd || now >= longEnd
    }

    public var isOutOfDate: Bool { stale == true || accountStatus == "stale" }
    public var isStale: Bool { stale == true || accountStatus == "stale" || credits?.stale == true }
    public var ringRemaining: Int? {
        if let credits { return credits.signedOut == true || credits.noPromo == true ? nil : credits.remainingPercent }
        return weekly?.remainingPercent
    }
    public var needsAttention: Bool {
        guard allowsControls else { return false }
        return accountStatus == "signed_out" || accountStatus == "error" || credits?.signedOut == true ||
        !(error ?? "").isEmpty || (isOutOfDate && !(staleReason ?? "").isEmpty)
    }
}

public struct Scheduling: Decodable, Sendable {
    public let reservePercent: Int?
    public let weeklyFloors: [WeeklyFloor]?
    public let decision: String?
    public let reason: String?
    public let projectedTriggerAt: String?
    /// Whether the last decision let work run ("RUN"; "ADMIT" from earlier builds).
    public var admits: Bool { decision == "RUN" || decision == "ADMIT" }
    public var armedFloor: WeeklyFloor? { weeklyFloors?.last { $0.armed == true } }
    public var nextFloor: WeeklyFloor? { weeklyFloors?.first { $0.armed != true } }
}
public struct WeeklyFloor: Decodable, Sendable {
    public let percent: Int
    public let armsInSeconds: Int?
    public let armed: Bool?
}
public struct ResetCredits: Decodable, Sendable {
    public let available: Int
    public let expiries: [String]?
    public let kinds: [ResetKind]?
}
public struct ResetKind: Decodable, Sendable {
    public let kind: String
    public let label: String
    public let available: Int
    public let held: Int?
    public let expiries: [String]?
    public let notes: [String]?
}
public struct PendingReset: Decodable, Sendable {
    public let kind: String
    public let expectedBy: String
    public let source: String?
    public let feeds: [String]?
}
public struct CreditsView: Decodable, Sendable {
    public let headline: String
    public let detail: String
    public let remainingPercent: Int
    public let elapsedPercent: Int?
    public let promoLabel: String?
    public let expiresInSeconds: Int?
    public let ruleLine: String?
    public let paidLabel: String?
    public let expiresAt: String?
    public let decisionLabel: String?
    public let decisionReason: String?
    public let noPromo: Bool?
    public let stale: Bool?
    public let signedOut: Bool?
    public let grants: [CreditGrant]?
}
public struct CreditGrant: Decodable, Sendable {
    public let label: String
    public let amountLabel: String
    public let expiresAt: String?
}
public struct CursorUsage: Decodable, Sendable {
    public let plan: String?
    public let state: String
    /// "healthy", "near" or "paused", for colour.
    public let tone: String?
    public let stale: Bool?
    public let updatedLabel: String?
    public let note: String?
    public let errors: [String]?
    public let notReported: [String]?
    public let groups: [CursorGroup]?
    public let balances: [CursorBalance]?
}
public struct CursorGroup: Decodable, Sendable, Identifiable {
    public let key: String
    public let heading: String
    public let meters: [CursorMeter]
    public var id: String { key }
}
public struct CursorMeter: Decodable, Sendable, Identifiable {
    public let key: String
    public let label: String
    public let valueLabel: String
    public let hasLimit: Bool
    public let remainingPercent: Int
    public let elapsedPercent: Int?
    public let resetsAt: String?
    public let resetsInSeconds: Int?
    public let exhausted: Bool?
    public var id: String { key }
}
public struct CursorBalance: Decodable, Sendable {
    public let label: String
    public let valueLabel: String
    public let nextExpiresAt: String?
}

public struct QueueView: Decodable, Sendable {
    public let providerAccountId: String
    public let snapshotLabel: String?
    public let snapshotStale: Bool?
    public let providerReason: String?
    public let dispatchAvailable: Bool
    public let candidates: [QueueCandidate]

    public func canDispatch(task: String) -> Bool {
        dispatchAvailable && snapshotStale == false && candidates.contains { $0.taskId == task && $0.eligible }
    }
}
public struct QueueCandidate: Decodable, Sendable, Identifiable {
    public let taskId: String
    public let name: String
    public let eligible: Bool
    public let reason: String?
    public let isNextUp: Bool?
    public var id: String { taskId }
}
public struct DispatchResult: Decodable, Sendable {
    public let started: Bool
    public let refused: Bool
    public let runId: String?
    public let reason: String?
    public var title: String { started ? "Run started" : refused ? "Run refused" : "Held by scheduler" }
}

public enum PaceGap: Equatable, Sendable {
    case unknown, onPace, spare(Int), behind(Int)
    public static func calculate(remaining: Int, elapsed: Int?, known: Bool = true) -> Self {
        guard known, let elapsed, elapsed > 0 else { return .unknown }
        let gap = remaining - (100 - elapsed)
        if elapsed < 100 && gap < -5 { return .behind(-gap) }
        if elapsed < 100 && gap >= 15 { return .spare(gap) }
        return .onPace
    }
    public var label: String {
        switch self {
        case .unknown: "Pace unknown"
        case .onPace: "On pace"
        case .spare(let n): "\(n) pts spare"
        case .behind(let n): "\(n) pts behind"
        }
    }
}

public enum DisplayTime {
    // ISO8601DateFormatter is thread-safe; building one per call was hot in chart drawing.
    nonisolated(unsafe) private static let fractional: ISO8601DateFormatter = {
        let formatter = ISO8601DateFormatter(); formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]; return formatter
    }()
    nonisolated(unsafe) private static let plain = ISO8601DateFormatter()
    public static func date(_ value: String?) -> Date? {
        guard let value else { return nil }
        return fractional.date(from: value) ?? plain.date(from: value)
    }
    public static func remaining(_ window: AllowanceWindow, now: Date = Date()) -> String {
        if window.notStarted == true { return "Starts on first use" }
        guard let date = date(window.resetsAt), date.timeIntervalSince1970 > 0 else { return "Reset not reported" }
        let seconds = max(0, Int(date.timeIntervalSince(now)))
        if seconds == 0 { return "Awaiting reset update" }
        if seconds >= 86400 { return "Resets in \(seconds / 86400)d \((seconds % 86400) / 3600)h" }
        if seconds >= 3600 { return "Resets in \(seconds / 3600)h \((seconds % 3600) / 60)m" }
        return "Resets in \(max(1, seconds / 60))m"
    }
}
