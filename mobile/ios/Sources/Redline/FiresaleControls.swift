import SwiftUI
import RedlineMobileKit

struct FiresaleControls: View {
    @Bindable var model: AppModel
    let account: String
    @State private var presentingStart = false
    @State private var confirmingStop = false
    var body: some View {
        if model.isHostedDemo {
            Text("Firesale controls are unavailable in the hosted demo.").font(.caption).foregroundStyle(.secondary)
        } else if model.firesaleData != nil || model.firesalesError != nil {
            Panel {
                VStack(alignment: .leading, spacing: 12) {
                    Text("Firesale").font(.headline)
                    Text("Runs queued firesale work now. Pauses, budgets and the 5-hour reserve still apply.").font(.caption).foregroundStyle(.secondary)
                    if let error = model.firesalesError { ErrorNotice(message: error) { Task { await model.refreshFiresales() } } }
                    TimelineView(.periodic(from: .now, by: 1)) { context in
                        if let sale = model.firesaleData?.active(account: account, now: context.date) {
                            Label(model.snapshotStale || model.firesalesError != nil ? "Last reported firesale" : "Firesale on", systemImage: "flame.fill").foregroundStyle(Palette.amber).accessibilityIdentifier("firesale-active")
                            if let deadline = DisplayTime.date(sale.deadline) {
                                Text("Until \(deadline.formatted(date: .abbreviated, time: .shortened))").font(.caption)
                            } else { Text("Refresh to check the end time.").font(.caption) }
                            Button(model.isDemo ? "Stop simulated firesale" : "Stop firesale", role: .destructive) { confirmingStop = true }
                                .disabled(!model.firesaleActionsAvailable).accessibilityIdentifier("firesale-stop")
                        } else if let eligible = model.firesaleData?.eligible.first(where: { $0.account == account }) {
                            if let reason = eligible.reasonUnavailable { Text(reason).font(.caption).foregroundStyle(Palette.amber) }
                            else {
                                Button(model.isDemo ? "Simulate firesale" : "Start firesale") { presentingStart = true }
                                    .buttonStyle(.bordered).disabled(!model.firesaleActionsAvailable)
                                    .accessibilityIdentifier("firesale-start")
                            }
                        } else { Text("This account is not eligible for a firesale.").font(.caption).foregroundStyle(.secondary) }
                    }
                }
            }
            .sheet(isPresented: $presentingStart) { FiresaleSheet(model: model, account: account) }
            .onChange(of: model.closeSheets) { presentingStart = false }
            .confirmationDialog("Stop this firesale?", isPresented: $confirmingStop, titleVisibility: .visible) {
                Button("Stop firesale", role: .destructive) { Task { await model.stopFiresale(account: account) } }
            } message: { Text("Stops firesale scheduling for this account. A job already running may still finish.") }
        }
    }
}

private struct FiresaleSheet: View {
    @Bindable var model: AppModel
    let account: String
    @State private var duration = FiresaleDuration.fifteenMinutes
    @Environment(\.dismiss) private var dismiss
    private var eligible: FiresaleAccount? { model.firesaleData?.eligible.first { $0.account == account } }
    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text(eligible?.label ?? account).font(.headline)
                    Text(model.isDemo ? "All work is simulated. No agent will run or allowance be consumed." : "Runs queued firesale work now. Pauses, budgets and the 5-hour reserve still apply.")
                        .font(.subheadline).foregroundStyle(.secondary)
                }
                Section("Duration") {
                    ForEach(FiresaleDuration.allCases) { choice in
                        Button { duration = choice } label: {
                            HStack { Text(choice.label); Spacer(); if duration == choice { Image(systemName: "checkmark") } }
                        }
                        .disabled(model.actionBusy || eligible?.allows(choice) != true)
                        .accessibilityIdentifier("firesale-duration-\(choice.rawValue)")
                    }
                    if eligible?.allows(.weeklyReset) != true { Text("Until weekly reset requires a known future reset time.").font(.caption).foregroundStyle(.secondary) }
                }
                if let reason = eligible?.reasonUnavailable { Section { Text(reason).foregroundStyle(Palette.amber) } }
                if let error = model.firesalesError { Section { ErrorNotice(message: error) { Task { await model.refreshFiresales() } } } }
                Section {
                    Button(model.actionBusy ? "Starting…" : model.isDemo ? "Start simulated firesale" : "Start firesale") {
                        Task { if await model.startFiresale(account: account, duration: duration) { dismiss() } }
                    }
                    .disabled(!model.firesaleActionsAvailable || model.firesaleData?.canStart(account: account, duration: duration) != true)
                    .accessibilityIdentifier("firesale-confirm")
                }
            }
            .navigationTitle("Start firesale").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(model.actionBusy) } }
            .interactiveDismissDisabled(model.actionBusy)
        }
    }
}

struct FiresaleMarker: View {
    let view: FiresalesView?
    let account: String
    let stale: Bool
    var body: some View {
        TimelineView(.periodic(from: .now, by: 30)) { context in
            if view?.active(account: account, now: context.date) != nil {
                Label(stale ? "Last reported firesale" : "Firesale on", systemImage: "flame.fill").font(.caption).foregroundStyle(Palette.amber)
            }
        }
    }
}
