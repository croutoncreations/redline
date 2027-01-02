import Foundation

public enum UsageEvent: Sendable {
    case usage(UsageView)
    case state(String)
}

public protocol SchedulingService: Sendable {
    func setScheduling(_ enabled: Bool) async throws
}

public protocol MobileService: Sendable {
    func usage() async throws -> UsageView
    func queue(account: String) async throws -> QueueView
    func runs() async throws -> RunList
    func logs(run: String, stream: String) async throws -> String
    func dispatch(task: String) async throws -> DispatchResult
    func control(account: String, action: String) async throws
    func tasks() async throws -> TaskList
    func setTaskEnabled(task: String, enabled: Bool) async throws
    func firesales() async throws -> FiresalesView?
    func startFiresale(account: String, duration: FiresaleDuration) async throws
    func stopFiresale(account: String) async throws
    func runEvents(run: String) async throws -> RunEventsView
    func markRunsRead(run: String?) async throws
    func usageEvents() async -> AsyncStream<UsageEvent>
    func close() async
}

/// Demo data uses the production core's JSON shape. Nothing in this service opens a network connection.
public actor DemoService: MobileService, SchedulingService, AccountService, EfficiencyService {
    private let accountService = DemoAccountService()
    public func accounts() async throws -> AccountsView { try await accountService.accounts() }
    public func discoverAccounts(provider: AccountProvider) async throws -> AccountDiscovery { try await accountService.discoverAccounts(provider: provider) }
    private var editedAccounts: [AccountEntry] = []
    public func changeAccount(_ change: AccountChange) async throws -> AccountsView {
        let result = try await accountService.changeAccount(change)
        editedAccounts = result.accounts.filter(\.editable)
        return result
    }
    public enum Scenario: Sendable { case overview, attention, empty, fleet }
    private var schedulingEnabled = true
    public func setScheduling(_ enabled: Bool) { schedulingEnabled = enabled }
    private let scenario: Scenario
    private var disabled: Set<String> = []
    private var dispatched: [(id: String, task: String)] = []
    private var disabledTasks: Set<String> = ["tests"]
    private var readRuns: Set<String> = []
    private var sales: [String: Date] = [:]
    // For the Resets page (Resets.swift).
    let started = Date()
    var announcementSale = false
    public init(scenario: Scenario = .overview) { self.scenario = scenario }
    public static func fixture(_ name: String) throws -> String {
        guard let url = Bundle.module.url(forResource: name, withExtension: "json") else {
            throw CocoaError(.fileNoSuchFile)
        }
        let raw = try String(contentsOf: url, encoding: .utf8)
        let formatter = ISO8601DateFormatter()
        return raw.replacingOccurrences(of: "{WEEK_RESET}", with: formatter.string(from: Date().addingTimeInterval(3 * 86400)))
            .replacingOccurrences(of: "{SESSION_RESET}", with: formatter.string(from: Date().addingTimeInterval(7200)))
            .replacingOccurrences(of: "{MONTH_RESET}", with: formatter.string(from: Date().addingTimeInterval(19 * 86400)))
            .replacingOccurrences(of: "{SOON_RESET}", with: formatter.string(from: Date().addingTimeInterval(20 * 3600 - 60)))
            .replacingOccurrences(of: "{LATER_RESET}", with: formatter.string(from: Date().addingTimeInterval(8 * 86400)))
    }
    public func usage() throws -> UsageView {
        let raw = try Self.fixture("usage")
        var object = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        var providers = object["providers"] as! [[String: Any]]
        if scenario == .empty {
            providers = []
            object.removeValue(forKey: "cursor")
        } else if scenario == .attention {
            providers.insert(["id": "travel", "provider": "codex", "label": "Travel laptop", "plan": "Pro", "account_status": "signed_out",
                              "stale": true, "stale_reason": "Codex CLI signed out. Sign in again on your Mac.",
                              "weekly": ["remaining_percent": 35, "elapsed_percent": 50]], at: 0)
            providers[2]["stale"] = true
        } else if scenario == .fleet {
            // A larger synthetic fleet for the filter chips and the three-column grid.
            let extra: [(id: String, label: String, from: Int, weekly: Int, session: Int?)] = [
                ("docs", "Docs team", 0, 83, 90), ("design", "Design review", 0, 57, 61), ("pipeline", "Data pipeline", 2, 92, nil),
                ("mobile", "Mobile app", 2, 46, nil), ("support-api", "Support bot", 4, 0, nil)]
            let base = providers
            for item in extra {
                var copy = base[item.from]
                copy["id"] = item.id; copy["label"] = item.label; copy.removeValue(forKey: "reset_credits"); copy.removeValue(forKey: "pools")
                if copy["credits"] == nil {
                    var weekly = copy["weekly"] as! [String: Any]; weekly["remaining_percent"] = item.weekly; copy["weekly"] = weekly
                    if let session = item.session, var window = copy["session"] as? [String: Any] { window["remaining_percent"] = session; copy["session"] = window }
                }
                providers.append(copy)
            }
        }
        for account in editedAccounts {
            if let index = providers.firstIndex(where: { $0["id"] as? String == account.id }) {
                if account.disabled { providers.remove(at: index) }
                else { providers[index]["label"] = account.label }
            } else if !account.disabled && account.id != "studio" {
                providers.append(["id": account.id, "provider": account.provider, "label": account.label,
                                  "stale": true, "stale_reason": "Waiting for first reading"])
            }
        }
        for i in providers.indices where disabled.contains(providers[i]["id"] as! String) {
            providers[i]["paused"] = true
        }
        object["scheduling_enabled"] = schedulingEnabled
        object["providers"] = providers
        return try MobileJSON.decode(UsageView.self, from: String(decoding: JSONSerialization.data(withJSONObject: object), as: UTF8.self))
    }
    public func queue(account: String) throws -> QueueView {
        var object = try JSONSerialization.jsonObject(with: Data(Self.fixture("queue").utf8)) as! [String: Any]
        object["provider_account_id"] = account
        if disabled.contains(account) {
            object["dispatch_available"] = false
            object["provider_reason"] = "Account paused in this demo"
        }
        var candidates = object["candidates"] as! [[String: Any]]
        for i in candidates.indices where disabledTasks.contains(candidates[i]["task_id"] as! String) {
            candidates[i]["eligible"] = false
            candidates[i]["reason"] = "Task disabled"
        }
        object["candidates"] = candidates
        return try MobileJSON.decode(QueueView.self, from: String(decoding: JSONSerialization.data(withJSONObject: object), as: UTF8.self))
    }
    public func runs() throws -> RunList {
        var object = try JSONSerialization.jsonObject(with: Data(Self.fixture("runs").utf8)) as! [String: Any]
        var items = object["runs"] as! [[String: Any]]
        items.insert(contentsOf: dispatched.map { run in
            ["id": run.id, "name": run.task == "docs" ? "Refresh developer docs" : "Review dependency updates",
             "state": "completed", "running": false, "succeeded": true, "unread": true, "relative_label": "just now", "duration_label": "2s",
             "meta_label": "Demo simulation", "summary": "Simulated successfully. No agent or command was executed."] as [String: Any]
        }, at: 0)
        for i in items.indices { items[i]["unread"] = !readRuns.contains(items[i]["id"] as! String) }
        object["runs"] = items
        return try MobileJSON.decode(RunList.self, from: String(decoding: JSONSerialization.data(withJSONObject: object), as: UTF8.self))
    }
    public func logs(run: String, stream: String) throws -> String {
        guard let item = try runs().runs.first(where: { $0.id == run }) else { throw DemoOperationError.unavailable }
        if item.status == .failed {
            return stream == "stderr" ? (item.error ?? "Simulated validation failed.") : "Redline demo · synthetic output\n\n✓ Loaded example repository\nChecking configuration…"
        }
        return stream == "stderr" ? "No errors in this simulated run." : "Redline demo · synthetic output\n\n✓ Loaded example repository\n✓ Reviewed the requested changes\n✓ Completed the simulated job\n\nNo agent command was executed and no provider allowance was consumed."
    }
    public func dispatch(task: String) throws -> DispatchResult {
        guard try tasks().tasks.contains(where: { $0.id == task && $0.canDispatch }) else { throw DemoOperationError.unavailable }
        if task == "tests" { return try MobileJSON.decode(DispatchResult.self, from: #"{"started":false,"refused":false,"reason":"Cooldown · ready in 30 minutes"}"#) }
        dispatched.insert((id: UUID().uuidString, task: task), at: 0)
        return try MobileJSON.decode(DispatchResult.self, from: #"{"started":true,"refused":false,"reason":"Simulated run completed. No real job was submitted."}"#)
    }
    public func control(account: String, action: String) {
        if action == "pause" { disabled.insert(account) }
        if action == "resume" { disabled.remove(account) }
    }
    public func tasks() throws -> TaskList {
        let ids = ["docs", "deps", "tests"]
        let names = ["Refresh developer docs", "Review dependency updates", "Expand integration coverage"]
        let rows: [[String: Any]] = zip(ids, names).map { id, name in
            ["id": id, "name": name, "type": "recurring", "state": "queued", "enabled": !disabledTasks.contains(id), "dispatchable": !disabledTasks.contains(id)]
        }
        return try MobileJSON.decode(TaskList.self, from: String(decoding: JSONSerialization.data(withJSONObject: ["tasks": rows]), as: UTF8.self))
    }
    public func setTaskEnabled(task: String, enabled: Bool) throws {
        guard try tasks().tasks.contains(where: { $0.id == task }) else { throw DemoOperationError.unavailable }
        if enabled { disabledTasks.remove(task) } else { disabledTasks.insert(task) }
    }
    public func firesales() throws -> FiresalesView? {
        let view = try usage()
        let eligible: [[String: Any]] = view.providers.filter { $0.weekly != nil && $0.credits == nil }.map { account in
            var row: [String: Any] = ["account": account.id, "label": account.name]
            if let reset = account.weekly?.resetsAt { row["weekly_resets_at"] = reset }
            if account.paused == true { row["reason_unavailable"] = "Account paused" }
            else if account.isStale { row["reason_unavailable"] = "Usage is out of date" }
            else if account.weekly?.remainingPercent == 0 { row["reason_unavailable"] = "Weekly allowance used up" }
            return row
        }
        let formatter = ISO8601DateFormatter()
        let manual = sales.map { ["account": $0.key, "deadline": formatter.string(from: $0.value)] }
        return try MobileJSON.decode(FiresalesView.self, from: String(decoding: JSONSerialization.data(withJSONObject: ["manual": manual, "eligible": eligible]), as: UTF8.self))
    }
    public func startFiresale(account: String, duration: FiresaleDuration) throws {
        guard let view = try firesales(), view.canStart(account: account, duration: duration) else { throw DemoOperationError.unavailable }
        let reset = view.eligible.first { $0.account == account }?.weeklyResetsAt.flatMap(DisplayTime.date)
        sales[account] = duration == .weeklyReset ? reset : Date().addingTimeInterval(duration == .twoHours ? 7200 : 900)
    }
    public func stopFiresale(account: String) throws {
        guard sales.removeValue(forKey: account) != nil else { throw DemoOperationError.unavailable }
    }
    public func runEvents(run: String) throws -> RunEventsView {
        guard let item = try runs().runs.first(where: { $0.id == run }) else { throw DemoOperationError.unavailable }
        let raw = #"{"events":[{"type":"run.started","label":"Run started","since_start_label":""},{"type":"workspace.prepared","label":"Workspace ready","since_start_label":"1s"},{"type":"run.completed","label":"Simulated run finished","since_start_label":"2s"}]}"#
        return try MobileJSON.decode(RunEventsView.self, from: item.succeeded ? raw : raw.replacingOccurrences(of: "run.completed", with: "run.failed").replacingOccurrences(of: "Simulated run finished", with: "Simulated run failed"))
    }
    public func markRunsRead(run: String?) throws {
        let current = try runs().runs
        if let run {
            guard current.contains(where: { $0.id == run }) else { throw DemoOperationError.unavailable }
            readRuns.insert(run)
        } else { readRuns.formUnion(current.map(\.id)) }
    }
    public func efficiency(range: EfficiencyRange, excludeEarly: Bool) -> EfficiencyReport? {
        DemoEfficiency.report(range: range, excludeEarly: excludeEarly, empty: scenario == .empty)
    }
    public func usageEvents() -> AsyncStream<UsageEvent> { AsyncStream { $0.finish() } }
    public func close() {}
}

private enum DemoOperationError: LocalizedError {
    case unavailable
    var errorDescription: String? { "This demo action is unavailable. Refresh to check its current state." }
}

/// A build can point at a Crouton HQ session broker. The broker mints a fresh,
/// short-lived relay-only pairing code; a static shared credential is never bundled.
public final class HostedDemoBootstrap: NSObject, URLSessionTaskDelegate, Sendable {
    public func pairingURL(endpoint: URL) async throws -> String {
        try await createSession(endpoint: endpoint).pairingURL
    }
    public func createSession(endpoint: URL) async throws -> HostedDemoLease {
        guard endpoint.scheme == "https", endpoint.host != nil,
              endpoint.user == nil, endpoint.password == nil, endpoint.fragment == nil else {
            throw BootstrapError.insecureEndpoint
        }
        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = 15
        configuration.timeoutIntervalForResource = 20
        configuration.httpCookieStorage = nil
        configuration.urlCache = nil
        let session = URLSession(configuration: configuration, delegate: self, delegateQueue: nil)
        defer { session.invalidateAndCancel() }
        var request = URLRequest(url: endpoint)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        let (bytes, response) = try await session.bytes(for: request)
        try Self.validateStatus((response as? HTTPURLResponse)?.statusCode)
        var data = Data()
        for try await byte in bytes {
            guard data.count < 16_384 else { throw BootstrapError.invalidResponse }
            data.append(byte)
        }
        struct Response: Decodable { let pairing_url: String; let release_token: String; let expires_at: String }
        guard let response = try? JSONDecoder().decode(Response.self, from: data),
              !response.pairing_url.isEmpty,
              response.release_token.range(of: #"^[A-Za-z0-9_-]{43}$"#, options: .regularExpression) != nil,
              let expires = DisplayTime.date(response.expires_at), expires > Date(),
              expires.timeIntervalSinceNow <= 3605 else { throw BootstrapError.invalidResponse }
        return HostedDemoLease(pairingURL: response.pairing_url, expiresAt: expires,
                               endpoint: endpoint, releaseToken: response.release_token)
    }
    public func urlSession(_ session: URLSession, task: URLSessionTask,
                           willPerformHTTPRedirection response: HTTPURLResponse,
                           newRequest request: URLRequest) async -> URLRequest? { nil }
    static func validateStatus(_ status: Int?) throws {
        if status == 429 { throw BootstrapError.rateLimited }
        guard status == 201 else { throw BootstrapError.unavailable }
    }

    public enum BootstrapError: LocalizedError {
        case insecureEndpoint, unavailable, invalidResponse, rateLimited
        public var errorDescription: String? {
            switch self {
            case .insecureEndpoint: "The hosted demo requires a secure HTTPS endpoint."
            case .unavailable: "The hosted demo is busy or unavailable. Tap Explore demo to try it offline."
            case .rateLimited: "This network has reached the hosted demo limit. Tap Explore demo to continue offline or try again in ten minutes."
            case .invalidResponse: "The hosted demo returned an invalid session."
            }
        }
    }
}

public struct HostedDemoLease: Sendable, CustomStringConvertible {
    public let pairingURL: String
    public let expiresAt: Date
    private let endpoint: URL
    private let releaseToken: String
    public var description: String { "HostedDemoLease(expiresAt: \(expiresAt), credentials: [redacted])" }
    fileprivate init(pairingURL: String, expiresAt: Date, endpoint: URL, releaseToken: String) {
        self.pairingURL = pairingURL; self.expiresAt = expiresAt
        self.endpoint = endpoint; self.releaseToken = releaseToken
    }
    /// Release is best effort; the server's absolute expiry is the fallback.
    public func release() async {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = 10; configuration.timeoutIntervalForResource = 10
        let session = URLSession(configuration: configuration, delegate: HostedDemoBootstrap(), delegateQueue: nil)
        defer { session.invalidateAndCancel() }
        var request = URLRequest(url: endpoint)
        request.httpMethod = "DELETE"
        request.setValue("Bearer " + releaseToken, forHTTPHeaderField: "Authorization")
        _ = try? await session.data(for: request)
    }
}
