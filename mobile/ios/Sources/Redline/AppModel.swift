import Foundation
import Observation
import UserNotifications
import RedlineMobileKit

@MainActor @Observable
final class AppModel {
    enum Tab: String, CaseIterable { case usage = "Usage", efficiency = "Efficiency", queue = "Queue", runs = "Runs", inbox = "Inbox" }
    private(set) var inbox: InboxModel?
    private(set) var service: (any MobileService)?
    private(set) var accountsModel: AccountsModel?
    private(set) var efficiencyModel: EfficiencyModel?
    private(set) var resetsModel: ResetsModel?
    /// The Resets sheet, and what it was opened on.
    var resetsRequest: ResetsRequest?
    /// Bumped when an alert navigates: an open sheet would hold Resets back.
    /// Follow-up review ignores it, so an unsent draft is never dropped.
    private(set) var closeSheets = 0
    func openResets(_ target: String) { if resetsModel != nil { resetsRequest = ResetsRequest(target: target) } }
    private(set) var pairing: PairingConfiguration?
    private(set) var isDemo = false
    private(set) var generation = UUID()
    var tab = Tab.usage
    var usageData: UsageView?
    var queueData: QueueView?
    var runData: RunList?
    private var reviewPrompt = ReviewPrompt()
    private(set) var reviewReady = false

    func beginNextReviewSession() {
        reviewReady = false
        reviewPrompt = ReviewPrompt()
    }

    func claimReview() -> Bool {
        guard reviewReady, !isDemo, pairing != nil,
              let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String else { return false }
        reviewReady = false
        return reviewPrompt.claim(version: version)
    }

    var taskData: TaskList?
    var tasksLoading = false
    var tasksError: String?
    var firesaleData: FiresalesView?
    var firesalesLoading = false
    var firesalesError: String?
    var readError: String?
    var markingRead = false
    private var tasksRequest = UUID()
    private var firesalesRequest = UUID()
    private var readingRuns: Set<String> = []
    private var failedReadRun: String?
    var selectedAccount = ""
    var usageLoading = false
    var queueLoading = false
    var runsLoading = false
    var pairingBusy = false
    var actionBusy = false
    private(set) var schedulingUnconfirmed = false
    var pairingError: String?
    var usageError: String?
    var queueError: String?
    var runsError: String?
    var actionMessage: String?
    var streamState = "connecting"
    var lastReceived: Date?
    private(set) var fresh = false
    private var usageRequest = UUID()
    private var queueRequest = UUID()
    private var runsRequest = UUID()
    private var usageVersion = 0
    private var foregroundToken = UUID()
    private var foregroundSuspended = false
    private let store = KeychainPairingStore()
    private var hostedSession = false
    private var hostedLease: HostedDemoLease?

    init() {
        #if DEBUG
        if ProcessInfo.processInfo.arguments.contains("--demo") {
            let arguments = ProcessInfo.processInfo.arguments
            let scenario: DemoService.Scenario = arguments.contains("--demo-empty") ? .empty : arguments.contains("--demo-attention") ? .attention : arguments.contains("--demo-fleet") ? .fleet : .overview
            attach(DemoService(scenario: scenario), pairing: nil); isDemo = true; fresh = true
            // UI tests cannot deliver a push; this stands in for tapping one.
            if arguments.contains("--demo-reset-alert") {
                Task { @MainActor in
                    // The task list loads when its sheet opens, so the alert always finds it up.
                    while taskData == nil { try? await Task.sleep(for: .milliseconds(200)) }
                    try? await Task.sleep(for: .seconds(2))
                    PushState.shared.openedResets = "demo-missed"; PushState.shared.opened = ("reset", UUID())
                }
            }
            return
        }
        if ProcessInfo.processInfo.arguments.contains("--unpaired") { return }
        #endif
        do {
            if let pairing = try store.load() { attach(CoreService(configuration: pairing), pairing: pairing) }
        } catch { pairingError = error.localizedDescription }
    }
    init(service: any MobileService) { attach(service, pairing: nil) }
    var connected: Bool { service != nil }
    var snapshotStale: Bool { !fresh || usageError != nil }
    var connectionLabel: String {
        if isDemo { return hostedSession ? "Hosted demo · relay" : "Demo · synthetic data" }
        if usageData != nil && snapshotStale { return "Last received · reconnecting" }
        if usageError != nil { return "Unavailable" }
        if streamState == "live" { return "Live · direct" }
        if usageData?.relayed == true { return "Relay" }
        return "Connecting"
    }
    var demoEndpoint: URL? {
        guard let value = Bundle.main.object(forInfoDictionaryKey: "RedlineDemoSessionURL") as? String,
              value.hasPrefix("https://") else { return nil }
        return URL(string: value)
    }
    var isHostedDemo: Bool { hostedSession }
    var hostedDemoExpiresAt: Date? { hostedLease?.expiresAt }
    var hostedDemoExpired: Bool { hostedLease.map { $0.expiresAt <= Date() } ?? false }
    func enterDemo() { attach(DemoService(), pairing: nil); isDemo = true; fresh = true }
    private func attach(_ service: any MobileService, pairing: PairingConfiguration?) {
        accountsModel?.invalidate(); efficiencyModel?.invalidate(); resetsModel?.invalidate()
        inbox?.invalidate()
        if service is DemoService {
            inbox = InboxModel(service: DemoInbox())
        } else if !hostedSession, let source = service as? any InboxService {
            inbox = InboxModel(service: source)
            inbox?.onBadge = { count in
                if PushState.shared.enabled && !PushState.shared.muted.contains(.followups) { UNUserNotificationCenter.current().setBadgeCount(count) { _ in } }
            }
        } else { inbox = nil }
        self.service = service; self.pairing = pairing; foregroundSuspended = false
        generation = UUID(); pairingError = nil
        accountsModel = !hostedSession ? (service as? any AccountService).map { AccountsModel(service: $0) } : nil
        accountsModel?.onApplied = { [weak self] in
            Task { [weak self] in await self?.refreshUsage() }
        }
        // The hosted demo broker does not serve metrics; its screen explains that instead.
        efficiencyModel = !hostedSession ? (service as? any EfficiencyService).map { EfficiencyModel(service: $0) } : nil
        resetsModel = !hostedSession ? (service as? any ResetsService).map { ResetsModel(service: $0, defaults: pairing == nil ? nil : .standard) } : nil
    }
    func pair(_ raw: String, hosted: Bool = false) async {
        guard !pairingBusy else { return }
        let identity = generation
        pairingBusy = true; pairingError = nil
        defer { pairingBusy = false }
        do {
            // A detached task is necessary: making this async alone would still
            // execute a blocking Go call on the main actor in Swift 6.
            let configuration = try await Task.detached { try CoreService.pair(raw, requireRelayOnly: hosted) }.value
            try Task.checkCancellation()
            guard identity == generation else { return }
            if !hosted { try store.save(configuration) }
            let core = CoreService(configuration: configuration)
            // A broker can still redeem a pairing even if it predates the scoped API.
            // Stay on the welcome screen so the caller releases the unused lease.
            var preview: UsageView?
            if hosted {
                do { preview = try await core.usage() }
                catch { await core.close(); throw error }
                guard !Task.isCancelled, identity == generation else { await core.close(); return }
            }
            hostedSession = hosted
            attach(core, pairing: configuration)
            isDemo = hosted
            if let preview { acceptUsage(preview) }
        } catch is CancellationError { }
        catch {
            guard identity == generation, !Task.isCancelled else { return }
            pairingError = hosted
                ? HostedDemoBootstrap.BootstrapError.unavailable.localizedDescription
                : error.localizedDescription
        }
    }
    func startHostedDemo() async {
        guard let endpoint = demoEndpoint, !pairingBusy else { return }
        let identity = generation
        pairingBusy = true; pairingError = nil
        do {
            let lease = try await HostedDemoBootstrap().createSession(endpoint: endpoint)
            guard !Task.isCancelled, identity == generation, !connected else {
                pairingBusy = false
                await lease.release()
                return
            }
            pairingBusy = false
            await pair(lease.pairingURL, hosted: true)
            if connected && isHostedDemo { hostedLease = lease }
            else { await lease.release() }
        } catch {
            pairingBusy = false
            guard identity == generation, !Task.isCancelled, !(error is CancellationError) else { return }
            if let network = error as? URLError {
                guard network.code != .cancelled else { return }
                let reason = network.code == .timedOut ? "The hosted demo timed out." : "Couldn’t reach the hosted demo."
                pairingError = reason + " Tap Explore demo to continue offline."
            } else {
                pairingError = error.localizedDescription
            }
        }
    }
    func unpair() {
        do { if pairing != nil && !isDemo && !hostedSession { try store.clear() } }
        catch { actionMessage = error.localizedDescription; return }
        let realPairing = !isDemo && pairing != nil
        let unregister = realPairing && PushState.shared.needsRemoteRemoval
        if realPairing {
            resetsModel?.forgetDismissals()
            reviewPrompt.forgetHistory()
            beginNextReviewSession()
            PushState.shared.forgetPairing()
            UNUserNotificationCenter.current().setBadgeCount(0) { _ in }
            UNUserNotificationCenter.current().removeAllDeliveredNotifications()
            UNUserNotificationCenter.current().removeAllPendingNotificationRequests()
        }
        let previous = service
        inbox?.invalidate(); inbox = nil
        accountsModel?.invalidate(); accountsModel = nil
        efficiencyModel?.invalidate(); efficiencyModel = nil
        resetsModel?.invalidate(); resetsModel = nil; resetsRequest = nil
        let lease = hostedLease
        hostedLease = nil
        schedulingUnconfirmed = false
        generation = UUID(); service = nil; pairing = nil; isDemo = false; hostedSession = false
        usageData = nil; queueData = nil; runData = nil; lastReceived = nil; selectedAccount = ""
        taskData = nil; firesaleData = nil; tasksError = nil; firesalesError = nil; readError = nil
        tasksLoading = false; firesalesLoading = false; markingRead = false; readingRuns = []
        failedReadRun = nil
        usageError = nil; queueError = nil; runsError = nil; actionMessage = nil
        usageLoading = false; queueLoading = false; runsLoading = false; actionBusy = false
        fresh = false; streamState = "connecting"; tab = .usage
        let identity = generation
        Task {
            if unregister, let core = previous as? CoreService {
                do { try await core.unregisterPush() }
                catch {
                    if identity == generation {
                        pairingError = "Unpaired locally. We could not confirm alert removal. Revoke this device on your previous Mac."
                    }
                }
            }
            await previous?.close(); await lease?.release()
        }
    }
    func synchronizePush() async {
        guard !isDemo, let core = service as? CoreService, pairing != nil else { return }
        await PushState.shared.synchronize(with: core)
    }
    func openNotification(kind: String?, resets: String? = nil) {
        // Without the alert's details a reset still opens the page.
        if let target = resets ?? (kind == "reset" ? "" : nil) {
            closeSheets += 1
            tab = .usage
            openResets(target)
            return
        }
        resetsRequest = nil
        if kind == "followup", let inbox {
            inbox.filter = .open
            if inbox.supported { tab = .inbox }
            else {
                let previous = tab
                Task {
                    await inbox.refresh()
                    if self.inbox === inbox, inbox.supported, tab == previous { tab = .inbox }
                }
            }
        } else { tab = kind == "job" ? .runs : .usage }
    }
    func suspendForeground() {
        foregroundSuspended = true
        foregroundToken = UUID()
        usageRequest = UUID(); queueRequest = UUID(); runsRequest = UUID()
        fresh = false; streamState = "stopped"
    }
    func runForeground(pollInterval: Duration = .seconds(20)) async {
        // SwiftUI can cancel an old task before it gets actor time. It must not
        // supersede the new foreground session's token or in-flight read.
        guard !Task.isCancelled, let service else { return }
        foregroundSuspended = false
        let identity = generation
        let visibleTab = tab
        let token = UUID()
        foregroundToken = token
        streamState = visibleTab == .usage ? "connecting" : "stopped"
        await refreshUsage()
        guard !Task.isCancelled, identity == generation, token == foregroundToken else { return }
        // A registration that failed while the Mac was unreachable is retried
        // once it answers again; an already-registered token is a no-op.
        if usageError == nil { await synchronizePush() }
        if visibleTab == .usage { await refreshFiresales(); await refreshResets() }
        guard !Task.isCancelled, identity == generation, token == foregroundToken else { return }
        await withTaskGroup(of: Void.self) { group in
            if visibleTab != .inbox, let inbox {
                group.addTask { await inbox.refreshBadge() }
            }
            if visibleTab == .usage {
                group.addTask { [weak self] in
                    await self?.followUsage(service, identity: identity, foreground: token, pollInterval: pollInterval)
                }
            }
            group.addTask { [weak self] in
                while !Task.isCancelled {
                    do { try await Task.sleep(for: pollInterval) } catch { return }
                    await self?.refreshVisible(identity: identity, foreground: token)
                }
            }
            await group.waitForAll()
        }
        if identity == generation && token == foregroundToken { fresh = false }
    }
    private func followUsage(_ service: any MobileService, identity: UUID, foreground: UUID, pollInterval: Duration) async {
        while !Task.isCancelled, identity == generation, foreground == foregroundToken {
            for await event in await service.usageEvents() {
                guard !Task.isCancelled, identity == generation, foreground == foregroundToken else { return }
                apply(event, identity: identity, foreground: foreground)
            }
            // The relay carries individual reads only. Resume streaming when a
            // subsequent poll reaches the desktop directly, without reopening Usage.
            guard streamState == "relayed", pairing?.baseUrl.isEmpty != true else { return }
            let previous = lastReceived
            repeat {
                do { try await Task.sleep(for: pollInterval) } catch { return }
                guard identity == generation, foreground == foregroundToken else { return }
            } while lastReceived == previous || snapshotStale || usageData?.relayed == true
            streamState = "connecting"
        }
    }
    private func apply(_ event: UsageEvent, identity: UUID, foreground: UUID) {
        guard !Task.isCancelled, !foregroundSuspended, identity == generation, foreground == foregroundToken else { return }
        switch event {
        case .usage(let view):
            guard view.canReplace(usageData) else { return }
            usageVersion += 1; acceptUsage(view); streamState = "live"
        case .state(let state):
            let wasLive = streamState == "live"
            streamState = state
            if ["reconnecting", "failed", "unauthorized"].contains(state) { fresh = false }
            if state == "unauthorized" { usageError = "Your Mac rejected this pairing. Scan a new code." }
            // A dropped stream (tailnet gone) should not leave the screen waiting
            // for the next poll: read once now, which uses the relay if needed.
            if wasLive && ["reconnecting", "relayed"].contains(state) {
                Task { [weak self] in await self?.refreshVisible(identity: identity, foreground: foreground) }
            }
        }
    }
    private func refreshVisible(identity: UUID, foreground: UUID) async {
        guard !Task.isCancelled, !foregroundSuspended, identity == generation, foreground == foregroundToken else { return }
        // A connected stream is not proof that a fresh snapshot has arrived.
        if snapshotStale || streamState != "live" { await refreshUsage() }
        if usageError == nil { await synchronizePush() }
        if tab == .usage { await refreshFiresales(); await refreshResets() }
        if tab == .queue { await refreshQueue() }
        if tab == .runs { await refreshRuns() }
        guard !Task.isCancelled, identity == generation, foreground == foregroundToken else { return }
        if tab == .inbox { await inbox?.refresh() }
        else { await inbox?.refreshBadge() }
    }
    private func acceptUsage(_ view: UsageView) {
        usageData = view; usageError = nil; fresh = true; lastReceived = Date()
        let account = Self.queueAccount(in: view, selected: selectedAccount, hosted: hostedSession)
        if account != selectedAccount { selectedAccount = account }
    }
    static func queueAccount(in view: UsageView, selected: String, hosted: Bool) -> String {
        let accounts = view.queueAccounts
        if accounts.contains(where: { $0.id == selected }) { return selected }
        // The hosted fixture also has a deliberately stale account with no jobs.
        if hosted, let personal = accounts.first(where: { $0.id == "codex-main" && !$0.isStale }) {
            return personal.id
        }
        return accounts.first?.id ?? ""
    }
    func refreshUsage() async {
        guard !Task.isCancelled, !foregroundSuspended, let service else { return }
        if hostedDemoExpired {
            fresh = false; usageError = "This demo session has ended. Leave the demo and connect again to start a fresh session."
            return
        }
        let identity = generation, request = UUID(), version = usageVersion
        usageRequest = request; usageLoading = true
        defer { if identity == generation && request == usageRequest { usageLoading = false } }
        do {
            let view = try await service.usage()
            guard !Task.isCancelled, !foregroundSuspended, identity == generation, request == usageRequest,
                  view.canReplace(usageData) else { return }
            // Only a provably newer poll may supersede a frame delivered during this request.
            if version != usageVersion {
                guard let incoming = DisplayTime.date(view.generatedAt),
                      let current = DisplayTime.date(usageData?.generatedAt), incoming > current else { return }
            }
            acceptUsage(view)
        } catch {
            guard !Task.isCancelled, !foregroundSuspended, identity == generation, request == usageRequest, version == usageVersion else { return }
            usageError = error.localizedDescription; fresh = false
        }
    }
    var supportsScheduling: Bool {
        !hostedSession && service is any SchedulingService && usageData?.schedulingEnabled != nil
    }
    func canSetScheduling(_ enabled: Bool) -> Bool {
        supportsScheduling && !snapshotStale && !actionBusy && !foregroundSuspended && usageData?.schedulingEnabled == !enabled
    }
    func checkScheduling() async {
        let identity = generation
        let previous = lastReceived
        await refreshUsage()
        if identity == generation, lastReceived != previous, !snapshotStale { schedulingUnconfirmed = false }
    }
    func setScheduling(_ enabled: Bool) async {
        guard !Task.isCancelled, canSetScheduling(enabled), let scheduler = service as? any SchedulingService else { return }
        let identity = generation
        actionBusy = true
        defer { if identity == generation { actionBusy = false } }
        var failed = false
        do { try await scheduler.setScheduling(enabled) }
        catch { failed = true }
        guard identity == generation else { return }
        // An ambiguous write must never be retried automatically. Read the
        // actual setting even if the desktop rejected the configuration edit.
        schedulingUnconfirmed = true
        fresh = false
        await refreshUsage()
        guard identity == generation else { return }
        schedulingUnconfirmed = failed || snapshotStale || usageData?.schedulingEnabled != enabled
        if tab == .queue { await refreshQueue() }
    }
    func refreshQueue() async {
        guard let service, !selectedAccount.isEmpty else { return }
        let identity = generation, account = selectedAccount, request = UUID()
        queueRequest = request; queueLoading = true; queueError = nil
        // Another account's queue must never be actionable under the new picker.
        if queueData?.providerAccountId != account { queueData = nil }
        defer { if identity == generation && request == queueRequest { queueLoading = false } }
        do {
            let queue = try await service.queue(account: account)
            guard !Task.isCancelled, identity == generation, request == queueRequest, account == selectedAccount else { return }
            queueData = queue
        } catch {
            guard !Task.isCancelled, identity == generation, request == queueRequest else { return }
            queueError = error.localizedDescription
        }
    }
    func refreshRuns() async {
        guard let service else { return }
        let identity = generation, request = UUID()
        runsRequest = request; runsLoading = true; runsError = nil
        defer { if identity == generation && request == runsRequest { runsLoading = false } }
        do {
            let runs = try await service.runs()
            guard !Task.isCancelled, identity == generation, request == runsRequest else { return }
            runData = runs
            if tab == .runs, !foregroundSuspended, pairing != nil {
                reviewReady = reviewPrompt.observe(runs, isDemo: isDemo)
            }
        } catch {
            guard !Task.isCancelled, identity == generation, request == runsRequest else { return }
            runsError = error.localizedDescription
        }
    }
    func dispatch(_ task: QueueCandidate, account: String) async {
        guard account == selectedAccount, queueData?.providerAccountId == account,
              queueData?.canDispatch(task: task.taskId) == true, queueError == nil, !queueLoading else { return }
        _ = await dispatch(task: task.taskId)
    }
    @discardableResult
    func dispatch(task: String, announce: Bool = true) async -> String? {
        guard let service, !actionBusy, !snapshotStale, !Task.isCancelled else { return nil }
        if hostedDemoExpired {
            let message = "This demo session has ended. Start a new session from Settings."
            if announce { actionMessage = message }
            return message
        }
        let identity = generation
        actionBusy = true
        defer { if identity == generation { actionBusy = false } }
        do {
            let result = try await service.dispatch(task: task)
            guard !Task.isCancelled, identity == generation else { return nil }
            let message = [result.title, result.reason].compactMap { $0 }.joined(separator: "\n")
            if announce { actionMessage = message }
            await refreshQueue(); await refreshRuns(); await refreshTasks()
            return message
        } catch {
            guard identity == generation else { return nil }
            if announce { actionMessage = error.localizedDescription }
            return error.localizedDescription
        }
    }
    /// Pause or resume by default; `action` "refresh" asks the Mac to re-read the account now.
    func control(_ account: ProviderUsage, action: String? = nil) async {
        guard let service, account.allowsControls, !actionBusy else { return }
        if hostedDemoExpired { actionMessage = "This demo session has ended. Start a new session from Settings."; return }
        let identity = generation
        actionBusy = true
        defer { if identity == generation { actionBusy = false } }
        do {
            try await service.control(account: account.id, action: action ?? (account.paused == true ? "resume" : "pause"))
            guard !Task.isCancelled, identity == generation else { return }
            await refreshUsage()
            await refreshFiresales()
        } catch {
            guard identity == generation else { return }
            actionMessage = error.localizedDescription
        }
    }

    func refreshTasks() async {
        guard let service else { return }
        let identity = generation, request = UUID()
        tasksRequest = request; tasksLoading = true
        defer { if generation == identity && tasksRequest == request { tasksLoading = false } }
        do {
            let tasks = try await service.tasks()
            guard !Task.isCancelled, generation == identity, tasksRequest == request else { return }
            taskData = tasks; tasksError = nil
        } catch {
            guard !Task.isCancelled, generation == identity, tasksRequest == request else { return }
            tasksError = error.localizedDescription
        }
    }
    func setTaskEnabled(_ task: TaskSummary) async {
        guard let service, !actionBusy, !tasksLoading, tasksError == nil, !hostedDemoExpired else { return }
        let identity = generation
        tasksRequest = UUID(); actionBusy = true
        defer { if generation == identity { actionBusy = false } }
        do {
            try await service.setTaskEnabled(task: task.id, enabled: !task.enabled)
            guard !Task.isCancelled, generation == identity else { return }
            await refreshTasks(); await refreshQueue()
        } catch {
            guard generation == identity else { return }
            tasksError = error.localizedDescription
        }
    }
    private func refreshResets() async {
        if usageError == nil { await resetsModel?.refresh(for: usageData) }
    }
    func refreshFiresales() async {
        guard let service, !hostedSession else { return }
        let identity = generation, request = UUID()
        firesalesRequest = request; firesalesLoading = true
        defer { if generation == identity && firesalesRequest == request { firesalesLoading = false } }
        do {
            let view = try await service.firesales()
            guard !Task.isCancelled, generation == identity, firesalesRequest == request else { return }
            firesaleData = view; firesalesError = nil
        } catch {
            guard !Task.isCancelled, generation == identity, firesalesRequest == request else { return }
            firesalesError = error.localizedDescription
        }
    }
    var firesaleActionsAvailable: Bool {
        connected && !hostedSession && !hostedDemoExpired && !snapshotStale && !actionBusy && !firesalesLoading && firesalesError == nil
    }
    func startFiresale(account: String, duration: FiresaleDuration) async -> Bool {
        guard let service, firesaleActionsAvailable, firesaleData?.canStart(account: account, duration: duration) == true,
              usageData?.queueAccounts.first(where: { $0.id == account }).map({ !$0.isStale && $0.paused != true }) == true else { return false }
        let identity = generation
        firesalesRequest = UUID(); actionBusy = true
        defer { if generation == identity { actionBusy = false } }
        do {
            try await service.startFiresale(account: account, duration: duration)
            guard !Task.isCancelled, generation == identity else { return false }
            await refreshFiresales(); await refreshUsage()
            return true
        } catch {
            guard generation == identity else { return false }
            firesalesError = error.localizedDescription
            return false
        }
    }
    func stopFiresale(account: String) async {
        guard let service, firesaleActionsAvailable, usageData?.queueAccounts.contains(where: { $0.id == account }) == true,
              firesaleData?.active(account: account) != nil else { return }
        let identity = generation
        firesalesRequest = UUID(); actionBusy = true
        defer { if generation == identity { actionBusy = false } }
        do {
            try await service.stopFiresale(account: account)
            guard !Task.isCancelled, generation == identity else { return }
            await refreshFiresales(); await refreshUsage()
        } catch {
            guard generation == identity else { return }
            firesalesError = error.localizedDescription
        }
    }
    func markRunsRead(run: String? = nil) async {
        let key = run ?? ""
        guard let service, !readingRuns.contains(key), !hostedDemoExpired else { return }
        let identity = generation
        readingRuns.insert(key); markingRead = true; readError = nil
        defer { if generation == identity { readingRuns.remove(key); markingRead = !readingRuns.isEmpty } }
        do {
            try await service.markRunsRead(run: run)
            guard !Task.isCancelled, generation == identity else { return }
            await refreshRuns()
        } catch {
            guard !Task.isCancelled, generation == identity else { return }
            failedReadRun = run
            readError = "Could not mark \(run == nil ? "all runs" : "this run") as read. " + error.localizedDescription
        }
    }
    func retryMarkingRead() async {
        guard readError != nil else { return }
        await markRunsRead(run: failedReadRun)
    }
}
