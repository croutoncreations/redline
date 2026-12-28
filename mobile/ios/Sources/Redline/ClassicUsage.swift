import SwiftUI
import RedlineMobileKit

enum UsageLayout: String, CaseIterable { case rings, classic }

struct ClassicUsage: View {
    @Bindable var model: AppModel
    let accounts: [ProviderUsage]
    private var providers: [String] { accounts.reduce(into: []) { if !$0.contains($1.provider) { $0.append($1.provider) } } }
    var body: some View {
        VStack(alignment: .leading, spacing: 24) {
            ForEach(providers, id: \.self) { provider in
                ClassicAccountGroup(model: model, accounts: accounts.filter { $0.provider == provider })
            }
        }
    }
}

private struct ClassicAccountGroup: View {
    @Bindable var model: AppModel
    let accounts: [ProviderUsage]
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var selected = ""
    private var ids: [String] { accounts.map(\.id) }
    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(accounts.first?.providerName ?? "Accounts").font(.title3.weight(.semibold))
                Spacer()
                if accounts.count > 1 && !typeSize.isAccessibilitySize {
                    Text("\((ids.firstIndex(of: selected) ?? 0) + 1) of \(accounts.count)").font(.caption).foregroundStyle(.secondary)
                    Button("Next account", systemImage: "chevron.right") {
                        selected = ids[((ids.firstIndex(of: selected) ?? 0) + 1) % ids.count]
                    }.labelStyle(.iconOnly).accessibilityIdentifier("classic-next-\(accounts.first?.provider ?? "")")
                }
            }
            if accounts.count == 1 || typeSize.isAccessibilitySize {
                ForEach(accounts) { ClassicAccountCard(model: model, account: $0) }
            } else {
                TabView(selection: $selected) {
                    ForEach(accounts) { account in ClassicAccountCard(model: model, account: account).padding(.bottom, 28).tag(account.id) }
                }.tabViewStyle(.page(indexDisplayMode: .always)).frame(height: 500)
            }
        }
        .onAppear { if !ids.contains(selected) { selected = ids.first ?? "" } }
        .onChange(of: ids) { _, ids in if !ids.contains(selected) { selected = ids.first ?? "" } }
    }
}

private struct ClassicAccountCard: View {
    @Bindable var model: AppModel
    let account: ProviderUsage
    private var old: Bool { model.snapshotStale || account.displayOutOfDate(at: Date()) || account.credits?.stale == true }
    var body: some View {
        Panel {
            VStack(alignment: .leading, spacing: 14) {
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(account.name).font(.headline)
                        if let plan = account.plan { Text(plan).font(.caption).foregroundStyle(.secondary) }
                    }
                    Spacer()
                    Text(old ? "Last received" : tileStatus(account, stale: model.snapshotStale).label).font(.caption.weight(.medium)).foregroundStyle(old || !account.allowsControls ? Color.secondary : account.needsAttention ? Palette.amber : Palette.good)
                }
                if account.allowsControls, let error = account.error ?? account.staleReason, !error.isEmpty { Text(error).font(.caption).foregroundStyle(Palette.amber).lineLimit(2) }
                FiresaleMarker(view: model.firesaleData, account: account.id, stale: old || model.firesalesError != nil)
                if let credits = account.credits {
                    Text(credits.headline).font(.title2.weight(.semibold))
                    Text(credits.detail).font(.caption).foregroundStyle(.secondary)
                } else {
                    if let weekly = account.weekly {
                        meter(account.longWindowName, window: weekly, marks: account.scheduling?.weeklyFloors?.filter { $0.armed == true }.map(\.percent) ?? [])
                    } else { Text(account.weeklyNotReported == true ? "Weekly allowance not reported" : "Allowance unknown").font(.caption).foregroundStyle(.secondary) }
                    if let session = account.session {
                        meter("5-hour", window: session, marks: account.scheduling?.reservePercent.map { [$0] } ?? [])
                    } else { Text(account.sessionUnknown == true ? "5-hour allowance could not be read" : "No 5-hour window reported").font(.caption).foregroundStyle(.secondary) }
                }
                if account.allowsControls, let resets = account.resetCredits?.available ?? account.bankedResets, resets > 0 { Label("\(resets) banked resets", systemImage: "arrow.counterclockwise").font(.caption).foregroundStyle(Palette.amber) }
                HStack {
                    NavigationLink("Details") { AccountDetail(model: model, accountId: account.id) }.accessibilityIdentifier("account-\(account.id)")
                    if account.allowsControls {
                        Button("View queue") { model.selectedAccount = account.id; model.tab = .queue }.accessibilityIdentifier("classic-queue-\(account.id)")
                    }
                }.buttonStyle(.bordered)
            }.frame(maxWidth: .infinity, alignment: .leading)
        }
    }
    private func meter(_ name: String, window: AllowanceWindow, marks: [Int]) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            UsageMeter(label: name, percent: window.remainingPercent, elapsed: window.notStarted == true ? nil : window.elapsedPercent, stale: old, marks: marks)
            if !old {
                TimelineView(.periodic(from: .now, by: 60)) { context in Text(DisplayTime.remaining(window, now: context.date)).font(.caption).foregroundStyle(.secondary) }
            }
        }
    }
}
