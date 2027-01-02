import SwiftUI
import RedlineMobileKit

struct UsageScreen: View {
    @Bindable var model: AppModel
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var filter = "all"
    @State private var showingAccounts = false
    @AppStorage("usageLayout") private var layout = UsageLayout.rings.rawValue
    private var accounts: [ProviderUsage] { model.usageData?.providers ?? [] }
    private var showFilters: Bool { showProviderFilters(accounts) }
    // A saved filter for a provider no longer in the fleet would show nothing.
    private var activeFilter: String { showFilters && accounts.contains { providerFilterKey($0) == filter } ? filter : "all" }
    private var shown: [ProviderUsage] { activeFilter == "all" ? accounts : accounts.filter { providerFilterKey($0) == activeFilter } }
    private var classic: Bool { layout == UsageLayout.classic.rawValue }
    var body: some View {
        ScrollView {
            // Countdowns tick each minute. The classic layout keeps its own clocks: re-rendering its
            // paging TabView from a timeline kept the app from ever going idle.
            if classic {
                stack(now: Date())
            } else {
                TimelineView(.periodic(from: .now, by: 60)) { context in stack(now: context.date) }
            }
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .navigationTitle("Capacity").navigationBarTitleDisplayMode(.inline)
        .toolbar { ToolbarItem(placement: .topBarLeading) { Button("Accounts") { showingAccounts = true }.accessibilityIdentifier("manage-accounts") } }
        .sheet(isPresented: $showingAccounts) { AccountsScreen(model: model.accountsModel) }
        // A sheet already up would keep an alert from opening Resets.
        .onChange(of: model.resetsRequest) { _, request in if request != nil { showingAccounts = false } }
        .refreshable { await model.refreshUsage(); await model.refreshFiresales(); await model.resetsModel?.refresh() }
    }
    private func stack(now: Date) -> some View {
        VStack(alignment: .leading, spacing: 10) { content(now: now) }
            .padding(.horizontal, 12).padding(.vertical, 8).frame(maxWidth: 1000)
    }
    @ViewBuilder private func content(now: Date) -> some View {
        let old = model.snapshotStale
        let header = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4)) : AnyLayout(HStackLayout(spacing: 6))
        header {
            HStack(spacing: 6) {
                Circle().fill(model.isDemo ? Palette.amber : old ? Color.gray : Palette.good).frame(width: 7, height: 7)
                Text(model.connectionLabel).scaledFont(12, .medium).foregroundStyle(Palette.textMuted)
                if model.usageLoading { ProgressView().controlSize(.small) }
            }
            Spacer(minLength: 0)
            if model.isDemo {
                Label("DEMO · simulated", systemImage: "flask").scaledFont(11, .semibold).foregroundStyle(Palette.amber)
                    .accessibilityLabel("Demo. All data and actions are simulated").accessibilityIdentifier("demo-banner")
            }
        }
        ResetsEntry(model: model, now: now)
        SchedulingBanner(model: model)
        if let error = model.usageError { ErrorNotice(message: error) { Task { await model.refreshUsage() } } }
        if model.usageData == nil {
            if model.usageError == nil {
                ProgressView("Loading capacity…").frame(maxWidth: .infinity).padding(50)
            }
        } else if accounts.isEmpty && model.usageData?.cursor == nil {
            ContentUnavailableView("No accounts yet", systemImage: "chart.pie", description: Text("Add a supported account on your Mac. For Claude, configure the Redline status line helper and use Claude Code to send a fresh reading."))
        } else {
            if !accounts.isEmpty { SummaryStrip(summary: capacitySummary(accounts, stale: old, now: now)) }
            if showFilters { filterChips }
            if classic {
                ClassicUsage(model: model, accounts: shown)
            } else {
                let columns = tileColumns(count: shown.count, fontScale: typeSize.fontScale)
                let (attention, rest) = capacitySections(shown)
                let sectioned = !attention.isEmpty && !rest.isEmpty && shown.count > 2
                if sectioned { SectionHeader(title: "Needs attention", count: attention.count, trailing: "session broken") }
                tileRows(sectioned ? attention : attention + rest, columns: columns, now: now)
                if sectioned {
                    SectionHeader(title: "Accounts", count: rest.count, trailing: nil)
                    tileRows(rest, columns: columns, now: now)
                }
            }
            if let cursor = model.usageData?.cursor, activeFilter == "all" || activeFilter == "cursor" {
                let tiles = cursorTiles(cursor)
                if classic || tiles.isEmpty {
                    Eyebrow("Grok usage").padding(.top, 6)
                    GrokUsageCards(model: model, usage: cursor, stale: old)
                } else {
                    CursorTilesRow(model: model, cursor: cursor, tiles: tiles, stale: old, stacked: typeSize.fontScale >= 1.3, now: now)
                }
            }
            if !classic && !accounts.isEmpty { RingLegend() }
        }
    }
    private var filterChips: some View {
        let keys = accounts.map(providerFilterKey).reduce(into: [String]()) { if !$0.contains($1) { $0.append($1) } }
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                chip("All", key: "all", count: accounts.count)
                ForEach(keys, id: \.self) { key in chip(providerFilterLabel(key), key: key, count: accounts.filter { providerFilterKey($0) == key }.count) }
            }
        }
    }
    private func chip(_ label: String, key: String, count: Int) -> some View {
        let selected = activeFilter == key
        return Button { filter = key } label: {
            HStack(spacing: 6) {
                Text(label).scaledFont(13, selected ? .semibold : .regular).foregroundStyle(Palette.textPrimary)
                Text("\(count)").scaledFont(12).foregroundStyle(selected ? Palette.red : Palette.textMuted)
            }
            .padding(.horizontal, 12).frame(minHeight: 44)
            .background(selected ? Palette.accentSoft : .clear, in: Capsule())
            .overlay(Capsule().stroke(selected ? Palette.red : Palette.line, lineWidth: 1))
        }
        .buttonStyle(.plain).accessibilityLabel("\(label), \(count) accounts")
        .accessibilityAddTraits(selected ? .isSelected : []).accessibilityIdentifier("filter-\(key)")
    }
    /// A lone account fills the width, and so does a lone last tile in a two-column grid
    /// rather than leaving a hole beside it. Three across keeps the grid: the hole is small.
    @ViewBuilder private func tileRows(_ items: [ProviderUsage], columns: Int, now: Date) -> some View {
        let rows = stride(from: 0, to: items.count, by: columns).map { Array(items[$0..<min($0 + columns, items.count)]) }
        ForEach(rows, id: \.first!.id) { row in
            if columns == 1 || (columns == 2 && row.count == 1) {
                link(row[0]) { WideTile(account: row[0], old: model.snapshotStale, now: now) }
            } else {
                HStack(alignment: .top, spacing: 8) {
                    ForEach(row) { account in
                        link(account) {
                            GridTile(account: account, old: model.snapshotStale, compact: columns >= 3, now: now,
                                     firesales: model.firesaleData, firesalesStale: model.firesalesError != nil)
                        }
                    }
                    ForEach(row.count..<columns, id: \.self) { _ in Color.clear.frame(maxWidth: .infinity) }
                }.fixedSize(horizontal: false, vertical: true)
            }
        }
    }
    private func link(_ account: ProviderUsage, @ViewBuilder label: () -> some View) -> some View {
        NavigationLink { AccountDetail(model: model, accountId: account.id) } label: { label() }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(tileSentence(account, stale: model.snapshotStale))
            .accessibilityHint("Open account details and controls")
            .accessibilityAddTraits(.isButton)
            .accessibilityIdentifier("account-\(account.id)")
    }
}

private struct SummaryStrip: View {
    let summary: CapacitySummary
    @Environment(\.dynamicTypeSize) private var typeSize
    var body: some View {
        let stacked = typeSize.isAccessibilitySize
        let layout = stacked ? AnyLayout(VStackLayout(spacing: 0)) : AnyLayout(HStackLayout(spacing: 0))
        layout {
            VStack(alignment: .leading, spacing: 4) {
                Eyebrow("Eligible")
                HStack(alignment: .lastTextBaseline, spacing: 0) {
                    Text("\(summary.dispatching)").scaledFont(26, .bold).foregroundStyle(Palette.textPrimary)
                    Text(" of \(summary.total)").scaledFont(14).foregroundStyle(Palette.textMuted)
                }
                Text(summary.heldLine).scaledFont(12).foregroundStyle(Palette.textMuted)
            }.padding(14).frame(maxWidth: .infinity, alignment: .leading)
            Rectangle().fill(Palette.line).frame(width: stacked ? nil : 1, height: stacked ? 1 : nil)
            VStack(alignment: .leading, spacing: 4) {
                Eyebrow("Lowest eligible balance")
                if let lowest = summary.lowest {
                    HStack(alignment: .lastTextBaseline, spacing: 0) {
                        Text("\(lowest.remainingPercent)%").scaledFont(26, .bold).foregroundStyle(Palette.allowance(lowest.remainingPercent))
                        Text(" \(lowest.window) left").scaledFont(13).foregroundStyle(Palette.textMuted)
                    }
                    Text(lowest.accountName + (lowest.resetsInSeconds > 0 ? " · resets in \(formatCountdown(lowest.resetsInSeconds))" : ""))
                        .scaledFont(12).foregroundStyle(Palette.textMuted).lineLimit(2)
                } else {
                    Text("—").scaledFont(26, .bold).foregroundStyle(Palette.textMuted)
                    Text(summary.dispatching == 0 ? "No eligible accounts" : "No usage meter to compare").scaledFont(12).foregroundStyle(Palette.textMuted)
                }
            }.padding(14).frame(maxWidth: .infinity, alignment: .leading)
        }
        .fixedSize(horizontal: false, vertical: true)
        .background(Palette.panel, in: RoundedRectangle(cornerRadius: 16))
        .overlay(RoundedRectangle(cornerRadius: 16).stroke(Palette.line, lineWidth: 1))
        .accessibilityElement(children: .combine)
    }
}

private struct SectionHeader: View {
    let title: String
    let count: Int
    let trailing: String?
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 0) {
            Text(title).scaledFont(14, .semibold).foregroundStyle(Palette.textPrimary)
            Text("  \(count)").scaledFont(13).foregroundStyle(Palette.textMuted)
            Spacer()
            if let trailing { Text(trailing).scaledFont(12).foregroundStyle(Palette.textMuted) }
        }
        .padding(.top, 4).padding(.horizontal, 2)
        .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
    }
}

/// A tile in a 2- or 3-column grid.
private struct GridTile: View {
    let account: ProviderUsage
    let old: Bool
    let compact: Bool
    let now: Date
    let firesales: FiresalesView?
    let firesalesStale: Bool
    private var outOfDate: Bool { old || account.displayOutOfDate(at: now) }
    var body: some View {
        let weekly = ringWindow(account.weekly, outOfDate: outOfDate, now: now), session = ringWindow(account.session, outOfDate: outOfDate, now: now)
        TileFrame(border: tileBorder(account, old: old), dashed: outOfDate || account.accountStatus == "signed_out") {
            VStack(alignment: compact ? .center : .leading, spacing: 0) {
                TileHeader(account: account, old: old, now: now)
                AccountRing(account: account, weekly: weekly, session: session, old: outOfDate, size: compact ? 84 : 112)
                    .frame(maxWidth: .infinity).padding(.vertical, 8)
                Text(account.name).scaledFont(compact ? 13 : 15, .semibold).foregroundStyle(Palette.textPrimary).lineLimit(2)
                    .multilineTextAlignment(compact ? .center : .leading).frame(maxWidth: .infinity, alignment: compact ? .center : .leading)
                Text([ringProviderName(account.provider), account.plan ?? ""].filter { !$0.isEmpty }.joined(separator: " · "))
                    .scaledFont(11).foregroundStyle(Palette.textMuted).lineLimit(1).frame(maxWidth: .infinity, alignment: compact ? .center : .leading)
                FiresaleMarker(view: firesales, account: account.id, stale: outOfDate || firesalesStale).padding(.top, 4)
                Spacer(minLength: 8)
                TileFooter(account: account, weekly: weekly, session: session, old: outOfDate, compact: compact, now: now)
            }.padding(compact ? 9 : 12)
        }
    }
}

private struct TileFooter: View {
    let account: ProviderUsage
    let weekly: RingWindow?
    let session: RingWindow?
    let old: Bool
    let compact: Bool
    let now: Date
    var body: some View {
        let size: CGFloat = compact ? 11 : 12
        VStack(alignment: .leading, spacing: 1) {
            if let credits = account.credits {
                // The ring says the balance; the footer says how long it has. No ↻: a grant expiring is not a window resetting.
                let window = creditsWindow(credits, outOfDate: old)
                let seconds = secondsUntil(credits.expiresAt, fallback: credits.expiresInSeconds, now: now)
                HStack(spacing: 0) {
                    Text("Exp").scaledFont(size, .semibold).frame(width: 30, alignment: .leading)
                    Text(seconds > 0 ? formatCountdown(seconds) : credits.detail).scaledFont(size).lineLimit(1)
                    Spacer(minLength: 4)
                    if let window, !window.outOfDate { Text(window.gap.short).scaledFont(size, .semibold, design: .monospaced).foregroundStyle(Palette.gap(window.gap)) }
                }
                let promo = credits.signedOut == true || credits.noPromo == true ? credits.detail : (credits.promoLabel ?? "").replacingOccurrences(of: " left", with: "")
                Text(promo).scaledFont(10).lineLimit(1)
            } else {
                line(account.shortWindowName, weekly, missing: account.weeklyNotReported == true ? "not reported" : weekly == nil ? "no data" : nil, size: size)
                line("5h", session, missing: session == nil && account.sessionUnknown == true ? "unreadable"
                     // A broken or stale account's missing 5-hour window is unknown, not absent.
                     : session == nil && (old || account.needsAttention) ? "unknown"
                     : session == nil ? "no limit" : session!.notStarted ? "not started" : nil, size: size)
            }
        }.foregroundStyle(Palette.textMuted)
    }
    private func line(_ label: String, _ window: RingWindow?, missing: String?, size: CGFloat) -> some View {
        HStack(spacing: 0) {
            Text(label).scaledFont(size, .semibold).frame(width: 24, alignment: .leading)
            Group {
                if let missing { Text(missing) }
                else if let window { Text(window.outOfDate ? "last known" : window.resetsInSeconds > 0 ? "↻ \(formatCountdown(window.resetsInSeconds))" : "") }
            }.scaledFont(size).lineLimit(1).minimumScaleFactor(compact ? 0.75 : 1)
            Spacer(minLength: 4)
            if let window, missing == nil, !window.outOfDate {
                Text(window.gap.short).scaledFont(size, .semibold, design: .monospaced).foregroundStyle(Palette.gap(window.gap))
            }
        }
    }
}

/// One account full width: ring on the left, each window spelled out on the right.
private struct WideTile: View {
    let account: ProviderUsage
    let old: Bool
    let now: Date
    @Environment(\.dynamicTypeSize) private var typeSize
    private var outOfDate: Bool { old || account.displayOutOfDate(at: now) }
    var body: some View {
        let weekly = ringWindow(account.weekly, outOfDate: outOfDate, now: now), session = ringWindow(account.session, outOfDate: outOfDate, now: now)
        TileFrame(border: tileBorder(account, old: old), dashed: outOfDate || account.accountStatus == "signed_out") {
            VStack(alignment: .leading, spacing: 0) {
                TileHeader(account: account, old: old, now: now)
                Text(account.name).scaledFont(18, .semibold).foregroundStyle(Palette.textPrimary).padding(.top, 6)
                Text([ringProviderName(account.provider), account.plan ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")).scaledFont(12).foregroundStyle(Palette.textMuted)
                let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 12)) : AnyLayout(HStackLayout(spacing: 16))
                layout {
                    AccountRing(account: account, weekly: weekly, session: session, old: outOfDate, size: 128)
                    VStack(alignment: .leading, spacing: 10) {
                        if let credits = account.credits {
                            Text(credits.headline).scaledFont(15, .semibold).foregroundStyle(Palette.textPrimary)
                            Text(creditsExpiryLine(credits, now: now)).scaledFont(12).foregroundStyle(Palette.textMuted)
                        } else {
                            WideReadout(label: account.windowName, window: weekly, missing: account.weeklyNotReported == true ? "not reported" : nil, outer: true)
                            WideReadout(label: "5-hour", window: session, missing: session != nil ? nil : account.sessionUnknown == true ? "unreadable"
                                        : outOfDate || account.needsAttention ? "unknown" : "no limit", outer: false)
                        }
                    }.frame(maxWidth: .infinity, alignment: .leading)
                }.padding(.top, 12)
                // A decision with no reason would end in a dangling " ·".
                if account.allowsControls, !outOfDate, let scheduling = account.scheduling {
                    let line = ringSchedulingLine(account, scheduling).replacingOccurrences(of: " · $", with: "", options: .regularExpression)
                    if !line.isEmpty {
                        Rectangle().fill(Palette.line).frame(height: 1).padding(.top, 12)
                        Text(line).scaledFont(12).foregroundStyle(Palette.textMuted).padding(.top, 10)
                    }
                }
            }.padding(14)
        }
    }
}

private struct WideReadout: View {
    let label: String
    let window: RingWindow?
    let missing: String?
    let outer: Bool
    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            HStack(spacing: 6) {
                WindowGlyph(outer: outer)
                Text(label).scaledFont(14).foregroundStyle(Palette.textPrimary).lineLimit(1)
                Spacer(minLength: 6)
                if let missing { Text(missing).scaledFont(13).foregroundStyle(Palette.textMuted) }
                else if let window {
                    Text((window.outOfDate ? "was " : "") + "\(window.remainingPercent)% left").scaledFont(15, .semibold)
                        .foregroundStyle(window.outOfDate ? Palette.textMuted : Palette.allowance(window.remainingPercent))
                }
            }
            if let window, missing == nil {
                Text(window.outOfDate ? "last known" : window.notStarted ? "starts on first use" : window.resetsInSeconds > 0 ? "↻ \(formatCountdown(window.resetsInSeconds))" : "")
                    .scaledFont(12).foregroundStyle(Palette.textMuted).padding(.leading, 20)
                if window.gap != .unknown {
                    Text(window.gap.words.components(separatedBy: " · ")[0]).scaledFont(12).foregroundStyle(Palette.gap(window.gap)).padding(.leading, 20)
                }
            }
        }
    }
}

// MARK: Grok

private struct CursorTilesRow: View {
    @Bindable var model: AppModel
    let cursor: CursorUsage
    let tiles: [CursorTile]
    let stale: Bool
    let stacked: Bool
    let now: Date
    var body: some View {
        if stacked {
            ForEach(tiles, id: \.key) { tile($0) }
        } else {
            HStack(alignment: .top, spacing: 8) {
                ForEach(tiles, id: \.key) { tile($0) }
                if tiles.count == 1 { Color.clear.frame(maxWidth: .infinity) }
            }.fixedSize(horizontal: false, vertical: true)
        }
    }
    private func tile(_ tile: CursorTile) -> some View {
        let old = stale || cursor.stale == true
        let meters = tile.group.meters.filter(\.hasLimit)
        let windows = meters.compactMap { cursorWindow($0, stale: old, now: now) }
        return NavigationLink { CursorDetail(model: model, initialGroupKey: tile.key) } label: {
            CursorRingTile(cursor: cursor, tile: tile, meters: meters, windows: windows, old: old)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Grok, \(tile.title). \(old ? "Last received, out of date" : cursor.state). " + zip(meters, windows).map { windowSentence($0.label, $1) }.joined(separator: ". "))
        .accessibilityHint("Open Grok usage details").accessibilityAddTraits(.isButton)
        .accessibilityIdentifier("grok-card-\(tile.key)")
    }
}

func cursorToneColor(_ cursor: CursorUsage) -> Color {
    switch cursor.tone { case "healthy": Palette.good; case "near": Palette.amber; default: Palette.textMuted }
}

/// One Cursor group as a tile: the group's limited meters nested (outer first), each
/// with its own notch; the centre is the first meter's number.
private struct CursorRingTile: View {
    let cursor: CursorUsage
    let tile: CursorTile
    let meters: [CursorMeter]
    let windows: [RingWindow]
    let old: Bool
    var body: some View {
        // Out-of-date numbers must not paint a live "nearly out" warning.
        let low = old ? 100 : windows.map(\.remainingPercent).min() ?? 100
        let border: Color? = !(cursor.errors ?? []).isEmpty || low < 15 ? Palette.red.opacity(0.55) : low < attentionRemaining ? Palette.amber.opacity(0.35) : nil
        TileFrame(border: border, dashed: old) {
            VStack(alignment: .leading, spacing: 0) {
                HStack {
                    ProviderMark(provider: "grok")
                    Spacer()
                    Text(old ? "Last received" : cursor.state).scaledFont(11).foregroundStyle(old ? Palette.textMuted : cursorToneColor(cursor)).lineLimit(1)
                }
                GrokRing(heading: tile.group.heading, windows: windows, size: windows.count > 2 ? 120 : 104).frame(maxWidth: .infinity).padding(.vertical, 8)
                Text(tile.title).scaledFont(15, .semibold).foregroundStyle(Palette.textPrimary).lineLimit(1)
                Text(["Grok", cursor.plan ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")).scaledFont(11).foregroundStyle(Palette.textMuted)
                Spacer(minLength: 8)
                ForEach(Array(zip(meters, windows).enumerated()), id: \.offset) { _, pair in
                    let (meter, window) = pair
                    HStack(spacing: 0) {
                        Text(meters.count > 1 ? meter.label.replacingOccurrences(of: " Models", with: "").replacingOccurrences(of: " usage", with: "")
                             : window.outOfDate ? "last known" : "↻ \(formatCountdown(window.resetsInSeconds))").lineLimit(1)
                        Spacer(minLength: 4)
                        if meters.count > 1 { Text("\(window.remainingPercent)%  ") }
                        Text(window.outOfDate ? "" : window.gap.short).fontWeight(.semibold).font(.system(.caption, design: .monospaced)).foregroundStyle(Palette.gap(window.gap))
                    }.scaledFont(12).foregroundStyle(Palette.textMuted)
                }
                if meters.count > 1, let first = windows.first, first.resetsInSeconds > 0, !first.outOfDate {
                    Text("↻ \(formatCountdown(first.resetsInSeconds))").scaledFont(12).foregroundStyle(Palette.textMuted)
                }
            }.padding(12)
        }
    }
}

// MARK: Detail

struct PlanChip: View {
    let plan: String
    var body: some View {
        Text(plan).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.textMuted)
            .padding(.horizontal, 5).padding(.vertical, 2).background(Palette.line, in: RoundedRectangle(cornerRadius: 4))
    }
}

/// "Capacity / Codex · 1 of 2" in the bar, with previous/next among the provider's accounts.
struct CapacityPager: ToolbarContent {
    let title: String
    let index: Int
    let count: Int
    let previous: () -> Void
    let next: () -> Void
    var idPrefix = "account"
    var body: some ToolbarContent {
        ToolbarItem(placement: .principal) {
            VStack(spacing: 0) {
                Text("Capacity").font(.caption2).foregroundStyle(Palette.textMuted)
                Text(title + (count > 1 ? " · \(index + 1) of \(count)" : "")).font(.subheadline.weight(.semibold))
            }.accessibilityElement(children: .combine)
        }
        if count > 1 {
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button("Previous", systemImage: "chevron.left", action: previous).disabled(index <= 0).accessibilityIdentifier("\(idPrefix)-previous")
                Button("Next", systemImage: "chevron.right", action: next).disabled(index >= count - 1).accessibilityIdentifier("\(idPrefix)-next")
            }
        }
    }
}

struct AccountDetail: View {
    @Bindable var model: AppModel
    @State private var accountId: String
    init(model: AppModel, accountId: String) { self.model = model; _accountId = State(initialValue: accountId) }
    private var account: ProviderUsage? { model.usageData?.providers.first { $0.id == accountId } }
    private var siblings: [ProviderUsage] { (model.usageData?.providers ?? []).filter { $0.provider == account?.provider } }
    /// Re-reads the list at tap time: an update may have removed an account since the draw.
    private func step(_ delta: Int) {
        let list = siblings
        guard let at = list.firstIndex(where: { $0.id == accountId }), list.indices.contains(at + delta) else { return }
        accountId = list[at + delta].id
    }
    var body: some View {
        let index = siblings.firstIndex { $0.id == accountId } ?? 0
        ScrollView {
            if let account {
                TimelineView(.periodic(from: .now, by: 60)) { context in
                    content(account, now: context.date).padding(.horizontal, 14).padding(.bottom, 20).frame(maxWidth: 700)
                }
            } else { ContentUnavailableView("Account unavailable", systemImage: "person.crop.circle.badge.questionmark", description: Text("This account is no longer reported by your Mac.")) }
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .navigationTitle(account?.name ?? "Account").navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if let account {
                CapacityPager(title: ringProviderName(account.provider), index: index, count: siblings.count,
                              previous: { step(-1) }, next: { step(1) })
            }
        }
        .task { await model.refreshFiresales() }
        .refreshable { await model.refreshUsage(); await model.refreshFiresales() }
    }
    @ViewBuilder private func content(_ account: ProviderUsage, now: Date) -> some View {
        let old = model.snapshotStale || account.displayOutOfDate(at: now)
        let weekly = ringWindow(account.weekly, outOfDate: old, now: now), session = ringWindow(account.session, outOfDate: old, now: now)
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 6) {
                Text(account.name).scaledFont(24, .bold).foregroundStyle(Palette.textPrimary)
                HStack(spacing: 6) {
                    if let plan = account.plan, !plan.isEmpty { PlanChip(plan: plan) }
                    StatusBadge(status: tileStatus(account, stale: model.snapshotStale), size: 12)
                }
                if let source = account.sourceLabel, !source.isEmpty { Text(source).scaledFont(12).foregroundStyle(Palette.textMuted) }
                if model.snapshotStale { Text("Last received data · refresh to check current capacity").scaledFont(13).foregroundStyle(Palette.amber) }
                let problem = providerProblem(account)
                if !problem.isEmpty { Text(problem).scaledFont(13).foregroundStyle(Palette.red) }
            }
            DetailCard(border: tileBorder(account, old: model.snapshotStale) ?? Palette.line) {
                AccountRing(account: account, weekly: weekly, session: session, old: old, size: 196).frame(maxWidth: .infinity)
                RingLegend().padding(.top, 10)
            }
            if account.allowsControls, let reset = account.pendingReset, let date = DisplayTime.date(reset.expectedBy), date > now {
                DetailCard(border: Palette.amber.opacity(0.4)) {
                    Text(pendingResetLine(reset, secondsLeft: Int(date.timeIntervalSince(now)))).scaledFont(13).foregroundStyle(Palette.textPrimary)
                    Text(pendingResetSourceLine(reset)).scaledFont(12).foregroundStyle(Palette.textMuted)
                    if reset.usesFallbackTrackers {
                        Text("Possible data sources").scaledFont(12).foregroundStyle(Palette.textMuted).padding(.top, 8)
                    }
                    ForEach(reset.trackers, id: \.rawValue) { tracker in
                        Link(tracker.label, destination: tracker.url)
                            .scaledFont(13).frame(minHeight: 44)
                    }
                    if model.resetsModel != nil { Button("Reset details") { model.openResets("") }.scaledFont(13, .semibold).frame(minHeight: 44) }
                }
            }
            if let credits = account.credits { CreditsCard(credits: credits, old: old, now: now) }
            meters(account, weekly: weekly, session: session, old: old)
            if account.allowsControls, let scheduling = account.scheduling, account.credits == nil {
                DetailCard {
                    Eyebrow("Scheduling")
                    if old { Text(outOfDateDispatchLine).scaledFont(13).foregroundStyle(Palette.textMuted).padding(.top, 8) }
                    else {
                        let line = ringSchedulingLine(account, scheduling)
                        if !line.isEmpty {
                            HStack(spacing: 8) {
                                Circle().fill(scheduling.admits && account.paused != true ? Palette.good : Palette.amber).frame(width: 7, height: 7)
                                Text(line).scaledFont(13).foregroundStyle(Palette.textPrimary)
                            }.padding(.top, 8)
                        }
                        if let reserve = scheduling.reservePercent, reserve > 0 { KeyValue(key: "5-hour reserve", value: "\(reserve)%") }
                        let floors = weeklyFloorsLine(scheduling)
                        if !floors.isEmpty { KeyValue(key: "Weekly floors", value: floors) }
                        Text("Red marks under the bars are the reserve and floors (faint until armed).").scaledFont(11).foregroundStyle(Palette.textMuted).padding(.top, 6)
                    }
                }
            }
            if account.allowsControls {
                bankedResets(account, old: old)
                FiresaleControls(model: model, account: account.id)
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) { actions(account, old: old) }
                    VStack(alignment: .leading, spacing: 8) { actions(account, old: old) }
                }
            } else {
                DetailCard {
                    Eyebrow("Claude Code status line")
                    Text("These readings update when you use Claude Code on your Mac. Manage jobs and banked resets on your Mac.")
                        .scaledFont(13).foregroundStyle(Palette.textMuted)
                }
            }
        }
    }
    @ViewBuilder private func meters(_ account: ProviderUsage, weekly: RingWindow?, session: RingWindow?, old: Bool) -> some View {
        // Out of date, the scheduler's lines come from the same old read; not drawn.
        let scheduling = old || !account.allowsControls ? nil : account.scheduling
        let pools = account.pools ?? []
        if weekly != nil || session != nil || !pools.isEmpty || account.weeklyNotReported == true || account.sessionUnknown == true {
            DetailCard {
                HStack {
                    Eyebrow("Usage meters")
                    Spacer()
                    Text("same 0–100% scale").scaledFont(11).foregroundStyle(Palette.textMuted)
                }
                VStack(alignment: .leading, spacing: 16) {
                    if account.sessionUnknown == true { MissingMeter(label: "5-hour", note: "not available right now") }
                    if let session {
                        DetailMeter(label: "5-hour", window: session, marks: (scheduling?.reservePercent).flatMap { $0 > 0 ? [($0, true)] : nil } ?? [],
                                    resetsAt: account.session?.resetsAt, glyph: false)
                    }
                    if let weekly {
                        DetailMeter(label: account.windowName, window: weekly, marks: (scheduling?.weeklyFloors ?? []).map { ($0.percent, $0.armed == true) },
                                    resetsAt: account.weekly?.resetsAt, glyph: true)
                    }
                    ForEach(pools) { pool in
                        DetailMeter(label: "\(pool.label) · \(pool.role == "short" ? "model short" : "model weekly")", window: ringWindow(pool, outOfDate: old),
                                    marks: (pool.reservePercent ?? 0) > 0 && !old ? [(pool.reservePercent!, true)] : [], resetsAt: pool.resetsAt, glyph: nil)
                    }
                    if account.weeklyNotReported == true { MissingMeter(label: "Weekly", note: "not reported for this account") }
                }.padding(.top, 12)
            }
        }
    }
    @ViewBuilder private func bankedResets(_ account: ProviderUsage, old: Bool) -> some View {
        if let count = account.resetCredits?.available ?? account.bankedResets {
            DetailCard {
                Eyebrow("Banked quota resets")
                let kinds = (account.resetCredits?.kinds ?? []).filter { $0.available > 0 || ($0.held ?? 0) > 0 }
                if !kinds.isEmpty && !old {
                    ForEach(Array(kinds.enumerated()), id: \.offset) { _, kind in
                        KeyValue(key: "\(kind.label) · \(kind.available)" + ((kind.held ?? 0) > 0 ? " (+\(kind.held!) held)" : ""),
                                 value: kindExpiryLine(kind).isEmpty ? "no expiry reported" : kindExpiryLine(kind))
                        ForEach(kind.notes ?? [], id: \.self) { Text($0).scaledFont(11).foregroundStyle(Palette.textMuted).padding(.top, 2) }
                    }
                } else {
                    let line = (old ? "Last known: " : "") + resetCreditsLine(account)
                    KeyValue(key: count == 1 ? "1 available" : "\(count) available", value: line.components(separatedBy: " · ").dropFirst().joined(separator: " · "))
                }
                Text("A banked reset refills a used-up window when you spend it. Its expiry is not the window’s reset.")
                    .scaledFont(12).foregroundStyle(Palette.textMuted).padding(.top, 10)
            }
        }
    }
    @ViewBuilder private func actions(_ account: ProviderUsage, old: Bool) -> some View {
        Button("View queue") { model.selectedAccount = account.id; model.tab = .queue }.buttonStyle(PillButtonStyle())
        Button(account.paused == true ? "Resume" : "Pause") { Task { await model.control(account) } }
            .buttonStyle(PillButtonStyle(emphasised: true)).disabled(model.actionBusy || old).accessibilityIdentifier("account-control")
        Button("Refresh") { Task { await model.control(account, action: "refresh") } }
            .scaledFont(14).foregroundStyle(Palette.textMuted).padding(.horizontal, 12).frame(minHeight: 44)
            .disabled(model.actionBusy || model.isHostedDemo).accessibilityIdentifier("account-refresh")
    }
}

/// The promotional balance, its bar over the grant's life, the grants, and what is shown but never scheduled.
private struct CreditsCard: View {
    let credits: CreditsView
    let old: Bool
    let now: Date
    var body: some View {
        DetailCard {
            Text(credits.headline).font(.system(size: 22, weight: .semibold, design: .monospaced)).foregroundStyle(old ? Palette.textMuted : Palette.textPrimary)
            if let window = creditsWindow(credits, outOfDate: old) {
                KeyValue(key: "Promotional credit", value: credits.promoLabel ?? "")
                DetailBar(window: window, marks: []).padding(.top, 6)
                Text(creditsExpiryLine(credits, now: now)).scaledFont(12).foregroundStyle(Palette.textMuted).padding(.top, 4)
            } else { Text(credits.detail).scaledFont(13).foregroundStyle(Palette.textMuted).padding(.top, 6) }
            let grants = credits.grants ?? []
            if !grants.isEmpty {
                Eyebrow("Grants").padding(.top, 14)
                ForEach(Array(grants.enumerated()), id: \.offset) { _, grant in
                    KeyValue(key: grant.label, value: grant.amountLabel)
                    Text(creditGrantExpiry(grant, now: now)).scaledFont(11).foregroundStyle(Palette.textMuted)
                }
            }
            if let paid = credits.paidLabel, !paid.isEmpty { KeyValue(key: "Other credit", value: paid) }
            if let rule = credits.ruleLine, !rule.isEmpty { Text(rule).scaledFont(11).foregroundStyle(Palette.textMuted).padding(.top, 8) }
        }
    }
}
