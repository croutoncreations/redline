import SwiftUI
import RedlineMobileKit

struct TaskManagerScreen: View {
    @Bindable var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var pending: TaskSummary?
    @State private var dispatching = false
    @State private var resultMessage: String?
    private var unavailable: Bool { model.tasksLoading || model.tasksError != nil || model.actionBusy || model.hostedDemoExpired }
    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    Text("Enabling a task lets the scheduler consider it again. Running it now still respects capacity checks.").font(.subheadline).foregroundStyle(.secondary)
                    if model.isDemo { Label("DEMO · Tasks and runs are simulated", systemImage: "flask").font(.caption).foregroundStyle(Palette.amber) }
                    if model.tasksLoading { ProgressView("Loading tasks…") }
                    if let error = model.tasksError { ErrorNotice(message: error) { Task { await model.refreshTasks() } } }
                    if let tasks = model.taskData?.tasks {
                        if tasks.isEmpty { ContentUnavailableView("No tasks", systemImage: "checklist", description: Text("Create tasks on your Mac to manage them here.")) }
                        ForEach(tasks.sorted { $0.canDispatch && !$1.canDispatch }) { task in
                            Panel {
                                VStack(alignment: .leading, spacing: 12) {
                                    Text(task.name.isEmpty ? task.id : task.name).font(.headline)
                                    Text([task.type.replacingOccurrences(of: "_", with: " "), task.state, task.enabled ? "Enabled" : "Disabled"].joined(separator: " · "))
                                        .font(.caption).foregroundStyle(.secondary).accessibilityIdentifier("task-state-\(task.id)")
                                    HStack {
                                        Button(task.enabled ? "Disable" : "Enable") { dispatching = false; pending = task }
                                            .accessibilityIdentifier("task-toggle-\(task.id)")
                                        if task.canDispatch {
                                            Button(model.isDemo ? "Simulate run" : "Run now") { dispatching = true; pending = task }
                                                .accessibilityIdentifier("task-dispatch-\(task.id)").disabled(model.snapshotStale)
                                        }
                                    }.buttonStyle(.bordered).disabled(unavailable)
                                }
                            }
                        }
                    }
                }.padding(20).frame(maxWidth: 800)
            }.frame(maxWidth: .infinity).background(Palette.background)
            .navigationTitle("Tasks").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            .task { await model.refreshTasks() }
            .refreshable { await model.refreshUsage(); await model.refreshTasks() }
            .alert("Redline", isPresented: Binding(get: { resultMessage != nil }, set: { if !$0 { resultMessage = nil } })) {
                Button("OK") { resultMessage = nil }
            } message: { Text(resultMessage ?? "") }
            .confirmationDialog(dispatching ? (model.isDemo ? "Simulate this run?" : "Run this task on your Mac?") : (pending?.enabled == true ? "Disable this task?" : "Enable this task?"),
                                isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }), titleVisibility: .visible) {
                if let task = pending {
                    Button(dispatching ? (model.isDemo ? "Simulate run" : "Run now") : (task.enabled ? "Disable task" : "Enable task")) {
                        let shouldDispatch = dispatching; pending = nil
                        Task { if shouldDispatch { resultMessage = await model.dispatch(task: task.id, announce: false) } else { await model.setTaskEnabled(task) } }
                    }
                }
                Button("Cancel", role: .cancel) { pending = nil }
            } message: {
                Text((pending?.name ?? "") + (dispatching ? "" : pending?.enabled == true ? "\n\nDisables future scheduling. A job already running may still finish." : "\n\nLets the scheduler consider this task again."))
            }
        }
    }
}
