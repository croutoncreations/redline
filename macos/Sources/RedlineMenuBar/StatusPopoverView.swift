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
    var fixedNow: Date? = nil
    private var clock: Date { fixedNow ?? Date() }

    @FocusState private var usageFocused: Bool
    @State private var schedulingChoice: Bool?
    @State private var highlightedID: String?
    @State private var grokGroup: CursorMeter.Group?
    private var items: [TrayItem] { snapshot.map(TrayItem.items) ?? [] }

    private var snapshot: DashboardSnapshot? { model.snapshot }
    private var trayState: TrayState? { snapshot.map { TrayState(snapshot: $0) } }
    private var relayStatus: RelayStatus? { model.relayStatus }

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider()
            if let selected = snapshot?.providers.first(where: { $0.id == model.expandedAccountID && !$0.isAPICredits }) {
                accountDetails(selected)
            } else if let credit = snapshot?.providers.first(where: { $0.isAPICredits && $0.id == model.expandedCreditsAccountID }) {
                supplementalDetails(.account(credit))
            } else if let group = grokGroup, let report = snapshot?.cursorUsage,
                      report.meters(in: group).contains(where: { $0.boundedLimit != nil }) {
                supplementalDetails(.grok(report, group))
            } else {
                ScrollViewReader { proxy in
                    ScrollView {
                        VStack(alignment: .leading, spacing: 18) {
                            installationSafetySection
                            failureSection
                            providerGrid(proxy)
                            if let cursor = snapshot?.cursorUsage, !cursor.meters.contains(where: { $0.boundedLimit != nil }) {
                                CursorUsageSection(
                                    report: cursor,
                                    scheduled: snapshot?.providers.contains { $0.provider == "cursor" } ?? false, fixedNow: fixedNow
                                )
                            }
                            activitySection
                            builderUpdatesPrompt
                            if snapshot != nil { queueSection }
                            recentRunsSection
                            latestDecision
                        }
                        .padding(14)
                    }
                }
            }
            Divider()
            if let enabled = schedulingChoice, snapshot?.scheduler.enabled == !enabled {
                VStack(alignment: .leading, spacing: 6) {
                    Text(enabled ? "All eligible jobs can start immediately. This setting persists after restart." : "Stop automatic scheduling for all jobs? Active runs will continue.")
                        .font(.caption).fixedSize(horizontal: false, vertical: true)
                    HStack {
                        Button("Cancel") { schedulingChoice = nil }
                        Button(enabled ? "Enable scheduling" : "Disable scheduling") {
                            schedulingChoice = nil
                            Task { await model.setScheduling(enabled) }
                        }
                    }
                }
                .padding(.horizontal, 18)
                .padding(.top, 8)
            }
            footer
        }
        .frame(width: 420, height: 640)
        .background(.ultraThinMaterial)
        .onDisappear {
            model.closeDetails()
            schedulingChoice = nil
            grokGroup = nil
            highlightedID = nil
        }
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
            let pausedAccount = snapshot?.pausedRetryAccount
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
                if let pausedAccount {
                    Text("Scheduling is paused on \(pausedAccount.id). Resume & retry resumes it for all jobs on that account.")
                        .font(.system(size: 11))
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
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
                            await model.recoverFailedTask(failure.taskID, resuming: pausedAccount?.id)
                        }
                    } label: {
                        if model.tasksBeingControlled.contains(failure.taskID) {
                            ProgressView().controlSize(.small)
                        } else {
                            Text(pausedAccount == nil ? "Retry job" : "Resume & retry")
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
            Image(nsImage: GaugeIcon.image(activity: trayState?.activity, remainingPercent: trayState?.lowestWeeklyPercent))
                .resizable()
                .frame(width: 26, height: 26)
            VStack(alignment: .leading, spacing: 2) {
				HStack(spacing: 7) {
					Text("Redline").font(.system(size: 16, weight: .semibold))
                    if snapshot?.demo == nil {
                        Text(activityTitle).font(.system(size: 11)).lineLimit(1).foregroundStyle(.secondary)
                    }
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
        .padding(.vertical, 10)
    }

    @ViewBuilder private func providerGrid(_ proxy: ScrollViewProxy) -> some View {
        let accounts = snapshot?.providers.filter { !$0.isAPICredits } ?? []
        let entries = items
        if !entries.isEmpty {
            TimelineView(.everyMinute) { _ in
                overview(entries, now: clock, proxy: proxy)
            }
            ForEach(accounts) { account in
                if let pending = pendingResetSummary(account) {
                    VStack(alignment: .leading, spacing: 2) {
                        Label(AccountTrayRow(account: account, now: clock).title + " · " + pending.text, systemImage: "clock.arrow.circlepath").foregroundStyle(.blue)
                        HStack {
                            Text(pending.source).foregroundStyle(.secondary)
                            if let link = pending.link {
                                Button("View post") { NSWorkspace.shared.open(link) }.buttonStyle(.link)
                            }
                        }
                    }.font(.system(size: 10)).help(pending.help)
                }
            }
        }
        if entries.isEmpty {
            emptyRow("Usage data is not available yet.", symbol: "chart.bar.xaxis")
        }
    }

    private func overview(_ accounts: [TrayItem], now: Date, proxy: ScrollViewProxy) -> some View {
        let subscriptions = snapshot?.providers.filter { !$0.isAPICredits } ?? []
        let layout = UsageLayout(count: accounts.count)
        let columns = Array(repeating: GridItem(.flexible(minimum: 0), spacing: 8), count: layout == .grid ? 3 : 1)
        let outer = subscriptions.contains { $0.accountWindowLabel == "Monthly" } ? "Weekly/monthly" : "Weekly"
        return VStack(spacing: 10) {
            HStack {
                sectionLabel("USAGE REMAINING")
                Spacer()
                Group {
                    if subscriptions.isEmpty {
                        Text("Pace in percentage points")
                    } else if layout == .bars {
                        HStack(spacing: 5) {
                            Text("Resets in")
                            Text("Pace").frame(width: 32, alignment: .trailing)
                        }.padding(.trailing, 12)
                    } else {
                        Text(layout == .grid ? "\(outer) outer · 5-hour inner" : "1 account")
                    }
                }.font(.system(size: 11)).foregroundStyle(.secondary)
            }
            if accounts.count > 6 { UsageKey() }
            let index = accounts.firstIndex { $0.id == highlightedID } ?? 0
            LazyVGrid(columns: columns, spacing: 8) {
                ForEach(accounts) { account in
                    Button {
                        select(account)
                    } label: {
                        tile(account, layout: layout, now: now)
                    }
                    .buttonStyle(.plain)
                    .focusable(false)
                    .overlay {
                        if usageFocused && accounts[index].id == account.id {
                            RoundedRectangle(cornerRadius: 12).stroke(Color.accentColor, lineWidth: 2)
                        }
                    }
                    .id(account.id)
                }
            }
            .focusable()
            .focused($usageFocused)
            .focusEffectDisabledIfAvailable()
            .onMoveCommand { direction in
                let offset: Int
                switch direction {
                case .up: offset = -columns.count
                case .down: offset = columns.count
                case .left: offset = -1
                case .right: offset = 1
                default: return
                }
                let target = accounts[min(accounts.count - 1, max(0, index + offset))].id
                highlightedID = target
                proxy.scrollTo(target)
            }
            .onKeyPressIfAvailable { select(accounts[index]) }
            .background {
                if #unavailable(macOS 14.0), usageFocused {
                    Button("") { select(accounts[index]) }
                        .keyboardShortcut(.return, modifiers: []).focusable(false)
                        .frame(width: 0, height: 0).opacity(0).accessibilityHidden(true)
                }
            }
            .onAppear {
                if let highlightedID, accounts.contains(where: { $0.id == highlightedID }) {
                    proxy.scrollTo(highlightedID)
                    usageFocused = true
                }
            }
            if accounts.count <= 6 { UsageKey() }
        }
    }

    private func select(_ item: TrayItem) {
        highlightedID = item.id
        model.closeDetails()
        grokGroup = nil
        switch item {
        case .account(let account):
            if account.isAPICredits { model.expandedCreditsAccountID = account.id }
            else { model.expandedAccountID = account.id }
        case .grok(_, let group): grokGroup = group
        }
    }

    @ViewBuilder private func tile(_ item: TrayItem, layout: UsageLayout, now: Date) -> some View {
        switch item {
        case .account(let account):
            if let card = APICreditsCard(account: account, now: now) {
                SupplementalUsage(account: account, card: card, compact: layout == .grid, now: now)
            } else {
                UsageTile(account, layout: layout, now: now)
            }
        case .grok(let report, let group):
            SupplementalUsage(report: report, group: group, compact: layout == .grid, now: now)
        }
    }

    private func supplementalDetails(_ item: TrayItem) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                model.expandedCreditsAccountID = nil
                grokGroup = nil
            } label: {
                Label("All accounts", systemImage: "chevron.left")
            }.keyboardShortcut(.cancelAction)
            if let error = model.actionError { Text(error).font(.caption).foregroundStyle(.red) }
            ScrollView {
                installationSafetySection
                failureSection
                TimelineView(.everyMinute) { _ in
                    tile(item, layout: .gauges, now: clock)
                }
                switch item {
                case .account(let account):
                    APICreditsCardView(account: account, expanded: .constant(true),
                                       pausing: model.providersBeingControlled.contains(account.id),
                                       setPaused: { paused in Task { await model.setPaused(paused, providerID: account.id) } },
                                       now: fixedNow, showToggle: false)
                case .grok(let report, _):
                    CursorUsageSection(report: report, scheduled: snapshot?.providers.contains { $0.provider == "cursor" } ?? false, fixedNow: fixedNow)
                }
            }
        }.padding(14)
    }

    private func accountDetails(_ account: ProviderSummary) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Button { model.expandedAccountID = nil } label: {
                Label("All accounts", systemImage: "chevron.left")
            }.keyboardShortcut(.cancelAction)
            if let error = model.actionError {
                Text(error).font(.caption).foregroundStyle(.red)
            }
            ScrollView {
                installationSafetySection
                failureSection
                TimelineView(.everyMinute) { _ in
                    let now = clock
                    VStack(spacing: 10) {
                        UsageTile(account, layout: .gauges, now: now)
                        UsageKey()
                        AccountTrayDetailView(
                            row: AccountTrayRow(account: account, now: now),
                            pausing: model.providersBeingControlled.contains(account.id),
                            setPaused: { paused in Task { await model.setPaused(paused, providerID: account.id) } }
                        )
                    }
                }
            }
        }.padding(14)
    }

    private var activitySection: some View {
        VStack(alignment: .leading, spacing: 9) {
            sectionLabel("SYSTEM")
            if let snapshot {
                HStack(spacing: 12) {
                    Label(snapshot.scheduler.enabled ? "Scheduler on" : "Scheduler off", systemImage: "clock.arrow.circlepath")
                    if !snapshot.scheduler.enabled {
                        Button("Enable…") { schedulingChoice = true }
                            .disabled(model.changingScheduling)
                            .controlSize(.small)
                    }
                    Spacer()
                    Label("\(snapshot.health.activeRuns) running", systemImage: "bolt.fill")
                }
                .font(.system(size: 12, weight: .medium))
            }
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
                            Image(systemName: runSymbol(run))
                                .foregroundStyle(run.isUsageLimited ? .orange : run.state == "failed" ? .red : run.state == "completed" ? .green : .blue)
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
        var parts = ["\(run.providerAccountID) · \(run.stateLabel)"]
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
                .help("Choose which notifications Redline sends")
            Menu {
                if snapshot?.scheduler.enabled == true {
                    Menu("Settings") {
                        Button("Disable automatic scheduling…") { schedulingChoice = false }
                            .disabled(model.changingScheduling)
                    }
                }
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

    private func failedAuthenticationProvider(_ run: RunSummary) -> ProviderSummary? {
        guard ProviderRecovery.isAuthenticationError(run.error) else {
            return nil
        }
        return snapshot?.providers.first { $0.id == run.providerAccountID }
    }

    private func runSymbol(_ run: RunSummary) -> String {
        if run.isUsageLimited { return "pause.circle.fill" }
        return switch run.state {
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
        case .running: snapshot?.health.activeRuns == 0 ? "Checking the queue" : "Running a queued job"
        case .attention: "Redline needs attention"
        case .waiting: snapshot?.scheduler.enabled == false ? "Monitoring usage" : "Waiting for spare capacity"
        case nil: "Starting Redline"
        }
    }

    private var activityDetail: String {
        if model.startupFailure != nil { return "Fix the configuration, then relaunch Redline" }
        if model.errorMessage != nil { return "The local service could not be reached" }
        if let issue = model.installationIssue { return issue.title }
        if trayState?.activity == .attention { return "The service is online, but recent operations failed" }
        if trayState?.activity == .running {
            return snapshot?.health.activeRuns == 0 ? "Checking available capacity" : "An admitted task is currently active"
        }
        if snapshot?.scheduler.enabled == false { return "Automatic scheduling is off" }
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

    private var latestProviderDecisions: [(provider: ProviderSummary, attempt: AttemptSummary)] {
        let attempts = snapshot?.latestAttemptsByProvider ?? []
        return (snapshot?.providers ?? [])
            .sorted { providerRank($0.provider) < providerRank($1.provider) }
            .compactMap { provider in
                attempts.first { $0.providerAccountID == provider.id }.map { (provider, $0) }
            }
    }

    /// A publicly announced Codex reset still ahead. Worded as "expected":
    /// trackers report a global reset, not that this account will refill.
    /// "Announced reset by 4:00 PM (in 3h)": the deadline is when the reset is
    /// due *by*. Trackers report a global reset, not that this account refills.
    private func pendingResetSummary(_ provider: ProviderSummary) -> (text: String, source: String, link: URL?, help: String)? {
        guard let reset = provider.pendingReset, let at = provider.pendingResetDeadline(now: clock) else { return nil }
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
        let seconds = max(0, date.timeIntervalSince(clock))
        if seconds < 3600 { return "in \(max(1, Int(ceil(seconds / 60))))m" }
        if seconds < 86400 { return "in \(Int(ceil(seconds / 3600)))h" }
        return "in \(Int(ceil(seconds / 86400)))d"
    }

    private func relativeAge(_ timestamp: String?) -> String? {
        guard let date = parseTimestamp(timestamp) else { return nil }
        let seconds = max(0, -date.timeIntervalSince(clock))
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
