import SwiftUI
import RedlineMobileKit

struct QueueScreen: View {
    @Bindable var model: AppModel
    @State private var confirming: (candidate: QueueCandidate, account: String)?
    @State private var showingTasks = false
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                if model.isDemo { Label("DEMO · Jobs are simulated", systemImage: "flask").font(.caption).foregroundStyle(Palette.amber) }
                SchedulingBanner(model: model)
                if let accounts = model.usageData?.queueAccounts, !accounts.isEmpty {
                    Picker("Account", selection: $model.selectedAccount) {
                        ForEach(accounts) { account in Text(account.name + " · " + account.providerName).tag(account.id) }
                    }.pickerStyle(.menu).accessibilityIdentifier("queue-account")
                } else { Text("Connect to an account to see its queue.").foregroundStyle(.secondary) }
                if let error = model.queueError { ErrorNotice(message: error) { Task { await model.refreshQueue() } } }
                if model.queueLoading { ProgressView("Loading queue…").frame(maxWidth: .infinity) }
                if let queue = model.queueData, queue.providerAccountId == model.selectedAccount {
                    if queue.snapshotStale == true {
                        Label("Queue snapshot is stale. Refresh before running a job.", systemImage: "clock").foregroundStyle(Palette.amber)
                    }
                    if let reason = queue.providerReason, !reason.isEmpty {
                        Panel { Text(reason).font(.subheadline).foregroundStyle(.secondary) }
                    }
                    if queue.candidates.isEmpty { ContentUnavailableView("Queue is clear", systemImage: "checkmark.circle", description: Text("No jobs are queued for this account. Create your first job on your Mac or check disabled jobs in Manage tasks.")) }
                    ForEach(queue.candidates) { candidate in
                        Panel {
                            VStack(alignment: .leading, spacing: 12) {
                                HStack {
                                    Text(candidate.name).font(.headline)
                                    Spacer()
                                    if candidate.isNextUp == true && candidate.eligible && queue.snapshotStale == false && !model.snapshotStale { Text("NEXT UP").font(.caption2.weight(.bold)).foregroundStyle(Palette.good) }
                                }
                                Text(candidate.reason ?? (candidate.eligible ? "Ready" : "Waiting")).font(.subheadline).foregroundStyle(.secondary)
                                Button(model.isDemo ? "Simulate run" : "Run now") { confirming = (candidate, queue.providerAccountId) }
                                    .buttonStyle(.bordered)
                                    .disabled(!queue.canDispatch(task: candidate.taskId) || model.queueLoading || model.actionBusy || model.queueError != nil || model.snapshotStale)
                                    .accessibilityIdentifier("dispatch-\(candidate.taskId)")
                            }
                        }
                    }
                    if let sampled = queue.snapshotLabel { Text(sampled).font(.caption).foregroundStyle(.secondary) }
                }
            }.padding(20).frame(maxWidth: 800)
        }
        .frame(maxWidth: .infinity).background(Palette.background).navigationTitle("Queue")
        .toolbar { ToolbarItem(placement: .topBarLeading) { Button("Manage tasks") { showingTasks = true }.accessibilityIdentifier("manage-tasks") } }
        .sheet(isPresented: $showingTasks) { TaskManagerScreen(model: model) }
        .onChange(of: model.closeSheets) { showingTasks = false }
        .refreshable { await model.refreshUsage(); await model.refreshQueue() }
        .task(id: model.selectedAccount + model.tab.rawValue) { if model.tab == .queue { await model.refreshQueue() } }
        .confirmationDialog(model.isDemo ? "Simulate this run?" : "Run this task on your Mac?", isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }), titleVisibility: .visible) {
            if let pending = confirming {
                Button(model.isDemo ? "Simulate run" : "Run now") { confirming = nil; Task { await model.dispatch(pending.candidate, account: pending.account) } }
            }
            Button("Cancel", role: .cancel) { confirming = nil }
        } message: { Text(confirming?.candidate.name ?? "") }
    }
}
