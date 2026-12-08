import SwiftUI
import RedlineMobileKit

struct RunsScreen: View {
    @Bindable var model: AppModel
    @State private var showingTasks = false
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if model.isDemo { Label("DEMO · Synthetic run history", systemImage: "flask").font(.caption).foregroundStyle(Palette.amber) }
                if let error = model.runsError { ErrorNotice(message: error) { Task { await model.refreshRuns() } } }
                if let error = model.readError { ErrorNotice(message: error) { Task { await model.retryMarkingRead() } } }
                if model.runsLoading { ProgressView("Loading runs…").frame(maxWidth: .infinity) }
                if let runs = model.runData?.runs {
                    if runs.isEmpty { ContentUnavailableView("No runs yet", systemImage: "terminal", description: Text("Runs appear here when your Mac starts a job.")) }
                    ForEach(runs) { run in
                        NavigationLink { RunDetail(model: model, run: run) } label: {
                            Panel {
                                VStack(alignment: .leading, spacing: 10) {
                                    HStack(alignment: .top) {
                                        Image(systemName: run.running ? "circle.dotted" : run.succeeded ? "checkmark.circle.fill" : "exclamationmark.circle.fill")
                                            .foregroundStyle(run.succeeded || run.running ? Palette.good : Palette.amber)
                                        Text(run.name).font(.headline)
                                        if run.unread == true { Text("NEW").font(.caption2.weight(.bold)).foregroundStyle(Palette.red).accessibilityIdentifier("unread-\(run.id)") }
                                        Spacer(minLength: 4)
                                        Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary)
                                    }
                                    if let meta = run.metaLabel { Text(meta).font(.caption).foregroundStyle(.secondary) }
                                    Text([run.state.capitalized, run.relativeLabel, run.durationLabel].joined(separator: " · ")).font(.caption).foregroundStyle(.secondary)
                                    if let summary = run.summary, !summary.isEmpty { Text(summary).font(.subheadline).foregroundStyle(.secondary).lineLimit(3) }
                                }
                            }
                        }.buttonStyle(.plain).accessibilityIdentifier("run-\(run.id)")
                    }
                }
            }.padding(20).frame(maxWidth: 800)
        }
        .frame(maxWidth: .infinity).background(Palette.background).navigationTitle("Runs")
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Menu("Run actions", systemImage: "ellipsis.circle") {
                    Button("Manage tasks") { showingTasks = true }
                    Button("Mark all read") { Task { await model.markRunsRead() } }
                        .disabled(model.markingRead || model.runsError != nil || model.runData?.runs.contains(where: { $0.unread == true }) != true)
                }.accessibilityIdentifier("run-actions")
            }
        }
        .sheet(isPresented: $showingTasks) { TaskManagerScreen(model: model) }
        .refreshable { await model.refreshRuns() }
        .task(id: model.tab) { if model.tab == .runs { await model.refreshRuns() } }
    }
}

private struct RunDetail: View {
    let model: AppModel
    let run: RunSummary
    @State private var stream = "stdout"
    @State private var logs: String?
    @State private var error: String?
    @State private var loading = false
    @State private var events: RunEventsView?
    @State private var eventsError: String?
    @State private var eventsLoading = false
    @State private var eventsRequest = UUID()
    @State private var logsRequest = UUID()
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                Text(run.state.capitalized + " · " + run.durationLabel).foregroundStyle(run.succeeded ? Palette.good : Palette.amber)
                if let summary = run.summary, !summary.isEmpty { Text(summary).font(.body) }
                if let failure = run.error, !failure.isEmpty { Text(failure).foregroundStyle(Palette.amber) }
                if let raw = run.pullRequestUrl, let url = URL(string: raw), url.scheme == "https" { Link("Open pull request", destination: url) }
                Panel {
                    VStack(alignment: .leading, spacing: 14) {
                        Text("Timeline").font(.headline)
                        if eventsLoading { ProgressView("Loading timeline…") }
                        if let error = eventsError { ErrorNotice(message: error) { Task { await loadEvents() } } }
                        if let events {
                            if events.events.isEmpty { Text("No timeline events have been recorded.").font(.subheadline).foregroundStyle(.secondary) }
                            ForEach(Array(events.events.enumerated()), id: \.offset) { _, event in
                                HStack(alignment: .top, spacing: 12) {
                                    Image(systemName: event.type.contains("failed") ? "exclamationmark.circle" : "circle.fill")
                                        .font(.caption).foregroundStyle(event.type.contains("failed") ? Palette.amber : Palette.good)
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(event.label.isEmpty ? event.type : event.label).font(.subheadline)
                                        if let offset = event.sinceStartLabel, !offset.isEmpty { Text("+\(offset)").font(.caption).foregroundStyle(.secondary) }
                                        if let at = DisplayTime.date(event.occurredAt), !(event.occurredAt ?? "").hasPrefix("0001") { Text(at, style: .time).font(.caption2).foregroundStyle(.secondary) }
                                    }
                                }
                            }
                        }
                    }.frame(maxWidth: .infinity, alignment: .leading)
                }.accessibilityIdentifier("run-timeline")
                if let error = model.readError { ErrorNotice(message: error) { Task { await model.retryMarkingRead() } } }
                Picker("Log stream", selection: $stream) { Text("Output").tag("stdout"); Text("Errors").tag("stderr") }.pickerStyle(.segmented)
                if loading { ProgressView("Loading logs…") }
                if let error { ErrorNotice(message: error) { Task { await load() } } }
                if let logs {
                    Panel {
                        Text(logs.isEmpty ? "No output in this stream." : logs).font(.system(.caption, design: .monospaced))
                            .textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading).accessibilityIdentifier("run-logs")
                    }
                }
            }.padding(20).frame(maxWidth: 900)
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .navigationTitle(run.name).navigationBarTitleDisplayMode(.inline)
        .task(id: stream) { await load() }
        .task(id: run.id) {
            await loadEvents()
            // The Mac only records reads for finished runs; mark one once it ends.
            while !Task.isCancelled && (model.runData?.runs.first { $0.id == run.id } ?? run).running {
                do { try await Task.sleep(for: .seconds(5)) } catch { return }
                await loadEvents(); await load()
            }
            if !Task.isCancelled { await model.markRunsRead(run: run.id) }
        }
        .refreshable { await loadEvents(); await load() }
    }
    private func load() async {
        guard let service = model.service else { return }
        let identity = model.generation, requested = stream, request = UUID()
        logsRequest = request
        loading = true; logs = nil; error = nil
        do {
            let result = try await service.logs(run: run.id, stream: requested)
            guard !Task.isCancelled, identity == model.generation, requested == stream, logsRequest == request else { return }
            logs = result; loading = false
        } catch {
            guard !Task.isCancelled, identity == model.generation, requested == stream, logsRequest == request else { return }
            self.error = error.localizedDescription; loading = false
        }
    }
    private func loadEvents() async {
        guard let service = model.service else { return }
        let identity = model.generation, request = UUID()
        eventsRequest = request; eventsLoading = true; eventsError = nil
        defer { if identity == model.generation && eventsRequest == request { eventsLoading = false } }
        do {
            let result = try await service.runEvents(run: run.id)
            guard !Task.isCancelled, identity == model.generation, eventsRequest == request else { return }
            events = result
        } catch {
            guard !Task.isCancelled, identity == model.generation, eventsRequest == request else { return }
            eventsError = error.localizedDescription
        }
    }
}
