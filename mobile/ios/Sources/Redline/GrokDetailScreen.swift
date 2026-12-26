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

/// A Grok (Cursor) tile's detail, as on Android: the tile's rings large, each meter as a
/// bar on the shared scale, then what the tiles leave out (on-demand spend, credits,
/// what is not reported). Usage only: Cursor has no actions.
private struct GrokDetailContent: View {
    let cursor: CursorUsage
    let stale: Bool
    @State private var selected: String
    private var old: Bool { stale || cursor.stale == true }
    private var tiles: [CursorTile] { cursorTiles(cursor) }
    private var index: Int { tiles.firstIndex { $0.key == selected } ?? 0 }
    private func step(_ delta: Int) {
        let list = tiles
        guard let at = list.firstIndex(where: { $0.key == selected }), list.indices.contains(at + delta) else { return }
        selected = list[at + delta].key
    }
    init(cursor: CursorUsage, stale: Bool, initialGroupKey: String? = nil) {
        self.cursor = cursor; self.stale = stale
        _selected = State(initialValue: initialGroupKey ?? cursorTiles(cursor).first?.key ?? "")
    }
    var body: some View {
        ScrollView {
            TimelineView(.periodic(from: .now, by: 60)) { context in
                VStack(alignment: .leading, spacing: 12) { content(now: context.date) }.padding(.horizontal, 14).padding(.bottom, 20).frame(maxWidth: 700)
            }
        }
        .frame(maxWidth: .infinity).background(Palette.background).navigationTitle("Grok usage").navigationBarTitleDisplayMode(.inline)
        .toolbar {
            CapacityPager(title: "Grok", index: index, count: tiles.count,
                          previous: { step(-1) }, next: { step(1) }, idPrefix: "grok")
        }
        .onChange(of: tiles.map(\.key)) { _, keys in if !keys.contains(selected) { selected = keys.first ?? "" } }
    }
    @ViewBuilder private func content(now: Date) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(tiles.indices.contains(index) ? tiles[index].title : "Grok").scaledFont(24, .bold).foregroundStyle(Palette.textPrimary)
            HStack(spacing: 8) {
                if let plan = cursor.plan, !plan.isEmpty { PlanChip(plan: plan) }
                Text(old ? "Last received data" : cursor.state).scaledFont(12).foregroundStyle(old ? Palette.textMuted : cursorToneColor(cursor))
            }
            if let updated = cursor.updatedLabel, !updated.isEmpty { Text(updated).scaledFont(12).foregroundStyle(Palette.textMuted) }
            ForEach(cursor.errors ?? [], id: \.self) { Text($0).scaledFont(13).foregroundStyle(Palette.red) }
        }
        if tiles.indices.contains(index) {
            let tile = tiles[index]
            let limited = tile.group.meters.filter(\.hasLimit)
            let windows = limited.compactMap { cursorWindow($0, stale: old, now: now) }
            DetailCard(border: (cursor.errors ?? []).isEmpty ? Palette.line : Palette.red.opacity(0.55)) {
                GrokRing(heading: tile.group.heading, windows: windows, size: 196).frame(maxWidth: .infinity)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("Grok, \(tile.title). " + zip(limited, windows).map { windowSentence($0.label, $1) }.joined(separator: ". "))
                    .accessibilityValue("\(windows.count) \(windows.count == 1 ? "layer" : "layers")")
                    .accessibilityIdentifier("grok-detail-ring")
                if limited.count > 1 {
                    Text("Rings from the outside in: " + limited.prefix(3).map(\.label).joined(separator: ", "))
                        .scaledFont(11).foregroundStyle(Palette.textMuted).multilineTextAlignment(.center).frame(maxWidth: .infinity).padding(.top, 10)
                }
            }
            DetailCard {
                HStack {
                    Eyebrow(tile.group.heading.isEmpty ? "Usage" : tile.group.heading)
                    Spacer()
                    Text("same 0–100% scale").scaledFont(11).foregroundStyle(Palette.textMuted)
                }
                VStack(alignment: .leading, spacing: 16) {
                    ForEach(tile.group.meters) { meter in
                        if let window = cursorWindow(meter, stale: old, now: now) {
                            DetailMeter(label: meter.label, window: window, resetsAt: meter.resetsAt, glyph: nil, indent: false)
                        } else {
                            // No limit: the spend as reported, never a bar.
                            VStack(alignment: .leading, spacing: 0) {
                                KeyValue(key: meter.label, value: meter.valueLabel.isEmpty ? "—" : meter.valueLabel)
                                Text(cursorMeterDetail(meter, now: now)).scaledFont(12).foregroundStyle(Palette.textMuted)
                            }
                        }
                    }
                }.padding(.top, 12)
            }
        } else { Text("Allowance not reported").foregroundStyle(Palette.textMuted) }
        // What no tile shows: groups without a limit (on-demand spend) and the credit balances.
        let others = (cursor.groups ?? []).filter { group in !tiles.contains { $0.key == group.key } && !group.meters.isEmpty }
        let balances = cursor.balances ?? []
        if !others.isEmpty || !balances.isEmpty {
            DetailCard {
                ForEach(Array(others.enumerated()), id: \.offset) { i, group in
                    Eyebrow(group.heading).padding(.top, i > 0 ? 12 : 0)
                    ForEach(group.meters) { meter in
                        KeyValue(key: (old ? "Last known " : "") + meter.label, value: meter.valueLabel.isEmpty ? "—" : meter.valueLabel)
                        Text(cursorMeterDetail(meter, now: now)).scaledFont(12).foregroundStyle(Palette.textMuted)
                    }
                }
                if !balances.isEmpty {
                    Eyebrow("Credits").padding(.top, others.isEmpty ? 0 : 12)
                    ForEach(Array(balances.enumerated()), id: \.offset) { _, balance in
                        KeyValue(key: (old ? "Last known " : "") + balance.label, value: balance.valueLabel)
                        let expires = formatResetAt(balance.nextExpiresAt, now: now)
                        if !expires.isEmpty { Text("Next expires \(expires)").scaledFont(12).foregroundStyle(Palette.textMuted) }
                    }
                }
            }
        }
        if !(cursor.note ?? "").isEmpty || !(cursor.notReported ?? []).isEmpty {
            DetailCard {
                Eyebrow("About this card")
                if let note = cursor.note, !note.isEmpty { Text(note).scaledFont(13).foregroundStyle(Palette.textMuted).padding(.top, 8) }
                if !(cursor.notReported ?? []).isEmpty {
                    Text("Not reported: " + (cursor.notReported ?? []).joined(separator: ", ")).scaledFont(12).foregroundStyle(Palette.textMuted).padding(.top, 8)
                }
            }
        }
    }
}
