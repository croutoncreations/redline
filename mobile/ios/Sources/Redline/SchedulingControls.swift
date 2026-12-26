import SwiftUI
import RedlineCore
import RedlineMobileKit

extension CoreService: SchedulingService {
    func setScheduling(_ enabled: Bool) throws {
        try Task.checkCancellation()
        do { try client.setScheduling(enabled) }
        catch { throw CoreFailure(error as NSError) }
    }
}

struct SchedulingSettings: View {
    let model: AppModel
    var body: some View {
        if model.supportsScheduling {
            Section("Automatic scheduling") {
                SchedulingWarning(model: model)
                if model.usageData?.schedulingEnabled == true {
                    SchedulingButton(model: model, enable: false)
                } else {
                    Text("Off · Enable from Usage after reviewing the queue.")
                }
            }
        }
    }
}

struct SchedulingBanner: View {
    let model: AppModel
    var body: some View {
        if model.supportsScheduling {
            SchedulingWarning(model: model)
            if model.usageData?.schedulingEnabled == false {
                Panel {
                    VStack(alignment: .leading, spacing: 8) {
                        Label("Scheduling is off", systemImage: "pause.circle").font(.headline).foregroundStyle(Palette.amber)
                        Text("Queued jobs won’t start automatically, even when capacity is available.").font(.subheadline)
                        SchedulingButton(model: model, enable: true).buttonStyle(.bordered)
                    }
                }
            }
        }
    }
}

private struct SchedulingWarning: View {
    let model: AppModel
    var body: some View {
        if model.schedulingUnconfirmed {
            ErrorNotice(message: "Scheduling change unconfirmed. Check the current setting and your Mac’s configuration.") {
                Task { await model.checkScheduling() }
            }
        }
    }
}

private struct SchedulingButton: View {
    let model: AppModel
    let enable: Bool
    @State private var confirming = false
    var body: some View {
        let title = enable ? "Enable automatic scheduling" : "Disable automatic scheduling"
        Button(title) { confirming = true }
            .accessibilityIdentifier(enable ? "enable-scheduling" : "disable-scheduling")
            .disabled(!model.canSetScheduling(enable))
            .confirmationDialog(title + "?", isPresented: $confirming, titleVisibility: .visible) {
                Button(enable ? "Enable" : "Disable") { Task { await model.setScheduling(enable) } }
                Button("Cancel", role: .cancel) {}
            } message: {
                if model.isDemo { Text("This changes only the simulated queue. No jobs will run.") }
                else if enable { Text("All eligible jobs across all accounts on your Mac can start immediately.") }
                else { Text("Queued jobs will wait. Active runs will continue.") }
            }
    }
}
