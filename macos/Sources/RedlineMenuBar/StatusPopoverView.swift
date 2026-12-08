import RedlineKit
import SwiftUI

struct StatusPopoverActions {
    let showDashboard: @MainActor () -> Void
    let openBrowser: @MainActor () -> Void
    let showRunLogs: @MainActor (RunSummary) -> Void
    let reconnectProvider: @MainActor (ProviderSummary) -> Void
    let checkForUpdates: @MainActor () -> Void
    let enableNotifications: @MainActor () -> Void
    let showAgentPermissionHelp: @MainActor () -> Void
    let showAppSetup: @MainActor () -> Void
    let pairDevice: @MainActor () -> Void
    let manageSubscription: @MainActor () -> Void
    let quit: @MainActor () -> Void
}

struct StatusPopoverView: View {
    @ObservedObject var model: PopoverViewModel
    let actions: StatusPopoverActions

    private var snapshot: DashboardSnapshot? { model.snapshot }
    private var trayState: TrayState? { snapshot.map { TrayState(snapshot: $0) } }
    private var relayStatus: RelayStatus? { model.relayStatus }

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    builderUpdatesPrompt
                    installationSafetySection
                    failureSection
                    followupInboxSection
                    providerGrid
                    if let cursor = snapshot?.cursorUsage {
                        CursorUsageSection(
                            report: cursor,
                            scheduled: snapshot?.providers.contains { $0.provider == "cursor" } ?? false
                        )
                    }
                    activitySection
                    queueSection
                    recentRunsSection
                    latestDecision
                }
                .padding(18)
            }
            Divider()
            footer
        }
        .frame(width: 420, height: 640)
        .background(.ultraThinMaterial)
    }

    @ViewBuilder private var installationSafetySection: some View {
        if let issue = model.installationIssue {
            VStack(alignment: .leading, spacing: 8) {
                Label(issue.title, systemImage: "exclamationmark.shield.fill")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(.orange)
                Text(issue.detail)
                    .font(.system(size: 11))
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Button(issue.actionTitle, action: actions.showAppSetup)
                    .buttonStyle(.borderedProminent)
                    .tint(.orange)
                    .font(.system(size: 10, weight: .medium))
            }
            .padding(12)
            .background(Color.orange.opacity(0.09), in: RoundedRectangle(cornerRadius: 11))
            .overlay(RoundedRectangle(cornerRadius: 11).stroke(Color.orange.opacity(0.35)))
        }
    }

    @ViewBuilder private var builderUpdatesPrompt: some View {
        if model.showsBuilderUpdatesPrompt {
            HStack(spacing: 10) {
                Image(systemName: "sparkles")
                    .foregroundStyle(.red)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Want the next useful tool?")
                        .font(.system(size: 11, weight: .semibold))
                    Link("Get occasional builder updates", destination: ProductLinks.builderUpdates)
                        .font(.system(size: 10))
                }
                Spacer()
                Button {
                    model.dismissBuilderUpdatesPrompt()
                } label: {
                    Image(systemName: "xmark")
                }
                .buttonStyle(.plain)
                .foregroundStyle(.secondary)
                .help("Dismiss")
            }
            .padding(10)
            .background(.red.opacity(0.07), in: RoundedRectangle(cornerRadius: 8))
            .overlay {
                RoundedRectangle(cornerRadius: 8).stroke(.red.opacity(0.18))
            }
        }
    }

    @ViewBuilder private var failureSection: some View {
        if let failure = snapshot?.unresolvedFailure {
            VStack(alignment: .leading, spacing: 8) {
                Label("Job failed", systemImage: "exclamationmark.triangle.fill")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(.red)
                Text(taskName(failure.taskID))
                    .font(.system(size: 13, weight: .semibold))
                Text(failureMessage(failure))
                    .font(.system(size: 11))
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 12) {
                    Button("View logs") { actions.showRunLogs(failure) }
                        .buttonStyle(.bordered)
                    if let provider = failedAuthenticationProvider(failure) {
                        Button("Reconnect \(provider.displayName)…") {
                            actions.reconnectProvider(provider)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.red)
                    }
                    Button {
                        Task {
                            await model.recoverFailedTask(
                                failure.taskID,
                                providerID: failure.providerAccountID,
                                providerPaused: failedProviderIsPaused(failure)
                            )
                        }
                    } label: {
                        if model.tasksBeingControlled.contains(failure.taskID) {
                            ProgressView().controlSize(.small)
                        } else {
                            Text(failedProviderIsPaused(failure) ? "Retry after login" : "Retry job")
                        }
                    }
                    .buttonStyle(.bordered)
                    .disabled(model.tasksBeingControlled.contains(failure.taskID))
                    if failedAuthenticationProvider(failure) == nil {
                        Button("Enable alerts…", action: actions.enableNotifications)
                            .buttonStyle(.borderless)
                    }
                }
                .font(.system(size: 10, weight: .medium))
            }
            .padding(12)
            .background(Color.red.opacity(0.09), in: RoundedRectangle(cornerRadius: 11))
            .overlay(RoundedRectangle(cornerRadius: 11).stroke(Color.red.opacity(0.35)))
        }
    }

    private var header: some View {
        HStack(spacing: 11) {
            Image(nsImage: GaugeIcon.image(
                activity: trayState?.activity,
                remainingPercent: trayState?.lowestWeeklyPercent,
                followupDot: FollowupInbox.showsGaugeDot(model.followupSummary)
            ))
                .resizable()
                .frame(width: 26, height: 26)
            VStack(alignment: .leading, spacing: 2) {
				HStack(spacing: 7) {
					Text(activityTitle).font(.system(size: 15, weight: .semibold))
					if let demo = snapshot?.demo, demo.synthetic {
						Text("DEMO · \(demo.scenario.uppercased())")
							.font(.system(size: 8, weight: .bold, design: .monospaced))
							.foregroundStyle(.red)
							.padding(.horizontal, 6).padding(.vertical, 3)
							.background(.red.opacity(0.1), in: Capsule())
							.overlay(Capsule().stroke(.red.opacity(0.35)))
							.help("Synthetic \(demo.scenario) scenario; no provider is being used")
					}
				}
                Text(activityDetail).font(.system(size: 11)).foregroundStyle(.secondary).lineLimit(1)
                if let relayStatus {
                    Text(RelayStatusLine.line(for: relayStatus))
                        .font(.system(size: 9))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            Spacer()
            if model.isRefreshing {
                ProgressView().controlSize(.small)
            } else {
                Circle().fill(activityColor).frame(width: 8, height: 8)
            }
        }
        .padding(.horizontal, 18)
        .padding(.vertical, 15)
    }

    /// Claude accounts, when there are two or more, as compact rows; every
    /// other provider (and a lone Claude account) keeps today's card.
    /// Provider cards share a row only up to this many; each needs about
    /// 180pt to keep "Pause scheduling" and its labels on one line.
    static let sideBySideLimit = 2

    private var claudeTray: AccountTray? { snapshot.flatMap { AccountTray(snapshot: $0, provider: "claude") } }

    /// Cards in the service's order, so the account most in need of a look
    /// is at the top, as on the phone and the web.
    @ViewBuilder private var providerGrid: some View {
        let cards = snapshot.map(PopoverCard.ordered) ?? []
        let byID = Dictionary((snapshot?.providers ?? []).map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        ForEach(cards) { card in
            switch card {
            case .claudeTray:
                if let tray = claudeTray, let snapshot {
                    AccountTraySection(
                        snapshot: snapshot,
                        provider: tray.provider,
                        expandedID: $model.expandedAccountID,
                        pausing: model.providersBeingControlled,
                        setPaused: { id, paused in Task { await model.setPaused(paused, providerID: id) } }
                    )
                }
            case .providers(let ids):
                let providers = ids.compactMap { byID[$0] }
                // Side by side only while each card keeps a readable width:
                // two providers fit the popover; three or more stack
                // full-width instead of squeezing until labels wrap a
                // letter per line.
                if providers.count <= Self.sideBySideLimit {
                    HStack(alignment: .top, spacing: 10) {
                        ForEach(providers) { provider in
                            providerCard(provider)
                        }
                    }
                } else {
                    VStack(spacing: 8) {
                        ForEach(providers) { provider in
                            providerCard(provider)
                        }
                    }
                }
            case .credits(let id):
                if let account = byID[id] {
                    APICreditsCardView(
                        account: account,
                        expanded: Binding(
                            get: { model.expandedCreditsAccountID == account.id },
                            set: { model.expandedCreditsAccountID = $0 ? account.id : nil }
                        ),
                        pausing: model.providersBeingControlled.contains(account.id),
                        setPaused: { paused in Task { await model.setPaused(paused, providerID: account.id) } }
                    )
                }
            }
        }
        if cards.isEmpty {
            emptyRow("Usage data is not available yet.", symbol: "chart.bar.xaxis")
        }
    }

    private func providerCard(_ provider: ProviderSummary) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 7) {
                Image(nsImage: ProviderArtwork.image(
                    for: provider.provider,
                    template: provider.provider.lowercased() != "claude",
                    size: 17
                ))
                    .resizable().frame(width: 17, height: 17)
                Text(provider.displayName).font(.system(size: 12, weight: .semibold))
                Spacer()
                Text(provider.snapshotStale ? "Unavailable" : provider.weeklyPercent.map { "\($0)%" } ?? "—")
                    .font(.system(size: 15, weight: .bold, design: .rounded))
                    .foregroundStyle(provider.snapshotStale ? .orange : .primary)
            }
            if !provider.snapshotStale, provider.snapshot?.weeklyUnavailable == true {
                // A lone account without a weekly limit: say so, never a 0% bar.
                Text("Weekly limit not reported").font(.system(size: 10)).foregroundStyle(.secondary)
            } else if provider.snapshotStale {
                Label(provider.staleSummary, systemImage: provider.signedOut ? "person.crop.circle.badge.exclamationmark" : "exclamationmark.triangle.fill")
                    .font(.system(size: 10))
                    .foregroundStyle(.orange)
                    .help(provider.error ?? "Scheduling waits for fresh usage data.")
            } else {
                ProgressView(value: Double(provider.weeklyPercent ?? 0), total: 100)
                    .tint(progressColor(provider.weeklyPercent))
            }
            HStack {
                Text(provider.snapshotStale ? "Scheduling paused" : provider.accountWindowLabel).foregroundStyle(.secondary)
                Spacer()
                if !provider.snapshotStale, let reset = resetSummary(provider) { Text(reset).foregroundStyle(.secondary) }
            }
            .font(.system(size: 10))
            if let banked = bankedResetSummary(provider) {
                Label(banked.text, systemImage: "arrow.counterclockwise.circle")
                    .font(.system(size: 10))
                    .foregroundStyle(banked.expiringSoon ? .orange : .secondary)
                    .help("One-time resets granted by the provider. Spending one refills an exhausted usage limit; redeem it from the provider's app or CLI.")
            }
            if let pending = pendingResetSummary(provider) {
                // Informational, not a warning: blue, with no exclamation mark.
                VStack(alignment: .leading, spacing: 1) {
                    Label(pending.text, systemImage: "clock.arrow.circlepath")
                        .foregroundStyle(.blue)
                    HStack(spacing: 4) {
                        Text(pending.source).foregroundStyle(.secondary)
                        if let link = pending.link {
                            Button("View post") { NSWorkspace.shared.open(link) }
                                .buttonStyle(.link)
                                .help("Open the announcement in your browser")
                        }
                    }
                }
                .font(.system(size: 10))
                .help(pending.help)
            }
            Button {
                Task { await model.setPaused(!provider.paused, providerID: provider.id) }
            } label: {
                if model.providersBeingControlled.contains(provider.id) {
                    ProgressView().controlSize(.mini)
                } else {
                    Label(provider.paused ? "Resume scheduling" : "Pause scheduling", systemImage: provider.paused ? "play.fill" : "pause.fill")
                }
            }
            .font(.system(size: 10, weight: .medium))
            .buttonStyle(HoverActionButtonStyle(tint: provider.paused ? .green : .red))
            .disabled(model.providersBeingControlled.contains(provider.id))
        }
        .padding(12)
        .frame(maxWidth: .infinity)
        .background(Color.primary.opacity(0.055), in: RoundedRectangle(cornerRadius: 11))
    }

    /// Follow-ups waiting for the owner. Opens the dashboard, where the Inbox
    /// lives; hidden until the service has answered with a summary.
    @ViewBuilder private var followupInboxSection: some View {
        if let summary = model.followupSummary, FollowupInbox.showsRow(summary) {
            VStack(alignment: .leading, spacing: 6) {
                Button(action: actions.showDashboard) {
                    HStack(spacing: 9) {
                        Image(systemName: "tray.full").foregroundStyle(summary.unread > 0 ? .red : .secondary)
                        Text(FollowupInbox.rowTitle(summary)).font(.system(size: 12, weight: .semibold))
                        Spacer()
                        Text(FollowupInbox.rowDetail(summary))
                            .font(.system(size: 10, design: .monospaced))
                            .foregroundStyle(.secondary)
                        Image(systemName: "chevron.right").font(.system(size: 9)).foregroundStyle(.secondary)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("Open the follow-ups Inbox in the dashboard")
                if FollowupInbox.offersMarkAllRead(summary) {
                    Button("Mark all follow-ups as read") {
                        Task { await model.markAllFollowupsRead() }
                    }
                    .buttonStyle(.borderless)
                    .font(.system(size: 11))
                }
            }
            .padding(10)
            .background(
                summary.unread > 0 ? Color.red.opacity(0.07) : Color.secondary.opacity(0.06),
                in: RoundedRectangle(cornerRadius: 8)
            )
            .overlay {
                RoundedRectangle(cornerRadius: 8).stroke(summary.unread > 0 ? Color.red.opacity(0.25) : Color.clear)
            }
        }
    }

    private var activitySection: some View {
        VStack(alignment: .leading, spacing: 9) {
            sectionLabel("SYSTEM")
            HStack(spacing: 12) {
                Label(snapshot?.scheduler.enabled == true ? "Scheduler on" : "Scheduler off", systemImage: "clock.arrow.circlepath")
                Spacer()
                Label("\(snapshot?.health.activeRuns ?? 0) running", systemImage: "bolt.fill")
            }
            .font(.system(size: 12, weight: .medium))
            if let failure = model.startupFailure {
                VStack(alignment: .leading, spacing: 6) {
                    Label(failure.summary, systemImage: "exclamationmark.octagon.fill")
                        .font(.system(size: 11, weight: .medium)).foregroundStyle(.red)
                    if let detail = failure.detail {
                        Text(detail)
                            .font(.system(size: 11, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Button("Show log") { NSWorkspace.shared.open(failure.logURL) }
                        .font(.system(size: 11))
                }
            } else if let error = model.errorMessage {
                Label(error, systemImage: "wifi.exclamationmark").font(.system(size: 11)).foregroundStyle(.red)
            } else if let health = snapshot?.health, health.status != "healthy" {
                let currentFailures = snapshot?.latestAttemptsByProvider.filter { $0.outcome == "error" } ?? []
                let currentFailure = !currentFailures.isEmpty
                Label(
                    currentFailure
                        ? dispatchFailureSummary(currentFailures)
                        : "\(health.dispatchErrors) earlier dispatch errors; latest checks are succeeding",
                    systemImage: currentFailure ? "exclamationmark.triangle.fill" : "clock.badge.exclamationmark"
                )
                .font(.system(size: 11))
                .foregroundStyle(currentFailure ? .red : .orange)
                .help(currentFailure ? dispatchFailureDetails(currentFailures) : "No provider's latest check is failing.")
                if let provider = authenticationFailureProvider(currentFailures) {
                    HStack(spacing: 12) {
                        Button("Reconnect \(provider.displayName)…") {
                            actions.reconnectProvider(provider)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.red)
                        Button {
                            Task { await model.refreshUsage(providerID: provider.id) }
                        } label: {
                            if model.providersBeingControlled.contains(provider.id) {
                                ProgressView().controlSize(.small)
                            } else {
                                Text("Retry now")
                            }
                        }
                        .buttonStyle(.bordered)
                        .disabled(model.providersBeingControlled.contains(provider.id))
                    }
                    .font(.system(size: 10, weight: .medium))
                }
            }
            if let error = model.actionError {
                Label(error, systemImage: "exclamationmark.circle").font(.system(size: 11)).foregroundStyle(.red)
            }
        }
    }

    @ViewBuilder private var recentRunsSection: some View {
        let allRuns = snapshot?.runs ?? []
        let runs = Array(allRuns.prefix(3))
        if !runs.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                sectionLabel(overflowLabel("RECENT RUNS", showing: runs.count, of: allRuns.count))
                ForEach(runs) { run in
                    Button {
                        actions.showRunLogs(run)
                    } label: {
                        HStack(spacing: 9) {
                            if run.isUnread {
                                Circle().fill(.blue).frame(width: 6, height: 6)
                            }
                            Image(systemName: runSymbol(run.state))
                                .foregroundStyle(run.state == "failed" ? .red : run.state == "completed" ? .green : .blue)
                                .frame(width: 14)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(taskName(run.taskID)).font(.system(size: 12, weight: .medium)).lineLimit(1)
                                if let summary = run.summary, !summary.isEmpty {
                                    Text(summary).font(.system(size: 10)).foregroundStyle(.secondary).lineLimit(1)
                                    Text(runDetail(run)).font(.system(size: 9)).foregroundStyle(.tertiary)
                                } else {
                                    Text(runDetail(run)).font(.system(size: 10)).foregroundStyle(.secondary)
                                }
                            }
                            Spacer()
                            Text("Details")
                                .font(.system(size: 10))
                                .foregroundStyle(.secondary)
                        }
                    }
                    .buttonStyle(.plain)
                    .contentShape(Rectangle())
                    .help("Open this run's activity and logs")
                }
            }
        }
    }

    private func dispatchFailureSummary(_ failures: [AttemptSummary]) -> String {
        let names = failures.map { providerName($0.providerAccountID) }
        if names.count == 1 {
            return "\(names[0]) usage check failed"
        }
        return "\(names.joined(separator: " and ")) usage checks failed"
    }

    private func dispatchFailureDetails(_ failures: [AttemptSummary]) -> String {
        failures.map {
            let detail = $0.error ?? $0.reason ?? "No error detail was reported."
            return "\(providerName($0.providerAccountID)): \(detail)"
        }.joined(separator: "\n")
    }

    private func authenticationFailureProvider(_ failures: [AttemptSummary]) -> ProviderSummary? {
        guard let failure = failures.first(where: {
            ProviderRecovery.isAuthenticationError($0.error ?? $0.reason)
        }) else {
            return nil
        }
        return snapshot?.providers.first { $0.id == failure.providerAccountID }
    }

    private func providerName(_ providerID: String) -> String {
        snapshot?.providers.first { $0.id == providerID }?.displayName ?? providerID
    }

    private func runDetail(_ run: RunSummary) -> String {
        var parts = ["\(run.providerAccountID) · \(run.state)"]
        if let age = relativeAge(run.completedAt ?? run.startedAt) {
            parts.append(age)
        }
        return parts.joined(separator: " · ")
    }

    @ViewBuilder private var queueSection: some View {
        let queued = (snapshot?.tasks ?? []).filter { $0.state == "queued" }
        VStack(alignment: .leading, spacing: 8) {
            sectionLabel(overflowLabel("NEXT IN QUEUE", showing: min(3, queued.count), of: queued.count))
            let tasks = Array(queued.prefix(3))
            if tasks.isEmpty {
                emptyRow("No queued jobs", symbol: "checkmark.circle")
            } else {
                ForEach(Array(tasks.enumerated()), id: \.element.id) { index, task in
                    HStack(spacing: 9) {
                        Text("\(index + 1).")
                            .frame(width: 16, alignment: .trailing)
                            .font(.system(size: 10, weight: .semibold, design: .monospaced))
                            .foregroundStyle(.secondary)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(task.name).font(.system(size: 12, weight: .medium)).lineLimit(1)
                            Text("\(task.providerAccountID) · \(dispatchTierLabel(task.dispatchTier))")
                                .font(.system(size: 10)).foregroundStyle(.secondary)
                        }
                        Spacer()
                    }
                    .padding(.vertical, 3)
                }
            }
        }
    }

    @ViewBuilder private var latestDecision: some View {
        let decisions = latestProviderDecisions
        if !decisions.isEmpty {
            VStack(alignment: .leading, spacing: 7) {
                sectionLabel("LATEST DECISIONS")
                ForEach(decisions, id: \.attempt.id) { item in
                    HStack(alignment: .top, spacing: 9) {
                        Image(nsImage: ProviderArtwork.image(
                            for: item.provider.provider,
                            template: item.provider.provider.lowercased() != "claude",
                            size: 13
                        ))
                        .resizable().frame(width: 13, height: 13)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("\(item.provider.displayName) · \(item.attempt.decision ?? item.attempt.outcome.uppercased())")
                                .font(.system(size: 12, weight: .semibold))
                            Text(item.attempt.reason ?? "No reason reported").font(.system(size: 10)).foregroundStyle(.secondary)
                        }
                    }
                }
            }
        }
    }

    private var footer: some View {
        HStack(spacing: 10) {
            Button("Open Redline", action: actions.showDashboard).buttonStyle(.borderedProminent).tint(.red)
            Button { Task { await model.refresh() } } label: { Image(systemName: "arrow.clockwise") }
                .buttonStyle(.bordered).disabled(model.isRefreshing)
            Spacer()
            Button("Notifications…", action: actions.enableNotifications)
                .buttonStyle(.bordered)
                .help("Enable or manage job notifications")
            Menu {
                Button("Pair a Device…", action: actions.pairDevice)
                if relayStatus?.mode == .hosted {
                    Button("Manage subscription…", action: actions.manageSubscription)
                }
                Divider()
                Button("Open in Browser", action: actions.openBrowser)
                Button("Check for Updates…", action: actions.checkForUpdates)
                Button("Agent Permissions…", action: actions.showAgentPermissionHelp)
                Button("App Setup…", action: actions.showAppSetup)
                Divider()
                Link("More tools from Crouton Creations…", destination: ProductLinks.moreTools)
                Link("Get builder updates…", destination: ProductLinks.builderUpdates)
                Divider()
                Button("Quit Redline", action: actions.quit)
            } label: { Image(systemName: "ellipsis.circle") }
            .menuStyle(.borderlessButton)
            .fixedSize()
        }
        .padding(.horizontal, 18)
        .padding(.vertical, 12)
    }

    private func taskName(_ taskID: String) -> String {
        snapshot?.tasks.first { $0.id == taskID }?.name ?? taskID
    }

    private func failureMessage(_ run: RunSummary) -> String {
        let error = run.error ?? ""
        if error != "harness exited with code 1" {
            return error.isEmpty ? "The agent stopped unexpectedly. Open the run logs for details." : error
        }
        switch snapshot?.tasks.first(where: { $0.id == run.taskID })?.harnessType {
        case "claude-code":
            return "Claude Code stopped unexpectedly. Open the logs for details. If its session expired, run `claude auth login`, then retry."
        case "codex-cli":
            return "Codex CLI stopped unexpectedly. Open the logs for details. If its session expired, run `codex login`, then retry."
        default:
            return "The agent stopped unexpectedly. Open the run logs for details."
        }
    }

    private func failedProviderIsPaused(_ run: RunSummary) -> Bool {
        snapshot?.providers.first { $0.id == run.providerAccountID }?.paused == true
    }

    private func failedAuthenticationProvider(_ run: RunSummary) -> ProviderSummary? {
        guard ProviderRecovery.isAuthenticationError(run.error) else {
            return nil
        }
        return snapshot?.providers.first { $0.id == run.providerAccountID }
    }

    private func runSymbol(_ state: String) -> String {
        switch state {
        case "completed": "checkmark.circle.fill"
        case "failed": "xmark.circle.fill"
        default: "bolt.circle.fill"
        }
    }

    private func sectionLabel(_ text: String) -> some View {
        Text(text).font(.system(size: 9, weight: .bold, design: .monospaced)).tracking(1.2).foregroundStyle(.secondary)
    }

    private func emptyRow(_ text: String, symbol: String) -> some View {
        Label(text, systemImage: symbol).font(.system(size: 11)).foregroundStyle(.secondary)
    }

    private var activityTitle: String {
        if model.startupFailure != nil { return "Redline could not start" }
        guard model.errorMessage == nil else { return "Redline is offline" }
        if model.installationIssue != nil { return "Redline setup needs attention" }
        return switch trayState?.activity {
        case .running: "Running a queued job"
        case .attention: "Redline needs attention"
        case .waiting: "Waiting for spare capacity"
        case nil: "Starting Redline"
        }
    }

    private var activityDetail: String {
        if model.startupFailure != nil { return "Fix the configuration, then relaunch Redline" }
        if model.errorMessage != nil { return "The local service could not be reached" }
        if let issue = model.installationIssue { return issue.title }
        if trayState?.activity == .attention { return "The service is online, but recent operations failed" }
        if trayState?.activity == .running { return "An admitted task is currently active" }
        return "Monitoring usage and the dispatch queue"
    }

    private var activityColor: Color {
        guard model.errorMessage == nil, model.startupFailure == nil else { return .red }
        if model.installationIssue != nil { return .orange }
        return switch trayState?.activity {
        case .running: .blue
        case .attention: .orange
        case .waiting: .green
        case nil: .secondary
        }
    }

    private func progressColor(_ percent: Int?) -> Color {
        guard let percent else { return .secondary }
        if percent <= 20 { return .red }
        if percent <= 40 { return .orange }
        return .green
    }

    private var latestProviderDecisions: [(provider: ProviderSummary, attempt: AttemptSummary)] {
        let attempts = snapshot?.latestAttemptsByProvider ?? []
        return (snapshot?.providers ?? [])
            .sorted { providerRank($0.provider) < providerRank($1.provider) }
            .compactMap { provider in
                attempts.first { $0.providerAccountID == provider.id }.map { (provider, $0) }
            }
    }

    private func resetSummary(_ provider: ProviderSummary) -> String? {
        if let unstarted = provider.shortWindowSummary { return unstarted }
        if let short = provider.shortPercent {
            let reset = relativeReset(provider.snapshot?.short?.resetsAt).map { " · \($0)" } ?? ""
            return "5h \(short)%\(reset)"
        }
        return relativeReset(provider.snapshot?.weekly?.resetsAt).map { "Resets \($0)" }
    }

    /// Only shown when at least one reset is banked; zero is not worth the
    /// space in a popover, and "not reported" must never look like zero.
    private func bankedResetSummary(_ provider: ProviderSummary) -> (text: String, expiringSoon: Bool)? {
        guard let snapshot = provider.snapshot, let count = snapshot.bankedResets, count > 0 else { return nil }
        var noun = count == 1 ? "banked reset" : "banked resets"
        let kinds = snapshot.bankedResetKinds()
        if kinds.count > 1 || kinds.first.map({ !$0.kind.isEmpty }) == true {
            let labels = ["full": "full", "session": "5-hour", "weekly": "weekly", "fable": "Fable", "opus": "Opus", "sonnet": "Sonnet"]
            noun += " (" + kinds.map { "\($0.count) \(labels[$0.kind] ?? "other")" }.joined(separator: ", ") + ")"
        }
        // A stored expiry can lapse while the snapshot sits unrefreshed.
        guard let expires = parseTimestamp(provider.snapshot?.bankedResetsExpireAt),
              expires.timeIntervalSinceNow > 0 else {
            return ("\(count) \(noun)", false)
        }
        let formatter = DateFormatter()
        formatter.setLocalizedDateFormatFromTemplate("MMMd")
        let soon = expires.timeIntervalSinceNow < 3 * 86400
        return ("\(count) \(noun) · expires \(formatter.string(from: expires))", soon)
    }

    /// A publicly announced Codex reset still ahead. Worded as "expected":
    /// trackers report a global reset, not that this account will refill.
    /// "Announced reset by 4:00 PM (in 3h)": the deadline is when the reset is
    /// due *by*. Trackers report a global reset, not that this account refills.
    private func pendingResetSummary(_ provider: ProviderSummary) -> (text: String, source: String, link: URL?, help: String)? {
        guard let reset = provider.pendingReset, let at = provider.pendingResetDeadline() else { return nil }
        let formatter = DateFormatter()
        formatter.setLocalizedDateFormatFromTemplate("jmm")
        var text = "Announced reset by \(formatter.string(from: at)) (\(relativeReset(reset.expectedBy) ?? "soon"))"
        if reset.firesale { text += " · firesale running" }
        let who = reset.source.map { "@\($0)" } ?? "a public post"
        // Tracker data is untrusted: only an https link is offered.
        let link = reset.url.flatMap(URL.init(string:)).flatMap { $0.scheme?.lowercased() == "https" ? $0 : nil }
        return (text, "Announced by \(who) · not confirmed for this account", link,
                "\(reset.kind == "SCHEDULED" ? "Scheduled" : "Promised") to land by this time. Usage numbers stay the authority.")
    }

    private func relativeReset(_ timestamp: String?) -> String? {
        guard let date = parseTimestamp(timestamp) else { return nil }
        let seconds = max(0, date.timeIntervalSinceNow)
        if seconds < 3600 { return "in \(max(1, Int(ceil(seconds / 60))))m" }
        if seconds < 86400 { return "in \(Int(ceil(seconds / 3600)))h" }
        return "in \(Int(ceil(seconds / 86400)))d"
    }

    private func relativeAge(_ timestamp: String?) -> String? {
        guard let date = parseTimestamp(timestamp) else { return nil }
        let seconds = max(0, -date.timeIntervalSinceNow)
        if seconds < 60 { return "just now" }
        if seconds < 3600 { return "\(Int(seconds / 60))m ago" }
        if seconds < 86400 { return "\(Int(seconds / 3600))h ago" }
        return "\(Int(seconds / 86400))d ago"
    }

    private func parseTimestamp(_ timestamp: String?) -> Date? {
        guard let timestamp else { return nil }
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let plain = ISO8601DateFormatter()
        return fractional.date(from: timestamp) ?? plain.date(from: timestamp)
    }

    private func overflowLabel(_ label: String, showing: Int, of total: Int) -> String {
        total > showing ? "\(label) · \(showing) OF \(total)" : label
    }

    private func providerRank(_ provider: String) -> Int {
        switch provider.lowercased() {
        case "codex": 0
        case "claude": 1
        default: 2
        }
    }
}

func dispatchTierLabel(_ tier: String) -> String {
    switch tier {
    case "behind":
        return "standard surplus"
    case "well_behind":
        return "high surplus"
    case "expiring":
        return "near expiry"
    default:
        return tier.replacingOccurrences(of: "_", with: " ")
    }
}

private struct HoverActionButtonStyle: ButtonStyle {
    let tint: Color

    func makeBody(configuration: Configuration) -> some View {
        HoverActionButton(configuration: configuration, tint: tint)
    }

    private struct HoverActionButton: View {
        let configuration: ButtonStyleConfiguration
        let tint: Color
        @Environment(\.isEnabled) private var isEnabled
        @State private var isHovering = false

        var body: some View {
            configuration.label
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 8)
                .padding(.vertical, 6)
                .foregroundStyle(isHovering ? tint : .secondary)
                .background(
                    tint.opacity(configuration.isPressed ? 0.2 : isHovering ? 0.11 : 0),
                    in: RoundedRectangle(cornerRadius: 6)
                )
                .overlay {
                    RoundedRectangle(cornerRadius: 6)
                        .stroke(tint.opacity(isHovering ? 0.45 : 0), lineWidth: 1)
                }
                .contentShape(Rectangle())
                .opacity(isEnabled ? 1 : 0.55)
                .animation(.easeOut(duration: 0.12), value: isHovering)
                .onHover { isHovering = $0 }
        }
    }
}
