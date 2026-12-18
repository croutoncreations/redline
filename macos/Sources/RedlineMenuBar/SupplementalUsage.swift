import RedlineKit
import SwiftUI

/// Keep display-only reports out of provider controls and the scheduler.
enum TrayItem: Identifiable {
    case account(ProviderSummary)
    case grok(CursorUsageReport, CursorMeter.Group)

    var id: String {
        switch self {
        case .account(let account): "account:" + account.id
        case .grok(_, let group): "grok:" + group.rawValue
        }
    }

    static func items(_ snapshot: DashboardSnapshot) -> [TrayItem] {
        var items = snapshot.providers.map(TrayItem.account)
        if let report = snapshot.cursorUsage {
            for group in CursorMeter.Group.allCases where report.meters(in: group).contains(where: { $0.boundedLimit != nil }) {
                items.append(.grok(report, group))
            }
        }
        return items
    }
}

struct SupplementalUsage: View {
    let provider: String
    let title: String
    let amount: String
    let state: String
    let subtitle: String
    let meters: [TrayMeter]
    let compact: Bool
    let spoken: String
    @State private var hovering = false

    init(account: ProviderSummary, card: APICreditsCard, compact: Bool, now: Date) {
        self.compact = compact
        provider = account.provider
        title = card.label ?? (account.isClaudeAPICredits ? "Claude API" : "OpenAI API")
        let meter = TrayMeter.promotional(account, card: card, now: now)
        meters = [meter]
        amount = card.compact
        let noPromo = account.snapshot?.weeklyUnavailable == true || account.snapshot?.credits?.promoRemaining == 0
        state = card.attention ? card.status.word : card.paused ? "Paused" : noPromo ? "No promo" : "API credits"
        subtitle = meter.percent.map { "\($0)% of grant left" } ?? (card.attention ? "Check details" : "Promo balance")
        spoken = [card.title, title, card.headline, card.secondary, meter.pace].joined(separator: ". ")
    }

    init(report: CursorUsageReport, group: CursorMeter.Group, compact: Bool, now: Date) {
        self.compact = compact
        // Match Android's CapacityRingsModels display names for Cursor pools and Grok Bot.
        provider = "grok"
        let stale = report.isStale(now: now)
        let sources = report.meters(in: group).filter { $0.boundedLimit != nil }
        meters = sources.map { .grok($0, stale: stale, now: now) }
        title = switch group {
        case .monthly: "Grok models"
        case .weekly: "Grok Bot"
        case .onDemand: "On-demand"
        }
        amount = meters.first?.percent.map { "\($0)%" } ?? "—"
        state = report.freshness(now: now).label
        let times = Set(meters.map(\.resetText))
        if meters.count > 1, !stale, times.count == 1, let reset = times.first, reset != "—" {
            subtitle = "Resets in " + reset
        } else {
            subtitle = group == .monthly ? "Monthly" : group == .weekly ? "Weekly" : "Spend"
        }
        spoken = title + ". " + state + (stale ? ". Last known: " : ". ") + sources.map { $0.label + " " + $0.valueText }.joined(separator: ". ")
    }

    private var dial: some View {
        let size: CGFloat = compact ? 88 : 116
        let inset = min(compact ? 10 : 13, size * 0.25 / CGFloat(max(1, meters.count - 1)))
        return ZStack {
            ForEach(meters.indices, id: \.self) { index in
                UsageTrack(meter: meters[index], width: min(compact ? 7 : 10, inset * 0.72))
                    .padding(CGFloat(index) * inset)
            }
            Text(amount)
                .font(.system(size: compact ? 17 : 25, weight: .semibold, design: .rounded))
                .monospacedDigit().minimumScaleFactor(0.55)
                .frame(width: size - 24 - 2 * inset * CGFloat(max(0, meters.count - 1)))
        }.frame(width: size, height: size)
    }

    private func pace(_ meter: TrayMeter) -> some View {
        let gap = meter.gap ?? 0
        return Text(meter.signedGap)
            .font(.system(size: 11, weight: .semibold, design: .monospaced))
            .foregroundStyle(gap >= 15 ? Color.teal : gap < -5 ? .red : .secondary)
    }

    private var footer: some View {
        VStack(spacing: 2) {
            Divider().padding(.bottom, 2)
            if meters.count == 1, let meter = meters.first {
                HStack {
                    Text(provider == "grok" ? "Resets in" : "Expires in")
                    Spacer()
                    Text("Pace")
                }.font(.system(size: 10, weight: .medium)).foregroundStyle(.secondary)
                HStack {
                    Text(meter.window.outOfDate ? "—" : meter.resetText).monospacedDigit()
                    Spacer()
                    pace(meter)
                }
            } else {
                ForEach(meters.indices, id: \.self) { index in
                    let meter = meters[index]
                    HStack(spacing: 3) {
                        Text(meter.label.replacingOccurrences(of: "Cursor Models", with: "Grok").replacingOccurrences(of: " Models", with: "").replacingOccurrences(of: " usage", with: ""))
                            .foregroundStyle(.secondary).minimumScaleFactor(0.8)
                        Spacer(minLength: 0)
                        Text(meter.percent.map { "\($0)%" } ?? "—").monospacedDigit()
                        pace(meter)
                    }
                }
            }
        }.frame(minHeight: 49, alignment: .top)
    }

    private var accessibilityText: String {
        let readings = meters.map { meter in
            "\(meter.label) \(meter.resetText) pace \(meter.signedGap)"
        }
        return ([spoken] + readings).joined(separator: ". ")
    }

    private var header: some View {
        HStack(spacing: 5) {
            Image(nsImage: ProviderArtwork.image(for: provider, template: provider != "anthropic-api-credits", size: 16))
                .resizable().frame(width: 16, height: 16)
            Text(title).font(.system(size: compact ? 12 : 14, weight: .semibold)).truncationMode(.middle)
        }
    }

    var body: some View {
        VStack(spacing: 4) {
            header
            dial
            Text(state).fontWeight(.medium)
            Text(subtitle).minimumScaleFactor(0.85).foregroundStyle(.secondary).frame(height: 19)
            footer.frame(maxWidth: compact ? .infinity : 205)
        }
        .lineLimit(1).font(.system(size: 11))
        .padding(compact ? 8 : 12).frame(maxWidth: .infinity)
        .background(Color.primary.opacity(hovering ? 0.105 : 0.05), in: RoundedRectangle(cornerRadius: 12))
        .overlay(RoundedRectangle(cornerRadius: 12).stroke(Color.primary.opacity(0.1)))
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
        .help(spoken)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityText)
    }
}
