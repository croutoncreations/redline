import StoreKit
import SwiftUI
import RedlineMobileKit

struct RunsScreen: View {
    @Bindable var model: AppModel
    let showingSettings: Bool
    @Environment(\.requestReview) private var requestReview
    @Environment(\.scenePhase) private var phase
    @GestureState private var dragging = false
    @State private var showingTasks = false

    private var canRequestReview: Bool {
        model.reviewReady && phase == .active && model.tab == .runs && !dragging
            && !showingSettings && !showingTasks && model.actionMessage == nil
            && !model.actionBusy && !model.markingRead && !model.runsLoading
            && !model.snapshotStale && model.runsError == nil && model.readError == nil
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if model.isDemo { Label("DEMO · Synthetic run history", systemImage: "flask").font(.caption).foregroundStyle(Palette.amber) }
                if let error = model.runsError { ErrorNotice(message: error) { Task { await model.refreshRuns() } } }
                if let error = model.readError { ErrorNotice(message: error) { Task { await model.retryMarkingRead() } } }
                if model.runsLoading { ProgressView("Loading runs…").frame(maxWidth: .infinity) }
                if let history = model.runData {
                    let runs = history.runs
                    if !runs.isEmpty { Text(history.countsLabel).font(.subheadline).foregroundStyle(.secondary) }
                    if runs.isEmpty { ContentUnavailableView("No runs yet", systemImage: "terminal", description: Text("Runs appear here when your Mac starts a job.")) }
                    ForEach(runs) { run in
                        NavigationLink { RunDetail(model: model, initialRun: run) } label: {
                            Panel {
                                VStack(alignment: .leading, spacing: 10) {
                                    HStack(alignment: .top) {
                                        Image(systemName: run.status.symbol).foregroundStyle(Palette.tone(run.status.tone))
                                        Text(run.displayName).font(.headline)
                                        if run.unread == true { Text("NEW").font(.caption2.weight(.bold)).foregroundStyle(Palette.red).accessibilityIdentifier("unread-\(run.id)") }
                                        Spacer(minLength: 4)
                                        Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary)
                                    }
                                    if let meta = run.metaLabel { Text(meta).font(.caption).foregroundStyle(.secondary) }
                                    RunStatusLine(run: run)
                                    if let summary = run.summary, !summary.isEmpty { Text(summary).font(.subheadline).foregroundStyle(.secondary).lineLimit(3) }
                                    if let reason = run.error, !reason.isEmpty { Text(reason).font(.subheadline).foregroundStyle(Palette.tone(run.status.tone)).lineLimit(2) }
                                    if run.pullRequestLink != nil { Label("Pull request", systemImage: "link").font(.caption) }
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
        .onChange(of: model.closeSheets) { showingTasks = false }
        .simultaneousGesture(DragGesture().updating($dragging) { _, state, _ in state = true })
        // SwiftUI cancels this delay when navigating to a run or leaving this tab.
        .task(id: canRequestReview) {
            guard canRequestReview else { return }
            do { try await Task.sleep(for: .seconds(5)) } catch { return }
            guard !Task.isCancelled, canRequestReview, model.claimReview() else { return }
            requestReview()
        }
        .refreshable { await model.refreshRuns() }
        .task(id: model.tab) { if model.tab == .runs { await model.refreshRuns() } }
    }
}

private extension RunStatus {
    var symbol: String {
        switch self {
        case .running: "circle.dotted"
        case .waiting: "pause.circle.fill"
        case .succeeded: "checkmark.circle.fill"
        case .failed: "exclamationmark.circle.fill"
        }
    }
}

private extension RunSummary {
    var pullRequestLink: URL? {
        guard let raw = pullRequestUrl, let url = URL(string: raw), url.scheme == "https", url.host != nil else { return nil }
        return url
    }
}

private struct RunStatusLine: View {
    let run: RunSummary
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(run.status.label).font(.subheadline.bold()).foregroundStyle(Palette.tone(run.status.tone))
            Text([run.shortId, run.durationLabel, run.relativeLabel].compactMap { $0 }.joined(separator: " · "))
                .font(.caption).foregroundStyle(.secondary)
        }
    }
}

private struct RunDetail: View {
    let model: AppModel
    let initialRun: RunSummary
    private var run: RunSummary { model.runData?.runs.first { $0.id == initialRun.id } ?? initialRun }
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
                RunStatusLine(run: run)
                if let meta = run.metaLabel, !meta.isEmpty { Text(meta).font(.subheadline).foregroundStyle(.secondary) }
                if let summary = run.summary, !summary.isEmpty { Text(summary).font(.body) }
                if let reason = run.error, !reason.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(run.status.detailHeading).font(.headline)
                        Text(reason).foregroundStyle(Palette.tone(run.status.tone)).textSelection(.enabled)
                    }
                }
                if let url = run.pullRequestLink { Link("Open pull request", destination: url) }
                Panel {
                    VStack(alignment: .leading, spacing: 14) {
                        Text("Timeline").font(.headline)
                        if eventsLoading { ProgressView("Loading timeline…") }
                        if let error = eventsError { ErrorNotice(message: error) { Task { await loadEvents() } } }
                        if let events {
                            if events.events.isEmpty { Text("No timeline events have been recorded.").font(.subheadline).foregroundStyle(.secondary) }
                            ForEach(Array(events.events.enumerated()), id: \.offset) { _, event in
                                HStack(alignment: .top, spacing: 12) {
                                    let tone = event.tone(for: run.status)
                                    Image(systemName: tone == .danger ? "exclamationmark.circle" : "circle.fill")
                                        .font(.caption).foregroundStyle(Palette.tone(tone))
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(event.displayLabel(for: run.status)).font(.subheadline)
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
                        ScrollView(.horizontal) {
                            Text(verbatim: logs.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "No output in this stream." : logs)
                                .font(.system(.caption, design: .monospaced)).fixedSize()
                                .textSelection(.enabled).accessibilityIdentifier("run-logs")
                        }
                    }
                }
            }.padding(20).frame(maxWidth: 900)
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .navigationTitle(run.displayName).navigationBarTitleDisplayMode(.inline)
        .task(id: stream) { await load() }
        .task(id: run.id) {
            await loadEvents()
            // The Mac only records reads for finished runs; mark one once it ends.
            while !Task.isCancelled && run.running {
                do { try await Task.sleep(for: .seconds(5)) } catch { return }
                await loadEvents(); await load()
            }
            if !Task.isCancelled { await model.markRunsRead(run: run.id) }
        }
        .refreshable { await model.refreshRuns(); await loadEvents(); await load() }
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
