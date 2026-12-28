import Foundation
import RedlineCore
import RedlineMobileKit

/// gomobile calls block. Actor isolation keeps them off the main actor and
/// serializes requests without blocking Go's synchronous fallback on an actor hop.
actor CoreService: MobileService, AccountService, EfficiencyService {
    let client: CoreClient
    private let transport: RelayTransport
    private let configuration: PairingConfiguration
    private var stream: CoreUsageStream?
    private var sink: StreamSink?
    private var streamToken = UUID()

    /// Keep actions, notification enrichment and foreground reads on the same scoped API.
    static func scopedClient(_ configuration: PairingConfiguration) -> CoreClient {
        let client = CoreNewClient(configuration.baseUrl, configuration.token)!
        client.enableIOSScope()
        return client
    }

    init(configuration: PairingConfiguration) {
        self.configuration = configuration
        client = Self.scopedClient(configuration)
        transport = RelayTransport(relayUrl: configuration.relayUrl, session: configuration.relaySession,
                                   key: configuration.desktopKey, token: configuration.token)
        if configuration.hasRelay { client.setRelayFallback(transport.bridge) }
    }
    static func pair(_ raw: String, requireRelayOnly: Bool = false) throws -> PairingConfiguration {
        var error: NSError?
        let parsed = CoreParsePairingURL(raw, &error)
        if error != nil { throw CoreFailure(message: "This is not a valid Redline pairing code. Generate a fresh code on your Mac.") }
        let request = try MobileJSON.decode(PairingRequest.self, from: parsed)
        if requireRelayOnly && (!request.baseUrl.isEmpty || !request.hasRelay) {
            throw CoreFailure(message: "The hosted demo did not return a relay-only session.")
        }
        let fallback = RelayTransport(relayUrl: request.relayUrl ?? "", session: request.relaySession ?? "",
                                      key: request.desktopKey ?? "", token: "")
        defer { fallback.close() }
        let token = CoreRedeemPairingVia(request.baseUrl, request.pairingToken, request.hasRelay ? fallback.bridge : nil, &error)
        if let error {
            if CoreIsUnauthorized(error) { throw CoreFailure(message: "This pairing code has expired or was already used. Generate a fresh code on your Mac.") }
            throw CoreFailure(error)
        }
        guard !token.isEmpty else { throw CoreFailure(message: "Pairing returned an empty credential.") }
        return PairingConfiguration(request: request, token: token)
    }
    func usage() throws -> UsageView { try decode(UsageView.self) { try goResult { client.fetchUsage($0) } } }
    func queue(account: String) throws -> QueueView { try decode(QueueView.self) { try goResult { client.fetchQueue(account, error: $0) } } }
    func runs() throws -> RunList { try decode(RunList.self) { try goResult { client.fetchRuns($0) } } }
    func tasks() throws -> TaskList { try decode(TaskList.self) { try goResult { client.fetchTasks($0) } } }
    func accounts() throws -> AccountsView {
        try accountResponse(olderDesktop: true) { try goResult { client.fetchAccounts($0) } }
    }
    func discoverAccounts(provider: AccountProvider) throws -> AccountDiscovery {
        try accountResponse { try goResult { client.discoverAccounts(provider.rawValue, error: $0) } }
    }
    func changeAccount(_ change: AccountChange) throws -> AccountsView {
        try accountResponse {
            try goResult { error in
                switch change {
                case let .add(id, provider, label, card): client.addAccount(id, provider: provider.rawValue, label: label, card: card, error: error)
                case let .rename(id, label): client.renameAccount(id, label: label, error: error)
                case let .setDisabled(id, disabled): client.setAccountDisabled(id, disabled: disabled, error: error)
                case let .remove(id): client.removeAccount(id, error: error)
                }
            }
        }
    }
    private func accountResponse<T: Decodable>(olderDesktop: Bool = false, _ call: () throws -> String) throws -> T {
        try Task.checkCancellation()
        let raw: String
        do { raw = try call() }
        catch {
            let failure = error as NSError
            if olderDesktop && CoreIsNotFound(failure) { throw CoreFailure(message: "Update Redline on your Mac to use account management, then retry.") }
            let reason = CoreAccountRefusalReason(failure)
            if !reason.isEmpty { throw CoreFailure(message: reason) }
            throw CoreFailure(failure)
        }
        do { return try MobileJSON.decode(T.self, from: raw) }
        catch { throw CoreFailure(message: "The account response could not be read. Check that Redline on your Mac is up to date.") }
    }
    func performNotificationAction(_ request: NotificationActionRequest) throws {
        try Task.checkCancellation()
        let gate = NotificationPairingGate(pairing: configuration, expiresAt: Date().addingTimeInterval(8))
        let actionClient = Self.scopedClient(configuration)
        if configuration.hasRelay { actionClient.setRelayFallback(transport.guardedBridge(allowed: { gate.allowed() })) }
        do { try actionClient.performNotificationAction(request.deliveryID, action: request.operation.rawValue, gate: gate) }
        catch { throw CoreFailure(error as NSError) }
    }
    func efficiency(range: EfficiencyRange, excludeEarly: Bool) throws -> EfficiencyReport? {
        try Task.checkCancellation()
        let raw: String
        do { raw = try goResult { client.fetchEfficiency(range.rawValue, excludeEarly: excludeEarly, error: $0) } }
        catch { if CoreIsNotFound(error as NSError) { return nil }; throw CoreFailure(error as NSError) }
        do { return try MobileJSON.decode(EfficiencyReport.self, from: raw) }
        catch { throw CoreFailure(message: "The efficiency report could not be read. Check that your Mac and phone apps are up to date.") }
    }
    func setTaskEnabled(task: String, enabled: Bool) throws {
        try Task.checkCancellation()
        do { try client.controlTask(task, control: enabled ? "enable" : "disable") } catch { throw CoreFailure(error as NSError) }
    }
    func firesales() throws -> FiresalesView? {
        try Task.checkCancellation()
        let raw: String
        do { raw = try goResult { client.listFiresales($0) } }
        catch { if CoreIsNotFound(error as NSError) { return nil }; throw CoreFailure(error as NSError) }
        return try MobileJSON.decode(FiresalesView.self, from: raw)
    }
    func startFiresale(account: String, duration: FiresaleDuration) throws {
        try Task.checkCancellation()
        do { try client.startFiresale(account, until: duration.rawValue) } catch { throw CoreFailure(error as NSError) }
    }
    func stopFiresale(account: String) throws {
        try Task.checkCancellation()
        do { try client.stopFiresale(account) } catch { throw CoreFailure(error as NSError) }
    }
    func runEvents(run: String) throws -> RunEventsView { try decode(RunEventsView.self) { try goResult { client.fetchRunEvents(run, error: $0) } } }
    func markRunsRead(run: String?) throws {
        try Task.checkCancellation()
        do {
            if let run { try client.markRunRead(run) } else { try client.markAllRunsRead() }
        } catch { throw CoreFailure(error as NSError) }
    }
    func logs(run: String, stream: String) throws -> String {
        try Task.checkCancellation()
        do { return try goResult { client.fetchRunLogs(run, stream: stream, error: $0) } } catch { throw CoreFailure(error as NSError) }
    }
    func dispatch(task: String) throws -> DispatchResult { try decode(DispatchResult.self) { try goResult { client.dispatchTask(task, error: $0) } } }
    func control(account: String, action: String) throws {
        try Task.checkCancellation()
        do { try client.controlProvider(account, control: action) } catch { throw CoreFailure(error as NSError) }
    }
    func registerPush(token: String, sandbox: Bool, muted: String = "") throws -> String {
        try Task.checkCancellation()
        do {
            return try goResult { client.registerFilteredPush("ios", provider: sandbox ? "apns_sandbox" : "apns", token: token, muted: muted, error: $0) }
        }
        catch { throw CoreFailure(error as NSError) }
    }
    func unregisterPush() throws {
        do { try client.unregisterPush() } catch { throw CoreFailure(error as NSError) }
    }
    func notifications(after id: Int64) throws -> [NotificationDelivery] {
        try decode([NotificationDelivery].self) { try goResult { client.fetchNotifications(after: id, limit: 1, error: $0) } }
    }
    func decode<T: Decodable>(_ type: T.Type, call: () throws -> String) throws -> T {
        try Task.checkCancellation()
        let raw: String
        do { raw = try call() } catch { throw CoreFailure(error as NSError) }
        do { return try MobileJSON.decode(type, from: raw) }
        catch { throw CoreFailure(message: "This Redline response could not be read. Check that your Mac and phone apps are up to date.") }
    }
    func usageEvents() -> AsyncStream<UsageEvent> {
        guard !Task.isCancelled else { return AsyncStream { $0.finish() } }
        stopStream()
        let token = UUID()
        streamToken = token
        return AsyncStream { continuation in
            let sink = StreamSink(continuation: continuation)
            self.sink = sink
            stream = client.streamUsage(sink)
            continuation.onTermination = { @Sendable _ in Task { await self.stopStream(token: token) } }
        }
    }
    private func stopStream(token: UUID) { if token == streamToken { stopStream() } }
    private func stopStream() {
        stream?.stop(); stream = nil; sink = nil
    }
    func close() { stopStream(); transport.close() }
}

private final class StreamSink: NSObject, CoreUsageStreamSinkProtocol, @unchecked Sendable {
    let continuation: AsyncStream<UsageEvent>.Continuation
    init(continuation: AsyncStream<UsageEvent>.Continuation) { self.continuation = continuation }
    func onUsage(_ payload: String?) {
        if let payload, let view = try? MobileJSON.decode(UsageView.self, from: payload) {
            continuation.yield(.usage(view))
        }
    }
    func onState(_ state: String?) {
        let state = state ?? "failed"
        continuation.yield(.state(state))
        if ["stopped", "failed", "unauthorized", "relayed"].contains(state) { continuation.finish() }
    }
}

/// Go invokes this synchronously on its own goroutines. It must not hop back
/// onto CoreService's actor, whose originating fetch is waiting for this result.
private final class RelayTransport: @unchecked Sendable {
    private let lock = NSLock()
    private let relayUrl: String
    private let session: String
    private let key: String
    private let token: String
    private var relay: CoreRelayClient?
    init(relayUrl: String, session: String, key: String, token: String) {
        self.relayUrl = relayUrl; self.session = session; self.key = key; self.token = token
    }
    private func connection() throws -> CoreRelayClient {
        if let relay, !relay.isSpent() { return relay }
        relay?.close(); relay = nil
        var error: NSError?
        let created = CoreDialRelay(relayUrl, session, key, &error)
        if let error { throw error }
        guard let created else { throw CoreFailure(message: "Could not connect to the relay.") }
        created.setAuthToken(token)
        relay = created
        return created
    }
    var bridge: RLRelayFallback {
        RLRelayFallback { [self] method, path, body, full, error in
            do { return try exchange(method, path: path, body: body, full: full) }
            catch let failure { error?.pointee = failure as NSError; return "" }
        }
    }
    func guardedBridge(allowed: @escaping @Sendable () -> Bool) -> RLRelayFallback {
        RLRelayFallback { [self] method, path, body, full, error in
            do { return try exchange(method, path: path, body: body, full: full, allowed: allowed) }
            catch let failure { error?.pointee = failure as NSError; return "" }
        }
    }
    private func exchange(_ method: String?, path: String?, body: String?, full: Bool, allowed: (() -> Bool)? = nil) throws -> String {
        lock.lock(); defer { lock.unlock() }
        do {
            guard allowed?() != false else { throw CoreFailure(message: "Notification action expired.") }
            let relay = try connection()
            // Native dialing can outlive the callback deadline. Never send a
            // queued mutation after expiry, disable or a pairing change.
            guard allowed?() != false else { throw CoreFailure(message: "Notification action expired.") }
            if full { return try goResult { relay.answerFull(method, reqPath: path, body: body, error: $0) } }
            return try goResult { relay.answer(method, reqPath: path, body: body, error: $0) }
        } catch {
            relay?.close(); relay = nil
            throw error
        }
    }
    func close() {
        lock.lock(); defer { lock.unlock() }
        relay?.close(); relay = nil
    }
}

/// Non-null NSString returns are imported with NSErrorPointer, whereas Bool
/// methods import as throws. Never mistake an empty string plus NSError for success.
func goResult<T>(_ call: (NSErrorPointer) -> T) throws -> T {
    var error: NSError?
    let value = call(&error)
    if let error { throw error }
    return value
}

struct CoreFailure: LocalizedError, Sendable {
    let message: String
    let unauthorized: Bool
    init(message: String) { self.message = message; unauthorized = false }
    init(_ error: NSError) {
        unauthorized = CoreIsUnauthorized(error)
        if unauthorized { message = "Your Mac rejected this pairing. Unpair and scan a fresh code." }
        else if CoreIsIOSUpgradeRequired(error) { message = "Update Redline on your Mac to use this version of the iPhone app." }
        else if CoreIsNotFound(error) { message = "The requested item is no longer available. Refresh to check its current state." }
        else if CoreIsForbidden(error) { message = "Your Mac refused this action for this paired device." }
        else if CoreIsHostOffline(error) { message = "Your Mac is offline. Open Redline on the Mac and try again." }
        else if CoreIsTooManyPhones(error) { message = "Too many devices are connected to this Mac through the relay. Disconnect another device and try again." }
        else if CoreIsEntitlementRefused(error) || CoreIsEntitlementExpiredMidSession(error) {
            message = "Relay access is unavailable. Check the relay settings in Redline on your Mac."
        } else {
            // Core errors can contain server details. Keep credentials and URLs out
            // of UI diagnostics and logs; the action's outcome may be unknown.
            message = "Redline could not complete this request. Check your Mac and connection, then refresh. If you submitted an action, check its result before retrying."
        }
    }
    var errorDescription: String? { message }
}
