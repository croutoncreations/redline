import SwiftUI
import RedlineMobileKit

struct CursorDetail: View {
    @Bindable var model: AppModel
    var initialGroupKey: String? = nil
    var body: some View {
        Group {
            if let cursor = model.usageData?.cursor {
                GrokDetailContent(cursor: cursor, stale: model.snapshotStale, initialGroupKey: initialGroupKey)
            } else {
                ContentUnavailableView("Grok usage unavailable", systemImage: "chart.pie", description: Text("Refresh to check the latest usage from your Mac."))
                    .navigationTitle("Grok usage")
            }
        }.refreshable { await model.refreshUsage() }
    }
}

private struct GrokDetailContent: View {
    let cursor: CursorUsage
    let stale: Bool
    @State private var selected: String
    private var old: Bool { stale || cursor.stale == true }
    private var groups: [CursorGroup] { (cursor.groups ?? []).filter { !$0.meters.isEmpty } }
    private var index: Int { groups.firstIndex { $0.key == selected } ?? 0 }
    private var group: CursorGroup? { groups.indices.contains(index) ? groups[index] : nil }
    init(cursor: CursorUsage, stale: Bool, initialGroupKey: String? = nil) {
        self.cursor = cursor; self.stale = stale
        _selected = State(initialValue: initialGroupKey ?? cursor.groups?.first?.key ?? "")
    }
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                if let group {
                    Text(group.grokTitle).font(.title2.weight(.bold))
                    Text([cursor.plan, group.windowName, old ? "Last received data" : cursor.state].compactMap { $0 }.joined(separator: " · ")).font(.subheadline).foregroundStyle(.secondary)
                    let limited = group.meters.filter(\.hasLimit)
                    if !limited.isEmpty {
                        Panel {
                            VStack(alignment: .leading, spacing: 16) {
                                GrokRingView(group: group, stale: old).frame(height: 220).frame(maxWidth: .infinity).accessibilityIdentifier("grok-detail-ring")
                                if limited.count > 1 { RingOrderLegend(meters: limited) }
                                if !old { PaceLegend() }
                            }
                        }
                    }
                    Panel {
                        VStack(alignment: .leading, spacing: 20) {
                            Text("Usage meters · same 0–100% scale").font(.headline)
                            ForEach(group.meters) { meter in
                                VStack(alignment: .leading, spacing: 8) {
                                    if meter.hasLimit {
                                        UsageMeter(label: meter.label, percent: meter.remainingPercent, elapsed: meter.elapsedPercent, stale: old)
                                        Text(meter.valueLabel).font(.caption).foregroundStyle(.secondary)
                                        GrokResetText(meter: meter, stale: old)
                                    } else {
                                        LabeledContent(meter.label, value: meter.valueLabel)
                                        Text("No allowance limit reported").font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                    ForEach(groups.filter { $0.key != group.key && !$0.meters.contains(where: \.hasLimit) }) { extra in
                        Panel {
                            VStack(alignment: .leading, spacing: 12) {
                                Text(extra.heading).font(.headline)
                                ForEach(extra.meters) { meter in LabeledContent(meter.label, value: meter.valueLabel) }
                            }
                        }
                    }
                } else { Text("Allowance not reported").foregroundStyle(.secondary) }
                if !(cursor.balances ?? []).isEmpty {
                    Panel {
                        VStack(alignment: .leading, spacing: 12) {
                            Text("Credits").font(.headline)
                            ForEach(Array((cursor.balances ?? []).enumerated()), id: \.offset) { _, balance in LabeledContent(balance.label, value: balance.valueLabel) }
                        }
                    }
                }
                ForEach(cursor.errors ?? [], id: \.self) { Text($0).font(.subheadline).foregroundStyle(Palette.amber) }
                if cursor.note != nil || !(cursor.notReported ?? []).isEmpty {
                    Panel {
                        VStack(alignment: .leading, spacing: 10) {
                            Text("About this usage").font(.headline)
                            if let note = cursor.note { Text(note).font(.subheadline).foregroundStyle(.secondary) }
                            if !(cursor.notReported ?? []).isEmpty { Text("Not reported: " + (cursor.notReported ?? []).joined(separator: ", ")).font(.caption).foregroundStyle(.secondary) }
                        }
                    }
                }
                if let updated = cursor.updatedLabel { Text(updated).font(.caption).foregroundStyle(.secondary) }
            }.padding(20).frame(maxWidth: 700)
        }
        .frame(maxWidth: .infinity).background(Palette.background).navigationTitle("Grok usage").navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if groups.count > 1 {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button("Previous group", systemImage: "chevron.left") { if index > 0 { selected = groups[index - 1].key } }
                        .labelStyle(.iconOnly).disabled(index == 0).accessibilityIdentifier("grok-previous-group")
                    Text("\(index + 1) of \(groups.count)").font(.caption).foregroundStyle(.secondary)
                    Button("Next group", systemImage: "chevron.right") { if index + 1 < groups.count { selected = groups[index + 1].key } }
                        .labelStyle(.iconOnly).disabled(index >= groups.count - 1).accessibilityIdentifier("grok-next-group")
                }
            }
        }
        .onChange(of: groups.map(\.key)) { _, keys in if !keys.contains(selected) { selected = keys.first ?? "" } }
    }
}
