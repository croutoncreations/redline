import SwiftUI
import RedlineMobileKit

/// How much of each account's paid allowance was used before it reset, and
/// how much of that Redline's jobs put to work. Mirrors Android's EfficiencyScreen.kt.
struct EfficiencyScreen: View {
    @Bindable var model: AppModel
    var body: some View {
        Group {
            if let efficiency = model.efficiencyModel { EfficiencyList(model: efficiency, tab: model.tab, isDemo: model.isDemo) }
            else {
                ContentUnavailableView("Efficiency unavailable", systemImage: "gauge.with.dots.needle.bottom.50percent",
                                       description: Text("The hosted demo does not include efficiency history. Try the built-in demo or pair your Mac."))
                    .frame(maxWidth: .infinity, maxHeight: .infinity).background(Palette.background)
            }
        }.navigationTitle("Efficiency").navigationBarTitleDisplayMode(.inline)
    }
}

private struct EfficiencyList: View {
    @Bindable var model: EfficiencyModel
    let tab: AppModel.Tab
    let isDemo: Bool
    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 10) {
                if isDemo { Label("DEMO · Synthetic history", systemImage: "flask").font(.caption).foregroundStyle(Palette.amber) }
                EfficiencyHeader(model: model, title: model.reportRange.title())
                EfficiencyStatus(model: model) { report in listBody(report) }
            }.padding(.horizontal, 14).padding(.vertical, 8).frame(maxWidth: 800)
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .refreshable { await model.refresh() }
        .task(id: tab) { if tab == .efficiency { await model.refresh() } }
        .navigationDestination(item: Binding(get: { model.selectedAccount }, set: { if $0 == nil { model.closeAccount() } })) { id in
            EfficiencyDetailScreen(model: model, id: id)
        }
    }
    @ViewBuilder private func listBody(_ report: EfficiencyReport) -> some View {
        let range = model.reportRange, lastWindow = range == .last
        let open: (String) -> Void = { id in Task { await model.openAccount(id) } }
        if report.isEmpty {
            Text("No completed windows yet. Once an account's allowance resets, this shows how much of it was used before it expired.")
                .font(.subheadline).foregroundStyle(Palette.muted).padding(.vertical, 40).padding(.horizontal, 10)
        } else {
            if let weekly = report.weekly {
                Hero(group: weekly, lastWindow: lastWindow)
                WeeklyAccounts(group: weekly, range: range, open: open)
            }
            if let monthly = report.monthly { MonthlyAccounts(group: monthly, range: range, open: open) }
            let weekly = report.weekly?.accounts ?? []
            Legend(early: !lastWindow && model.includeEarly,
                   measure: Efficiency.listLegendMeasure(weekly: weekly, monthly: report.monthly?.accounts ?? [],
                                                         weeklyHistory: !weekly.isEmpty && EfficiencyLayout(range: range, accounts: weekly.count) == .historyBars))
        }
    }
}

struct EfficiencyDetailScreen: View {
    @Bindable var model: EfficiencyModel
    let id: String
    var body: some View {
        let found = EfficiencyReport.account(id, in: [model.report, model.allTime])
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 10) {
                    if let account = found?.account { ProviderBadge(provider: account.provider, size: 34) }
                    VStack(alignment: .leading, spacing: 2) {
                        MonoEyebrow(text: [found.map { providerName($0.account.provider) }, model.reportRange.title(unit: found?.unit ?? "wk")].compactMap { $0 }.joined(separator: " · "), color: Palette.red)
                        Text(found?.account.label ?? "Account").font(.title2.weight(.bold)).lineLimit(1).accessibilityAddTraits(.isHeader)
                    }
                }.padding(.top, 4)
                EfficiencyHeader(model: model, title: nil)
                EfficiencyStatus(model: model) { report in
                    if let detail = EfficiencyDetail(report: report, id: id, allTime: model.allTime) {
                        DetailHero(detail: detail)
                        if let window = detail.account.lastWindow { DetailFillPanel(detail: detail, window: window) }
                        DetailHistoryPanel(detail: detail, allTimeLoading: model.allTimeLoading)
                        Legend(early: detail.history.contains(where: \.isEarly),
                               measure: Efficiency.legendMeasure((detail.account.lastWindow.map { [$0] } ?? []) + detail.history))
                    } else {
                        let range = model.reportRange.title(unit: found?.unit ?? "wk").lowercased()
                        Text("\(found?.account.label ?? "This account") has no completed window in \(range). " + (model.reportRange == .all ? "Go back to every account." : "Pick a longer range, or go back to every account."))
                            .font(.subheadline).foregroundStyle(Palette.muted).padding(.vertical, 40).padding(.horizontal, 10)
                    }
                }
            }.padding(.horizontal, 14).padding(.vertical, 8).frame(maxWidth: 800)
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .refreshable { await model.refresh() }
        .navigationTitle(found?.account.label ?? "Account").navigationBarTitleDisplayMode(.inline)
    }
}

/// Range title, early-reset switch and the range control, shared by list and detail.
private struct EfficiencyHeader: View {
    @Bindable var model: EfficiencyModel
    let title: String?
    var body: some View {
        HStack(alignment: .bottom) {
            if let title {
                VStack(alignment: .leading, spacing: 2) {
                    MonoEyebrow(text: "Efficiency", color: Palette.red)
                    Text(title).font(.title2.weight(.bold)).accessibilityAddTraits(.isHeader)
                }
            }
            Spacer()
            Toggle(isOn: Binding(get: { model.includeEarly }, set: { value in Task { await model.setIncludeEarly(value) } })) {
                Text("Early resets").font(.caption).foregroundStyle(Palette.muted)
            }.toggleStyle(.switch).fixedSize().tint(Palette.red).scaleEffect(0.8, anchor: .trailing)
                .accessibilityLabel("Include early resets").accessibilityIdentifier("efficiency-early")
        }
        HStack(spacing: 2) {
            ForEach(EfficiencyRange.allCases) { range in
                let on = range == model.range
                Button { Task { await model.selectRange(range) } } label: {
                    Text(range.short).font(.caption.weight(on ? .semibold : .regular))
                        .foregroundStyle(on ? Palette.lostText : Palette.muted)
                        .frame(maxWidth: .infinity, minHeight: 40)
                        .background(on ? Color(red: 42/255, green: 24/255, blue: 26/255) : .clear, in: RoundedRectangle(cornerRadius: 6))
                        .contentShape(Rectangle())
                }.buttonStyle(.plain)
                    .accessibilityLabel(range.accessibilityLabel).accessibilityAddTraits(on ? [.isSelected] : [])
                    .accessibilityIdentifier("efficiency-range-\(range.rawValue)")
            }
        }.padding(2).background(Color(red: 17/255, green: 21/255, blue: 25/255), in: RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).stroke(Palette.line))
    }
}

/// Not-supported, unreachable and loading states; otherwise [content] with a refresh error line.
private struct EfficiencyStatus<Content: View>: View {
    let model: EfficiencyModel
    @ViewBuilder let content: (EfficiencyReport) -> Content
    var body: some View {
        if model.notSupported {
            message("Efficiency needs a newer Redline on your Mac. Update Redline on your Mac to see how much of each allowance was used.", id: "efficiency-update")
        } else if let report = model.report {
            if let error = model.error { Text("Couldn't refresh: \(error)").font(.caption).foregroundStyle(Palette.amber) }
            content(report)
        } else if model.error != nil {
            message("Cannot reach Redline. Check that the desktop app is running and on the same network.", id: "efficiency-error")
        } else {
            ProgressView("Measuring every window…").tint(Palette.red).frame(maxWidth: .infinity).padding(.vertical, 60)
        }
    }
    private func message(_ text: String, id: String) -> some View {
        VStack(spacing: 16) {
            Text(text).font(.subheadline).foregroundStyle(Palette.muted).multilineTextAlignment(.center).accessibilityIdentifier(id)
            Button("Tap to retry") { Task { await model.refresh() } }.buttonStyle(.bordered).accessibilityLabel("Retry loading efficiency")
        }.frame(maxWidth: .infinity).padding(24)
    }
}

private func providerName(_ provider: String) -> String {
    switch provider { case "claude": "Claude"; case "codex": "Codex"; case "cursor": "Cursor"; default: provider.capitalized }
}
private func toneColor(_ used: Double) -> Color {
    switch UsedTone(used: used) { case .good: Palette.good; case .mid: Palette.amber; case .bad: Palette.lostText }
}
private func plural(_ count: Int, _ noun: String) -> String { "\(count) \(noun)\(count == 1 ? "" : "s")" }

private struct MonoEyebrow: View {
    let text: String
    let color: Color
    var size: CGFloat = 10
    var body: some View {
        Text(text.uppercased()).font(.system(size: size, weight: .semibold, design: .monospaced)).tracking(1.5).foregroundStyle(color)
    }
}

private struct ProviderBadge: View {
    let provider: String
    var size: CGFloat = 26
    var body: some View {
        let (glyph, tint): (String, Color) = switch provider {
        case "claude": ("✳", Color(red: 217/255, green: 119/255, blue: 87/255))
        case "codex": (">_", .primary)
        default: (String(provider.prefix(1)).uppercased(), .primary)
        }
        Text(glyph).font(.system(size: 12, weight: .bold, design: .monospaced)).foregroundStyle(tint)
            .frame(width: size, height: size).background(Color(red: 37/255, green: 42/255, blue: 47/255), in: RoundedRectangle(cornerRadius: 8))
            .accessibilityHidden(true)
    }
}

private struct EfficiencyPanel<Content: View>: View {
    @ViewBuilder let content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 0) { content }.padding(14).frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.panel, in: RoundedRectangle(cornerRadius: 13))
            .overlay(RoundedRectangle(cornerRadius: 13).stroke(Palette.line))
    }
}

private struct HeroCard<Content: View>: View {
    @ViewBuilder let content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 0) { content }.padding(16).frame(maxWidth: .infinity, alignment: .leading)
            .background(LinearGradient(colors: [Palette.heroTop, Palette.heroBottom], startPoint: .topLeading, endPoint: .bottomTrailing), in: RoundedRectangle(cornerRadius: 13))
            .overlay(RoundedRectangle(cornerRadius: 13).stroke(Palette.heroLine))
            .accessibilityElement(children: .combine)
    }
}

private struct HeroStat: View {
    let label: String, value: String, color: Color
    var end = false
    var body: some View {
        VStack(alignment: end ? .trailing : .leading, spacing: 2) {
            MonoEyebrow(text: label, color: Palette.muted, size: 8)
            Text(value).font(.system(size: 16, weight: .semibold, design: .monospaced)).foregroundStyle(color)
        }
    }
}

private struct Hero: View {
    let group: EfficiencyGroup
    let lastWindow: Bool
    var body: some View {
        let totals = group.totals
        HeroCard {
            MonoEyebrow(text: "Weekly allowance used", color: Palette.good)
            Text(Efficiency.percentText(totals.used)).font(.system(size: 34, weight: .semibold, design: .monospaced)).foregroundStyle(Palette.good)
            HStack(alignment: .top) {
                HeroStat(label: "Lost", value: Efficiency.amountText(totals.lost, unit: group.unit, lastWindow: lastWindow), color: Palette.lostText)
                Spacer()
                HeroStat(label: "Redline used", value: Efficiency.redlineText(totals.redline, unit: group.unit, lastWindow: lastWindow), color: totals.redline == nil ? Palette.muted : Palette.good)
                Spacer()
                HeroStat(label: lastWindow ? "Accounts" : "Windows", value: "\(lastWindow ? group.accounts.count : totals.windows)", color: .primary, end: true)
            }.padding(.top, 10)
            if let note = Efficiency.redlineNote(group.accounts) { Text(note).font(.caption2).foregroundStyle(Palette.muted).padding(.top, 8) }
        }
    }
}

private struct DetailHero: View {
    let detail: EfficiencyDetail
    var body: some View {
        let account = detail.account, lastWindow = detail.range == .last
        HeroCard {
            MonoEyebrow(text: "\(detail.period == "monthly" ? "Monthly" : "Weekly") allowance used", color: Palette.good)
            HStack(alignment: .lastTextBaseline, spacing: 8) {
                Text(Efficiency.percentText(account.used)).font(.system(size: 34, weight: .semibold, design: .monospaced)).foregroundStyle(toneColor(account.used))
                if let scope = lastWindow ? account.lastWindow.map({ "window ended \(Efficiency.shortDate($0.endedAt))" }) : "average of \(plural(account.windows, "window"))" {
                    Text(scope).font(.caption2).foregroundStyle(Palette.muted)
                }
            }
            HStack(alignment: .top) {
                HeroStat(label: "Lost", value: Efficiency.amountText(account.lost, unit: detail.unit, lastWindow: lastWindow), color: Palette.lostText)
                Spacer()
                HeroStat(label: "Redline used", value: Efficiency.redlineText(account.redline, unit: detail.unit, lastWindow: lastWindow), color: account.redline == nil ? Palette.muted : Palette.good)
                Spacer()
                if detail.range == .all { HeroStat(label: "Windows", value: "\(account.windows)", color: .primary, end: true) }
                else if let allTime = detail.allTimeUsed { HeroStat(label: "Vs. all time", value: Efficiency.allTimeDeltaText(used: account.used, allTimeUsed: allTime), color: .primary, end: true) }
                else { HeroStat(label: "Vs. all time", value: "—", color: Palette.muted, end: true) }
            }.padding(.top, 10)
            let notes = [detail.allTimeUsed.map { "All-time average is \(Efficiency.percentText($0)) used" },
                         account.redline == nil ? "— Redline use isn't measured until this account has a calibrated allowance" : nil,
                         account.earlyWindows > 0 ? "\(plural(account.earlyWindows, "window")) ended by an early reset" : nil].compactMap { $0 }
            ForEach(notes, id: \.self) { Text($0).font(.caption2).foregroundStyle(Palette.muted).padding(.top, 6) }
        }
    }
}

private struct SectionTitle: View {
    let text: String
    var trailing: String?
    var body: some View {
        HStack(alignment: .lastTextBaseline) {
            Text(text).font(.subheadline.weight(.bold)).accessibilityAddTraits(.isHeader)
            Spacer()
            if let trailing { Text(trailing).font(.system(size: 10, design: .monospaced)).foregroundStyle(Palette.muted) }
        }.padding(.bottom, 4)
    }
}

private struct DetailFillPanel: View {
    let detail: EfficiencyDetail
    let window: EfficiencyWindow
    var body: some View {
        let start = Efficiency.shortDate(window.startedAt), end = Efficiency.shortDate(window.endedAt), split = window.split
        EfficiencyPanel {
            SectionTitle(text: "Last window", trailing: "\(start) – \(end)\(window.isEarly ? " · early" : "")")
            FillChart(window: window, period: detail.period).frame(height: 210).padding(.top, 6)
                .accessibilityElement().accessibilityIdentifier("efficiency-fill-chart")
                .accessibilityLabel("Last window, \(start) to \(end): \(Efficiency.percentText(window.used)) used, \(Efficiency.percentText(split.lost)) lost at reset, " + (window.redline == nil ? "Redline use unknown" : "Redline jobs used \(Efficiency.percentText(split.redline))"))
        }
    }
}

private struct DetailHistoryPanel: View {
    let detail: EfficiencyDetail
    let allTimeLoading: Bool
    var body: some View {
        let history = detail.history, early = history.filter(\.isEarly).count
        let title = detail.historyIsAllTime ? "Every window · all time" : detail.range == .last ? "Every window" : "Every window · \(detail.range.title(unit: detail.unit).lowercased())"
        let used = history.isEmpty ? 0 : history.reduce(0) { $0 + $1.used } / Double(history.count)
        EfficiencyPanel {
            SectionTitle(text: title, trailing: plural(history.count, "window") + (early > 0 ? " · \(early) early" : ""))
            if detail.range == .last && !detail.historyIsAllTime {
                Text(allTimeLoading ? "Loading every window…" : "Only the last window is available right now.").font(.caption2).foregroundStyle(Palette.muted)
            }
            HistoryChart(history: history).frame(height: 169).padding(.top, 8)
                .accessibilityElement().accessibilityIdentifier("efficiency-history-chart")
                .accessibilityLabel("\(title): \(history.count) windows averaging \(Efficiency.percentText(used)) used" + (early > 0 ? ", \(early) ended by an early reset" : ""))
        }
    }
}

private struct WeeklyAccounts: View {
    let group: EfficiencyGroup
    let range: EfficiencyRange
    let open: (String) -> Void
    var body: some View {
        let accounts = group.accounts
        switch EfficiencyLayout(range: range, accounts: accounts.count) {
        case .fillCharts:
            ForEach(accounts) { account in
                EfficiencyPanel {
                    let subtitle = account.lastWindow.map { "\(Efficiency.shortDate($0.startedAt)) – \(Efficiency.shortDate($0.endedAt))\($0.isEarly ? " · early" : "")" } ?? plural(account.windows, "window")
                    AccountHeadingRow(account: account, subtitle: subtitle, open: open)
                    if let window = account.lastWindow {
                        FillChart(window: window, period: group.period).frame(height: accounts.count == 1 ? 210 : 170).padding(.top, 8)
                            .accessibilityElement().accessibilityLabel(account.accessibilityDescription)
                    }
                }
            }
        case .historyBars:
            ForEach(accounts) { account in
                EfficiencyPanel {
                    AccountHeadingRow(account: account, subtitle: "\(plural(account.windows, "window")) · \(Efficiency.amountText(account.lost, unit: group.unit, lastWindow: false)) lost", open: open)
                    HistoryChart(history: account.history).frame(height: accounts.count == 1 ? 169 : 129).padding(.top, 10)
                        .accessibilityElement()
                        .accessibilityLabel("\(account.accessibilityDescription), over \(account.windows) windows" + (account.earlyWindows > 0 ? ", \(account.earlyWindows) ended by an early reset" : ""))
                }
            }
        case .rankedList:
            EfficiencyPanel {
                SectionTitle(text: "Ranked by allowance used")
                ForEach(Array(accounts.enumerated()), id: \.element.id) { index, account in
                    if index > 0 { Divider().overlay(Palette.line.opacity(0.6)) }
                    Button { open(account.id) } label: {
                        HStack(spacing: 9) {
                            Text("\(index + 1)").font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.muted).frame(width: 14, alignment: .leading)
                            ProviderBadge(provider: account.provider)
                            VStack(alignment: .leading, spacing: 6) {
                                Text(account.label).font(.footnote.weight(.semibold)).lineLimit(1)
                                StackBar(split: account.split, height: 7, measured: account.redline != nil)
                            }
                            UsedFigure(used: account.used, size: 14, caption: nil)
                            Chevron()
                        }.padding(.vertical, 11).contentShape(Rectangle())
                    }.buttonStyle(.plain).openRow(account, label: "\(index + 1). \(account.accessibilityDescription)")
                }
            }
        case .leaderboard:
            EfficiencyPanel {
                SectionTitle(text: "Leaderboard", trailing: "avg used")
                ForEach(Array(accounts.enumerated()), id: \.element.id) { index, account in
                    if index > 0 { Divider().overlay(Palette.line.opacity(0.6)) }
                    LeaderRow(rank: index + 1, account: account, detail: Efficiency.leaderboardDetail(account, unit: group.unit), open: open)
                }
            }
        }
    }
}

private struct MonthlyAccounts: View {
    let group: EfficiencyGroup
    let range: EfficiencyRange
    let open: (String) -> Void
    var body: some View {
        let lastWindow = range == .last
        HStack(alignment: .lastTextBaseline) {
            Text(lastWindow ? "Monthly quotas" : "Monthly quotas · \(range.title(unit: "mo").lowercased())").font(.subheadline.weight(.bold)).accessibilityAddTraits(.isHeader)
            Spacer()
            Text("not in weekly totals").font(.caption2).foregroundStyle(Palette.muted)
        }.padding(.top, 6).padding(.horizontal, 2)
        EfficiencyPanel {
            ForEach(Array(group.accounts.enumerated()), id: \.element.id) { index, account in
                if index > 0 { Divider().overlay(Palette.line.opacity(0.6)) }
                let lost = "\(Efficiency.compactAmountText(account.lost, unit: group.unit)) lost"
                let ended = account.lastWindow?.endedAt ?? account.history.last?.endedAt
                let detail = lastWindow && ended != nil ? "ended \(Efficiency.shortDate(ended!)) · \(lost)" : "\(plural(account.windows, "month")) · \(lost)"
                LeaderRow(rank: nil, account: account, detail: detail, open: open)
            }
        }
    }
}

private extension View {
    func openRow(_ account: EfficiencyAccount, label: String) -> some View {
        accessibilityElement(children: .ignore).accessibilityLabel(label).accessibilityHint(Efficiency.openDetailLabel(account))
            .accessibilityAddTraits(.isButton).accessibilityIdentifier("efficiency-account-\(account.id)")
    }
}

private struct AccountHeadingRow: View {
    let account: EfficiencyAccount
    let subtitle: String
    let open: (String) -> Void
    var body: some View {
        Button { open(account.id) } label: {
            HStack(spacing: 10) {
                ProviderBadge(provider: account.provider, size: 30)
                VStack(alignment: .leading, spacing: 1) {
                    Text(account.label).font(.footnote.weight(.semibold)).lineLimit(1)
                    Text(subtitle).font(.system(size: 10, design: .monospaced)).foregroundStyle(Palette.muted)
                }
                Spacer()
                UsedFigure(used: account.used, size: 20, caption: "used")
                Chevron()
            }.frame(minHeight: 44).contentShape(Rectangle())
        }.buttonStyle(.plain).openRow(account, label: account.accessibilityDescription)
    }
}

private struct LeaderRow: View {
    let rank: Int?
    let account: EfficiencyAccount
    let detail: String
    let open: (String) -> Void
    var body: some View {
        Button { open(account.id) } label: {
            VStack(spacing: 9) {
                HStack(spacing: 9) {
                    Text(rank.map(String.init) ?? "").font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.muted).frame(width: 14, alignment: .leading)
                    ProviderBadge(provider: account.provider)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(account.label).font(.footnote.weight(.semibold)).lineLimit(1)
                        detailText.font(.system(size: 10, design: .monospaced)).foregroundStyle(Palette.muted)
                    }
                    Spacer()
                    UsedFigure(used: account.used, size: 17, caption: nil)
                    Chevron()
                }
                StackBar(split: account.split, height: 8, measured: account.redline != nil).padding(.leading, 49).padding(.trailing, 18)
            }.padding(.vertical, 12).contentShape(Rectangle())
        }.buttonStyle(.plain).openRow(account, label: (rank.map { "\($0). " } ?? "") + account.accessibilityDescription + ". " + detail)
    }
    private var detailText: Text {
        guard let split = detail.range(of: " · +") else { return Text(detail) }
        return Text(detail[..<split.upperBound].dropLast()) + Text(detail[detail.index(before: split.upperBound)...]).foregroundColor(Palette.good)
    }
}

private struct UsedFigure: View {
    let used: Double
    let size: CGFloat
    let caption: String?
    var body: some View {
        VStack(alignment: .trailing, spacing: 0) {
            Text(Efficiency.percentText(used)).font(.system(size: size, weight: .semibold, design: .monospaced)).foregroundStyle(toneColor(used))
            if let caption { Text(caption).font(.system(size: 10)).foregroundStyle(Palette.muted) }
        }
    }
}

private struct Chevron: View {
    var body: some View { Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(Palette.muted).padding(.leading, 4) }
}

/// Diagonal red stripes: allowance that expired at the reset.
private func drawHatch(_ context: GraphicsContext, _ rect: CGRect, stripe: CGFloat = 3) {
    guard rect.width > 0, rect.height > 0 else { return }
    context.fill(Path(rect), with: .color(Palette.lostHatch))
    var clipped = context
    clipped.clip(to: Path(rect))
    var x = rect.minX - rect.height
    var lines = Path()
    while x < rect.maxX {
        lines.move(to: CGPoint(x: x, y: rect.maxY)); lines.addLine(to: CGPoint(x: x + rect.height, y: rect.minY))
        x += stripe * 2
    }
    clipped.stroke(lines, with: .color(Palette.red), lineWidth: stripe / 1.414)
}

/// You, Redline, then hatched lost; unmeasured usage is one grey band.
private struct StackBar: View {
    let split: EfficiencySplit
    let height: CGFloat
    let measured: Bool
    var body: some View {
        Canvas { context, size in
            let you = size.width * split.you, rl = size.width * split.redline
            context.fill(Path(CGRect(x: 0, y: 0, width: you, height: size.height)), with: .color(measured ? Palette.usedByYou : Palette.usedTotal))
            context.fill(Path(CGRect(x: you, y: 0, width: rl, height: size.height)), with: .color(Palette.good))
            drawHatch(context, CGRect(x: you + rl, y: 0, width: size.width - you - rl, height: size.height), stripe: 4)
        }.frame(height: height).background(Palette.track).clipShape(Capsule()).accessibilityHidden(true)
    }
}

/// The window's allowance filling toward the dashed 100% line, you in blue
/// under Redline in green; the gap at reset is labelled and the side column
/// shows the final split.
private struct FillChart: View {
    let window: EfficiencyWindow
    let period: String
    @ScaledMetric private var textScale: CGFloat = 1
    var body: some View {
        Canvas { context, size in
            let scale = max(1, textScale)
            func label(_ text: String, _ point: CGPoint, _ anchor: UnitPoint, color: Color = Palette.muted, size: CGFloat = 9, weight: Font.Weight = .regular, mono: Bool = true) {
                context.draw(Text(text).font(.system(size: size * scale, weight: weight, design: mono ? .monospaced : .default)).foregroundColor(color), at: point, anchor: anchor)
            }
            let margins = Efficiency.fillMargins(width: size.width, textScale: scale)
            let left = margins.left, top = 14.0, cw = size.width - left - margins.right, ch = size.height - top - 22
            guard cw > 0, ch > 0 else { return }
            func x(_ t: Double) -> CGFloat { left + t * cw }
            func y(_ v: Double) -> CGFloat { top + (1 - v) * ch }

            let start = Efficiency.date(window.startedAt), end = Efficiency.date(window.endedAt)
            let spanDays = end.timeIntervalSince(start) / 86400
            let ticks = spanDays > 3 ? Int(spanDays.rounded()) : 2
            let every = Efficiency.fillLabelEvery(ticks: ticks, spanDays: spanDays, narrow: cw < 300)
            let axis = Efficiency.fillAxisLabels(start: start, end: end, ticks: ticks)
            for i in 0...ticks {
                let t = Double(i) / Double(ticks)
                context.stroke(Path { $0.move(to: CGPoint(x: x(t), y: top)); $0.addLine(to: CGPoint(x: x(t), y: top + ch)) }, with: .color(Color(red: 32/255, green: 38/255, blue: 43/255)), lineWidth: 1)
                guard i == ticks || (i % every == 0 && ticks - i >= every) else { continue }
                label(axis[i], CGPoint(x: x(t), y: size.height - 8), i == 0 ? .leading : i == ticks ? .trailing : .center)
            }
            for v in [0.0, 0.5, 1.0] { label("\(Int(v * 100))%", CGPoint(x: left - 6, y: y(v)), .trailing) }
            context.stroke(Path { $0.move(to: CGPoint(x: left, y: y(1))); $0.addLine(to: CGPoint(x: left + cw, y: y(1))) },
                           with: .color(Palette.lostText.opacity(0.7)), style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
            label("100% of \(period == "monthly" ? "monthly" : "weekly") allowance", CGPoint(x: left + 4, y: y(1) - 7), .leading, color: Palette.lostText.opacity(0.85))

            let points = Efficiency.fillSeries(window)
            if !points.isEmpty {
                func area(_ upper: (FillPoint) -> Double, _ lower: (FillPoint) -> Double) -> Path {
                    Path { path in
                        for (i, p) in points.enumerated() { i == 0 ? path.move(to: CGPoint(x: x(p.t), y: y(upper(p)))) : path.addLine(to: CGPoint(x: x(p.t), y: y(upper(p)))) }
                        for p in points.reversed() { path.addLine(to: CGPoint(x: x(p.t), y: y(lower(p)))) }
                        path.closeSubpath()
                    }
                }
                if window.redline == nil { context.fill(area({ $0.used }, { _ in 0 }), with: .color(Palette.usedTotal.opacity(0.9))) }
                else {
                    context.fill(area({ $0.you }, { _ in 0 }), with: .color(Palette.usedByYou.opacity(0.9)))
                    context.fill(area({ $0.used }, { $0.you }), with: .color(Palette.good))
                }
            }
            let finalUsed = points.last?.used ?? window.used, finalYou = points.last?.you ?? window.split.you
            context.fill(Path(CGRect(x: x(1) - 1, y: y(1), width: 2, height: y(finalUsed) - y(1))), with: .color(Palette.red))
            if 1 - finalUsed > 0.08 {
                label("\(Efficiency.percentText(1 - finalUsed)) never used ↘", CGPoint(x: x(1) - 8, y: (y(1) + y(finalUsed)) / 2), .trailing, color: Palette.lostText, size: 11, weight: .semibold)
            }

            guard margins.showSide else { return }
            let bx = left + cw + 10, bw = 14.0
            let segments = Efficiency.fillSegments(window, finalUsed: finalUsed, finalYou: finalYou)
            for seg in segments {
                let rect = CGRect(x: bx, y: y(seg.v1), width: bw, height: y(seg.v0) - y(seg.v1))
                switch seg.part {
                case .you: context.fill(Path(rect), with: .color(Palette.usedByYou))
                case .redline: context.fill(Path(rect), with: .color(Palette.good))
                case .total: context.fill(Path(rect), with: .color(Palette.usedTotal))
                case .lost: drawHatch(context, rect)
                }
            }
            var floor = CGFloat.greatestFiniteMagnitude
            for seg in segments where seg.v1 - seg.v0 > 0.015 {
                let color = switch seg.part { case .you: Palette.usedByYouText; case .redline: Palette.good; case .total: Palette.muted; case .lost: Palette.lostText }
                let mid = min((y(seg.v0) + y(seg.v1)) / 2, floor - 24 * scale)
                floor = mid
                label(Efficiency.percentText(seg.v1 - seg.v0), CGPoint(x: bx + bw + 7, y: mid - 5 * scale), .leading, color: color, size: 11, weight: .semibold)
                label(seg.label, CGPoint(x: bx + bw + 7, y: mid + 7 * scale), .leading, size: 8.5, mono: false)
            }
        }
    }
}

/// One bar per window on a real time axis; early resets get an amber tick.
private struct HistoryChart: View {
    let history: [EfficiencyWindow]
    var body: some View {
        Canvas { context, size in
            let bars = Efficiency.historyBars(history)
            let tickRoom = 3.0, ch = size.height - tickRoom - 16, w = size.width
            guard ch > 0 else { return }
            for bar in bars {
                let x0 = bar.start * w, span = (bar.end - bar.start) * w
                let bw = max(1.5, span - (span > 8 ? 2 : 0.6))
                let youH = ch * bar.you, rlH = ch * bar.redline, bottom = tickRoom + ch
                context.fill(Path(CGRect(x: x0, y: bottom - youH, width: bw, height: youH)), with: .color(bar.measured ? Palette.usedByYou : Palette.usedTotal))
                context.fill(Path(CGRect(x: x0, y: bottom - youH - rlH, width: bw, height: rlH)), with: .color(Palette.good))
                drawHatch(context, CGRect(x: x0, y: tickRoom, width: bw, height: ch * bar.lost))
                if bar.early { context.fill(Path(CGRect(x: x0, y: 0, width: bw, height: 2)), with: .color(Palette.amber)) }
            }
            guard let first = history.first, let last = history.last else { return }
            for tick in Efficiency.monthTicks(start: Efficiency.date(first.startedAt), end: Efficiency.date(last.endedAt)) {
                context.draw(Text(tick.label).font(.system(size: 9, design: .monospaced)).foregroundColor(Palette.muted), at: CGPoint(x: tick.at * w, y: size.height - 7))
            }
        }
    }
}

private struct Legend: View {
    let early: Bool
    let measure: LegendMeasure
    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 140), spacing: 12, alignment: .leading)], alignment: .leading, spacing: 6) {
            ForEach(Efficiency.legendKeys(early: early, measure: measure), id: \.self) { key in
                HStack(spacing: 5) {
                    Canvas { context, size in
                        let rect = CGRect(origin: .zero, size: size)
                        switch key {
                        case "Used by you": context.fill(Path(rect), with: .color(Palette.usedByYou))
                        case "Used by Redline jobs": context.fill(Path(rect), with: .color(Palette.good))
                        case "Used (not split)": context.fill(Path(rect), with: .color(Palette.usedTotal))
                        case "Lost at reset": drawHatch(context, rect, stripe: 2)
                        default: context.fill(Path(CGRect(x: 0, y: size.height / 2 - 1.5, width: size.width, height: 3)), with: .color(Palette.amber))
                        }
                    }.frame(width: 10, height: 10).clipShape(RoundedRectangle(cornerRadius: 3))
                    Text(key).font(.caption2).foregroundStyle(Palette.muted)
                }
            }
        }.padding(.horizontal, 2).padding(.top, 4).accessibilityElement(children: .combine).accessibilityLabel("Legend: " + Efficiency.legendKeys(early: early, measure: measure).joined(separator: ", "))
    }
}
