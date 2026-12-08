import SwiftUI
import RedlineMobileKit

struct GrokUsageCards: View {
    @Bindable var model: AppModel
    let usage: CursorUsage
    let stale: Bool
    let classic: Bool
    @Environment(\.dynamicTypeSize) private var typeSize
    private var old: Bool { stale || usage.stale == true }
    private var groups: [CursorGroup] { (usage.groups ?? []).filter { !$0.meters.isEmpty } }
    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            LazyVGrid(columns: typeSize.isAccessibilitySize ? [GridItem(.flexible())] : [GridItem(.adaptive(minimum: 300), spacing: 12)], spacing: 12) {
                ForEach(groups) { group in
                    NavigationLink { CursorDetail(model: model, initialGroupKey: group.key) } label: {
                        GrokGroupCard(group: group, usage: usage, old: old, classic: classic)
                    }.buttonStyle(.plain).accessibilityIdentifier("grok-card-\(group.key)")
                        .accessibilityLabel(readout(group))
                        .accessibilityHint("Open Grok usage details")
                }
            }
            if groups.isEmpty {
                NavigationLink { CursorDetail(model: model) } label: {
                    Panel {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("Grok").font(.headline)
                            Text(old ? "Last received" : usage.state).font(.subheadline).foregroundStyle(.secondary)
                            Text("Allowance not reported").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }.buttonStyle(.plain).accessibilityIdentifier("grok-card-unavailable")
            }
            if !(usage.balances ?? []).isEmpty {
                Panel {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(Array((usage.balances ?? []).enumerated()), id: \.offset) { _, balance in
                            LabeledContent(balance.label, value: balance.valueLabel)
                        }
                    }.font(.subheadline)
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                if let note = usage.note, !note.isEmpty { Text(note).foregroundStyle(.secondary) }
                ForEach(usage.errors ?? [], id: \.self) { Text($0).foregroundStyle(Palette.amber) }
                if !(usage.notReported ?? []).isEmpty { Text("Not reported: " + (usage.notReported ?? []).joined(separator: ", ")).foregroundStyle(.secondary) }
                if let updated = usage.updatedLabel { Text(updated).foregroundStyle(.secondary) }
            }.font(.caption)
        }
    }
    private func readout(_ group: CursorGroup) -> String {
        let state = old ? "Last received, out of date" : usage.state
        let meters: [String] = group.meters.map { meter in
            let quota = meter.hasLimit ? "\(meter.remainingPercent) percent left. " : ""
            return meter.label + ", " + quota + meter.valueLabel
        }
        return group.heading + ". " + state + ". " + meters.joined(separator: ". ")
    }

}

private struct GrokGroupCard: View {
    let group: CursorGroup
    let usage: CursorUsage
    let old: Bool
    let classic: Bool
    private var limited: [CursorMeter] { group.meters.filter(\.hasLimit) }
    var body: some View {
        Panel {
            VStack(alignment: .leading, spacing: 16) {
                VStack(alignment: .leading, spacing: 5) {
                    Text(group.grokTitle).font(.headline)
                    Text([usage.plan, group.windowName, old ? "Last received" : usage.state].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                        .font(.caption).foregroundStyle(old ? Color.secondary : usage.errors?.isEmpty == false ? Palette.amber : Palette.good)
                }
                if !classic, !limited.isEmpty {
                    GrokRingView(group: group, stale: old).frame(height: limited.count > 2 ? 164 : 148).frame(maxWidth: .infinity)
                    if limited.count > 1 { RingOrderLegend(meters: limited) }
                }
                ForEach(group.meters) { meter in
                    if meter.hasLimit {
                        if classic {
                            UsageMeter(label: meter.label, percent: meter.remainingPercent, elapsed: meter.elapsedPercent, stale: old)
                        } else {
                            VStack(alignment: .leading, spacing: 5) {
                                HStack {
                                    Text(meter.label).font(.subheadline)
                                    Spacer()
                                    Text("\(meter.remainingPercent)% left").font(.subheadline.monospacedDigit().weight(.semibold))
                                }
                                if !old {
                                    let gap = PaceGap.calculate(remaining: meter.remainingPercent, elapsed: meter.elapsedPercent)
                                    Text(gap.label).font(.caption).foregroundStyle(Palette.pace(gap))
                                }
                            }
                        }
                    } else {
                        LabeledContent(meter.label, value: meter.valueLabel).font(.subheadline)
                    }
                }
                if let first = limited.first { GrokResetText(meter: first, stale: old) }
            }
        }
    }
}

extension CursorGroup {
    var grokTitle: String { key == "monthly" ? "Grok models" : meters.count == 1 ? meters[0].label : heading }
    var windowName: String { key == "monthly" ? "Monthly" : key == "weekly" ? "Weekly" : heading }
}

struct GrokRingView: View {
    let group: CursorGroup
    let stale: Bool
    private var meters: [CursorMeter] { Array(group.meters.filter(\.hasLimit).prefix(3)) }
    var body: some View {
        GeometryReader { geometry in
            let side = min(geometry.size.width, geometry.size.height)
            let stroke = side * (meters.count > 2 ? 0.045 : meters.count > 1 ? 0.06 : 0.085)
            ZStack {
                ForEach(Array(meters.enumerated()), id: \.element.id) { index, meter in
                    PaceArc(remaining: meter.remainingPercent, elapsed: meter.elapsedPercent, stale: stale, color: Palette.allowance(meter.remainingPercent), strokeWidth: stroke)
                        .padding(CGFloat(index) * (stroke + side * 0.025))
                }
                VStack(spacing: 3) {
                    Text(meters.first.map { "\(min(100, max(0, $0.remainingPercent)))%" } ?? "—")
                        .font(.system(size: side * 0.19, weight: .bold, design: .rounded)).minimumScaleFactor(0.5).lineLimit(1)
                    Text(stale ? "last known" : group.windowName.lowercased())
                        .font(.system(size: max(9, side * 0.08))).foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.6)
                }.padding(side * 0.27)
            }.frame(width: side, height: side).position(x: geometry.size.width / 2, y: geometry.size.height / 2)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(meters.count) allowance \(meters.count == 1 ? "ring" : "rings"), outside in: " + meters.map { "\($0.label), \($0.remainingPercent) percent left" }.joined(separator: ". ") + (stale ? ". Last known, out of date" : ""))
        .accessibilityValue("\(meters.count) \(meters.count == 1 ? "layer" : "layers")")
    }
}

struct RingOrderLegend: View {
    let meters: [CursorMeter]
    var body: some View {
        Text("Rings from the outside in: " + meters.prefix(3).map(\.label).joined(separator: ", "))
            .font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
    }
}

struct GrokResetText: View {
    let meter: CursorMeter
    let stale: Bool
    var body: some View {
        if !stale, let date = DisplayTime.date(meter.resetsAt) {
            TimelineView(.periodic(from: .now, by: 60)) { context in
                if date > context.date {
                    HStack(spacing: 3) { Text("Resets in"); Text(date, style: .relative) }
                } else { Text("Awaiting reset update") }
            }.font(.caption).foregroundStyle(.secondary)
        }
    }
}
