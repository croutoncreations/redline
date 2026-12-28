import SwiftUI
import RedlineMobileKit

struct GrokUsageCards: View {
    @Bindable var model: AppModel
    let usage: CursorUsage
    let stale: Bool
    @Environment(\.dynamicTypeSize) private var typeSize
    private var old: Bool { stale || usage.stale == true }
    private var groups: [CursorGroup] { (usage.groups ?? []).filter { !$0.meters.isEmpty } }
    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            LazyVGrid(columns: typeSize.isAccessibilitySize ? [GridItem(.flexible())] : [GridItem(.adaptive(minimum: 300), spacing: 12)], spacing: 12) {
                ForEach(groups) { group in
                    NavigationLink { CursorDetail(model: model, initialGroupKey: group.key) } label: {
                        GrokGroupCard(group: group, usage: usage, old: old)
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
    private var limited: [CursorMeter] { group.meters.filter(\.hasLimit) }
    var body: some View {
        Panel {
            VStack(alignment: .leading, spacing: 16) {
                VStack(alignment: .leading, spacing: 5) {
                    Text(cursorGroupTitle(group)).font(.headline)
                    Text([usage.plan, group.windowName, old ? "Last received" : usage.state].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                        .font(.caption).foregroundStyle(old ? Color.secondary : usage.errors?.isEmpty == false ? Palette.amber : Palette.good)
                }
                ForEach(group.meters) { meter in
                    if meter.hasLimit {
                        UsageMeter(label: meter.label, percent: meter.remainingPercent, elapsed: meter.elapsedPercent, stale: old)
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
    var windowName: String { key == "monthly" ? "Monthly" : key == "weekly" ? "Weekly" : heading }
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
