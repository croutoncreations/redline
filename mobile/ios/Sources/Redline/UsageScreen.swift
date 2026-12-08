import SwiftUI
import RedlineMobileKit

struct UsageScreen: View {
    @Bindable var model: AppModel
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var filter = "All"
    @State private var showingAccounts = false
    @AppStorage("usageLayout") private var layout = UsageLayout.rings.rawValue
    private var accounts: [ProviderUsage] { model.usageData?.providers ?? [] }
    private var filtered: [ProviderUsage] { accounts.filter { filter == "All" || $0.providerName == filter } }
    private var filters: [String] {
        var names = Set(accounts.map(\.providerName))
        if model.usageData?.cursor != nil { names.insert("Grok") }
        return ["All"] + names.sorted()
    }
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Circle().fill(model.isDemo ? Palette.amber : model.snapshotStale ? Color.gray : Palette.good).frame(width: 7, height: 7)
                        Text(model.connectionLabel).font(.caption.weight(.medium)).foregroundStyle(.secondary)
                        Spacer()
                        if model.usageLoading { ProgressView().controlSize(.small) }
                    }
                    Text("Capacity at a glance").font(.title2.weight(.bold))
                }
                if model.isDemo {
                    Label("DEMO · All data and actions are simulated", systemImage: "flask")
                        .font(.caption.weight(.semibold)).foregroundStyle(Palette.amber).accessibilityIdentifier("demo-banner")
                }
                if let error = model.usageError { ErrorNotice(message: error) { Task { await model.refreshUsage() } } }
                if model.usageData == nil && model.usageError == nil {
                    ProgressView("Loading capacity…").frame(maxWidth: .infinity).padding(50)
                } else if accounts.isEmpty && model.usageData?.cursor == nil {
                    ContentUnavailableView("No accounts yet", systemImage: "chart.pie", description: Text("Add a provider account on your Mac to see its usage here."))
                } else {
                    Panel {
                        HStack(alignment: .firstTextBaseline) {
                            Text("\(accounts.count)").font(.system(.largeTitle, design: .rounded, weight: .bold))
                            Text("accounts").foregroundStyle(.secondary)
                            Spacer()
                            if model.snapshotStale { Text("Last received").font(.caption).foregroundStyle(Palette.amber) }
                            else { Text("\(accounts.filter { $0.status == "Dispatching" }.count) dispatching").font(.subheadline).foregroundStyle(Palette.good) }
                        }
                    }
                    if accounts.count > 4 {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 8) {
                                ForEach(filters, id: \.self) { name in
                                    Button(name) { filter = name }
                                        .buttonStyle(.bordered).tint(filter == name ? Palette.red : .gray)
                                        .accessibilityAddTraits(filter == name ? .isSelected : [])
                                }
                            }
                        }
                    }
                    if layout == UsageLayout.classic.rawValue {
                        ClassicUsage(model: model, accounts: filtered)
                    } else {
                    let attention = filtered.filter(\.needsAttention)
                    if !attention.isEmpty {
                        Text("NEEDS ATTENTION").font(.caption.weight(.semibold)).tracking(1.5).foregroundStyle(Palette.amber)
                        accountGrid(attention)
                    }
                    let other = filtered.filter { !$0.needsAttention }
                    if !other.isEmpty {
                        Text("ACCOUNTS").font(.caption.weight(.semibold)).tracking(1.5).foregroundStyle(.secondary)
                        accountGrid(other)
                    }
                    }
                    if let cursor = model.usageData?.cursor, filter == "All" || filter == "Grok" {
                        Text("GROK USAGE").font(.caption.weight(.semibold)).tracking(1.5).foregroundStyle(.secondary)
                        GrokUsageCards(model: model, usage: cursor, stale: model.snapshotStale, classic: layout == UsageLayout.classic.rawValue)
                    }
                    if layout != UsageLayout.classic.rawValue {
                    Label("Outer: weekly or monthly · Inner: 5-hour\nWhite notch: even pace · Hatching: pace gap", systemImage: "info.circle")
                        .font(.caption2).foregroundStyle(.secondary).padding(.bottom, 8)
                    }
                }
            }.padding(20).frame(maxWidth: 1000)
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .navigationTitle("Redline")
        .toolbar { ToolbarItem(placement: .topBarLeading) { Button("Accounts") { showingAccounts = true }.accessibilityIdentifier("manage-accounts") } }
        .sheet(isPresented: $showingAccounts) { AccountsScreen(model: model.accountsModel) }
        .refreshable { await model.refreshUsage(); await model.refreshFiresales() }
    }
    private func accountGrid(_ items: [ProviderUsage]) -> some View {
        LazyVGrid(columns: typeSize.isAccessibilitySize ? [GridItem(.flexible())] : [GridItem(.adaptive(minimum: 160), spacing: 12)], spacing: 12) {
            ForEach(items) { account in
                NavigationLink { AccountDetail(model: model, accountId: account.id) } label: {
                    AccountTile(account: account, stale: model.snapshotStale, firesales: model.firesaleData, firesalesStale: model.firesalesError != nil)
                }.buttonStyle(.plain).accessibilityIdentifier("account-\(account.id)")
            }
        }
    }
}

private struct AccountTile: View {
    let account: ProviderUsage
    let stale: Bool
    let firesales: FiresalesView?
    let firesalesStale: Bool
    private var old: Bool { stale || account.isStale }
    var body: some View {
        Panel {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top) {
                    Text(account.providerName).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                    Spacer(minLength: 2)
                    if let count = account.resetCredits?.available ?? account.bankedResets, count > 0 {
                        Label("\(count)", systemImage: "arrow.counterclockwise").font(.caption2).foregroundStyle(Palette.amber)
                    }
                }
                RingView(remaining: account.ringRemaining,
                         elapsed: account.credits?.elapsedPercent ?? account.weekly?.elapsedPercent,
                         inner: account.session?.remainingPercent, innerElapsed: account.session?.elapsedPercent, stale: old,
                         label: account.shortWindowName, isCredits: account.credits != nil)
                    .frame(maxWidth: .infinity).frame(height: 126)
                Text(account.name).font(.headline).lineLimit(2).frame(minHeight: 42, alignment: .topLeading)
                FiresaleMarker(view: firesales, account: account.id, stale: old || firesalesStale)
                Text(account.plan ?? account.providerName).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                Text(old ? "Last received" : account.status).font(.caption.weight(.medium))
                    .foregroundStyle(old ? Color.secondary : account.needsAttention ? Palette.amber : account.status == "Dispatching" ? Palette.good : .secondary)
                if let credits = account.credits { Text(credits.headline).font(.subheadline.weight(.semibold)).lineLimit(2) }
                else if let window = account.weekly {
                    let gap = PaceGap.calculate(remaining: window.remainingPercent, elapsed: window.elapsedPercent, known: !old && window.notStarted != true)
                    Text(gap.label).font(.caption).foregroundStyle(Palette.pace(gap))
                } else { Text(account.weeklyNotReported == true ? "Weekly not reported" : "Allowance unknown").font(.caption).foregroundStyle(.secondary) }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(account.name), \(account.providerName). \(old ? "Last received, out of date" : account.status). \(readout)")
        .accessibilityHint("Open account details and controls")
    }
    private var readout: String {
        if let credits = account.credits { return credits.headline }
        return [account.weekly.map { "\(account.longWindowName), \($0.remainingPercent) percent left" },
                account.session.map { "5-hour, \($0.remainingPercent) percent left" }].compactMap { $0 }.joined(separator: ". ")
    }
}

struct AccountDetail: View {
    @Bindable var model: AppModel
    let accountId: String
    private var account: ProviderUsage? { model.usageData?.providers.first { $0.id == accountId } }
    var body: some View {
        ScrollView {
            if let account {
                let old = model.snapshotStale || account.isStale
                VStack(alignment: .leading, spacing: 20) {
                    Text(account.providerName + (account.plan.map { " · \($0)" } ?? "")).font(.subheadline).foregroundStyle(.secondary)
                    if old { Label("Last received data · refresh to check current capacity", systemImage: "clock.badge.exclamationmark").font(.subheadline).foregroundStyle(Palette.amber) }
                    if let problem = account.staleReason ?? account.error, !problem.isEmpty { Text(problem).font(.subheadline).foregroundStyle(Palette.amber) }
                    FiresaleControls(model: model, account: account.id)
                    Panel {
                        RingView(remaining: account.ringRemaining,
                                 elapsed: account.credits?.elapsedPercent ?? account.weekly?.elapsedPercent,
                                 inner: account.session?.remainingPercent, innerElapsed: account.session?.elapsedPercent, stale: old, label: account.shortWindowName,
                                 isCredits: account.credits != nil).frame(height: 220).frame(maxWidth: .infinity)
                    }
                    if let credits = account.credits {
                        Panel {
                            VStack(alignment: .leading, spacing: 12) {
                                Text(credits.headline).font(.title2.weight(.bold))
                                Text(credits.detail).foregroundStyle(.secondary)
                                if let promo = credits.promoLabel { Text(promo).font(.subheadline) }
                                ForEach(Array((credits.grants ?? []).enumerated()), id: \.offset) { _, grant in
                                    VStack(alignment: .leading) {
                                        Text(grant.label).font(.subheadline.weight(.medium))
                                        Text(grant.amountLabel).font(.subheadline).foregroundStyle(.secondary)
                                        // Credit grants expire at UTC midnight. Preserve the billing date.
                                        if let date = grant.expiresAt, !date.hasPrefix("0001") { Text("Expires \(String(date.prefix(10))) UTC").font(.caption).foregroundStyle(.secondary) }
                                    }
                                }
                                if let paid = credits.paidLabel { Text("Other credit: \(paid)").font(.caption).foregroundStyle(.secondary) }
                                if let rule = credits.ruleLine { Text(rule).font(.caption).foregroundStyle(.secondary) }
                            }
                        }
                    }
                    Panel {
                        VStack(alignment: .leading, spacing: 22) {
                            Text("Usage meters").font(.headline)
                            if let window = account.weekly { windowMeter(account.longWindowName, window: window, old: old, marks: account.scheduling?.weeklyFloors?.filter { $0.armed == true }.map(\.percent) ?? []) }
                            else if account.credits == nil { Text(account.weeklyNotReported == true ? "Weekly allowance not reported for this account" : "Allowance not available").foregroundStyle(.secondary) }
                            if let window = account.session { windowMeter("5-hour", window: window, old: old, marks: account.scheduling?.reservePercent.map { [$0] } ?? []) }
                            else if account.credits == nil { Text(account.sessionUnknown == true ? "5-hour allowance could not be read" : "No 5-hour window reported").font(.subheadline).foregroundStyle(.secondary) }
                            ForEach(account.pools ?? []) { pool in
                                UsageMeter(label: pool.label, percent: pool.remainingPercent, elapsed: pool.elapsedPercent, stale: old)
                            }
                        }
                    }
                    if let scheduling = account.scheduling {
                        Panel {
                            VStack(alignment: .leading, spacing: 8) {
                                Text("Scheduling").font(.headline)
                                Text(old ? "Last decision · refresh to check" : account.status).foregroundStyle(old ? Color.secondary : Palette.good)
                                if let reason = scheduling.reason { Text(reason).font(.subheadline).foregroundStyle(.secondary) }
                                if let reserve = scheduling.reservePercent, reserve > 0 { Text("5-hour reserve: \(reserve)%").font(.caption) }
                                ForEach(Array((scheduling.weeklyFloors ?? []).enumerated()), id: \.offset) { _, floor in
                                    Text("\(floor.percent)% floor · \(floor.armed == true ? "armed" : "not yet armed")").font(.caption).foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                    if let credits = account.resetCredits {
                        Panel {
                            VStack(alignment: .leading, spacing: 10) {
                                Label("\(credits.available) banked resets", systemImage: "arrow.counterclockwise").font(.headline)
                                ForEach(Array((credits.kinds ?? []).enumerated()), id: \.offset) { _, kind in
                                    Text("\(kind.label): \(kind.available) available" + ((kind.held ?? 0) > 0 ? ", \(kind.held!) held" : "")).font(.subheadline)
                                }
                                ForEach(Array((credits.expiries ?? []).enumerated()), id: \.offset) { _, expiry in
                                    if let date = DisplayTime.date(expiry) { Text("Expires \(date.formatted(date: .abbreviated, time: .shortened))").font(.caption).foregroundStyle(.secondary) }
                                }
                                Text("Expiry is when a banked reset lapses, not when an allowance refills.").font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                    if let pending = account.pendingReset, let date = DisplayTime.date(pending.expectedBy), date > Date() {
                        Panel {
                            VStack(alignment: .leading, spacing: 8) {
                                Text("Announced reset · \(pending.kind.lowercased())").font(.headline)
                                Text("Expected by \(date.formatted()). This is a public announcement, not confirmation that this account will refill.").font(.subheadline).foregroundStyle(.secondary)
                            }
                        }
                    }
                    HStack {
                        Button("View queue") { model.selectedAccount = account.id; model.tab = .queue }.buttonStyle(.bordered)
                        Button(account.paused == true ? "Resume" : "Pause") { Task { await model.control(account) } }
                            .buttonStyle(.borderedProminent).disabled(model.actionBusy || old).accessibilityIdentifier("account-control")
                    }
                    if let source = account.sourceLabel { Text(source).font(.caption).foregroundStyle(.secondary) }
                }.padding(20).frame(maxWidth: 700)
            } else { ContentUnavailableView("Account unavailable", systemImage: "person.crop.circle.badge.questionmark", description: Text("This account is no longer reported by your Mac.")) }
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .navigationTitle(account?.name ?? "Account").navigationBarTitleDisplayMode(.inline)
        .task { await model.refreshFiresales() }
        .refreshable { await model.refreshUsage(); await model.refreshFiresales() }
    }
    private func windowMeter(_ name: String, window: AllowanceWindow, old: Bool, marks: [Int]) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            UsageMeter(label: name, percent: window.remainingPercent,
                       elapsed: window.notStarted == true ? nil : window.elapsedPercent, stale: old, marks: marks)
            if !old {
                TimelineView(.periodic(from: .now, by: 60)) { context in Text(DisplayTime.remaining(window, now: context.date)).font(.caption).foregroundStyle(.secondary) }
            }
        }
    }
}
