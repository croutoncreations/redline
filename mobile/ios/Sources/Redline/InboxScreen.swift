import SwiftUI
import RedlineMobileKit

struct InboxScreen: View {
    let model: AppModel
    var body: some View {
        Group {
            if let inbox = model.inbox {
                FollowupListView(inbox: inbox, demo: model.isDemo)
            } else {
                ContentUnavailableView("Inbox unavailable", systemImage: "tray", description: Text("Try the offline demo or pair with a Mac that supports follow-ups."))
            }
        }.navigationTitle("Inbox")
    }
}

private struct FollowupListView: View {
    @Bindable var inbox: InboxModel
    let demo: Bool
    @State private var review: Followup?
    @Environment(\.scenePhase) private var phase

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if demo { Label("DEMO · Follow-ups are simulated", systemImage: "flask").foregroundStyle(Palette.amber).font(.caption) }
                Picker("Follow-ups", selection: $inbox.filter) {
                    ForEach(InboxFilter.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                }.pickerStyle(.segmented).disabled(inbox.working)
                if let error = inbox.error { ErrorNotice(message: error) { Task { await inbox.refresh() } } }
                if inbox.loading || inbox.working { ProgressView() }
                if inbox.items.isEmpty && !inbox.loading && inbox.error == nil {
                    ContentUnavailableView("No follow-ups", systemImage: "tray", description: Text("Jobs suggested by finished runs appear here."))
                }
                ForEach(inbox.groups, id: \.first?.runId) { group in
                    if let first = group.first {
                        Text(first.taskName.flatMap { $0.isEmpty ? nil : $0 } ?? first.runId).font(.headline)
                    }
                    ForEach(group) { item in card(item) }
                }
            }.padding(20).frame(maxWidth: 800)
        }
        .frame(maxWidth: .infinity).background(Palette.background)
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Button("Mark all read") { Task { await inbox.perform(.read(nil)) } }
                    .disabled(inbox.working || inbox.unread == 0)
            }
        }
        .safeAreaInset(edge: .bottom) {
            if let message = inbox.message {
                HStack {
                    Text(message)
                    Spacer()
                    if let action = inbox.undo {
                        Button("Undo") { Task { await inbox.perform(action) } }
                            .disabled(inbox.working).accessibilityIdentifier("undo-followup")
                    }
                }.padding().background(.regularMaterial)
            }
        }
        .sheet(item: $review) { item in FollowupReview(inbox: inbox, item: item) }
        .refreshable { await inbox.refresh() }
        .task(id: "\(phase == .active)-\(inbox.filter.rawValue)") {
            if phase == .active { await inbox.refresh() }
        }
    }

    private func card(_ item: Followup) -> some View {
        Panel {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(item.severity.uppercased()).foregroundStyle(["critical", "high"].contains(item.severity) ? Palette.red : Palette.amber)
                    if !item.read && item.isOpen { Text("NEW").foregroundStyle(Palette.good) }
                    if let seen = item.seenCount, seen > 1 { Text("Seen \(seen) times") }
                }.font(.caption.bold())
                Text(item.title).font(.headline)
                Text(item.finding.summary).font(.subheadline).foregroundStyle(.secondary)
                if item.state == "snoozed", let until = DisplayTime.date(item.snoozedUntil) {
                    Text("Snoozed until \(until.formatted())").font(.caption)
                }
                if !item.isOpen {
                    let account = item.queuedProfileId.flatMap { inbox.labels[$0] }
                    Text([item.state.capitalized, account, item.dismissedReason].compactMap { $0 }.joined(separator: " · ")).font(.caption)
                }
                HStack {
                    Button(item.isOpen ? "Review" : "Details") { review = item }
                        .buttonStyle(.borderedProminent).accessibilityIdentifier("review-\(item.id)")
                    if item.isOpen {
                        if !inbox.requireReview {
                            Button("Queue") {
                                Task {
                                    if !(await inbox.perform(.queue(item.id, "", "", "", false))), inbox.requireReview { review = item }
                                }
                            }.buttonStyle(.bordered)
                        }
                        Spacer()
                        Menu("Actions", systemImage: "ellipsis.circle") {
                            if !item.read { Button("Mark read") { Task { await inbox.perform(.read(item.id)) } } }
                            SnoozeButtons(inbox: inbox, id: item.id)
                            Button("Dismiss", role: .destructive) { Task { await inbox.perform(.dismiss(item.id)) } }
                        }.labelStyle(.iconOnly)
                    } else if item.state == "queued" {
                        Button("Undo queue") { Task { await inbox.perform(.undo(item.id)) } }
                    } else if ["dismissed", "expired"].contains(item.state) {
                        Button("Restore") { Task { await inbox.perform(.restore(item.id)) } }
                    }
                }.disabled(inbox.working)
            }.frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

private struct SnoozeButtons: View {
    let inbox: InboxModel
    let id: String
    var body: some View {
        ForEach([1, 3, 7], id: \.self) { days in
            Button(days == 1 ? "Snooze for 1 day" : "Snooze for \(days) days") {
                Task { await inbox.perform(.snooze(id, "\(days)d")) }
            }
        }
    }
}

private struct FollowupReview: View {
    let inbox: InboxModel
    let item: Followup
    @Environment(\.dismiss) private var close
    @State private var draft: String
    @State private var saved: String
    @State private var note = ""
    @State private var profile = ""
    @State private var targets: FollowupTargets?
    @State private var targetError: String?
    @State private var saving = false
    @State private var submitting = false
    @State private var confirmDiscard = false

    init(inbox: InboxModel, item: Followup) {
        self.inbox = inbox
        self.item = item
        _draft = State(initialValue: item.currentPrompt)
        _saved = State(initialValue: item.currentPrompt)
    }

    private var busy: Bool { saving || submitting || inbox.working }
    private var blank: Bool { draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    var body: some View {
        NavigationStack {
            Form {
                Section("Finding") {
                    Text(item.title).font(.headline)
                    Text(item.finding.summary)
                    if let impact = item.finding.impact { Text(impact) }
                    ForEach(Array((item.finding.evidence ?? []).enumerated()), id: \.offset) { _, detail in
                        Text(verbatim: detail).font(.callout).textSelection(.enabled)
                    }
                    Text([item.repository, item.kind, item.size].compactMap { $0 }.joined(separator: " · ")).font(.caption)
                    if let expires = DisplayTime.date(item.expiresAt), item.isOpen { Text("Expires \(expires.formatted())").font(.caption) }
                    if let raw = item.reportUrl, let url = URL(string: raw), url.scheme == "https", url.host != nil {
                        Link("Open report", destination: url)
                    }
                }
                Section(draft == item.proposedPrompt ? "Prompt" : "Prompt · Edited") {
                    if item.isOpen {
                        TextEditor(text: $draft).frame(minHeight: 144).disabled(submitting)
                        if draft != item.proposedPrompt {
                            Button("Reset to proposal") { draft = item.proposedPrompt }.disabled(busy)
                        }
                        if draft != saved { Button("Save draft") { Task { _ = await save() } }.disabled(busy || blank) }
                        else { Text("Draft up to date").font(.caption).foregroundStyle(.secondary) }
                    } else { Text(verbatim: draft).textSelection(.enabled) }
                }
                if item.isOpen {
                    Section("Queue on") {
                        if let targets {
                            Picker("Account", selection: $profile) {
                                Text("\(targets.defaultTitle) · \(targets.defaultDetail)").tag("")
                                ForEach(targets.targets ?? []) { target in
                                    Text([target.label, target.harnessType, target.model, target.source == true ? "Source" : nil, target.detail].compactMap { $0 }.joined(separator: " · "))
                                        .tag(target.id).disabled(target.available != true)
                                }
                            }.pickerStyle(.inline)
                        } else if let targetError {
                            ErrorNotice(message: targetError) { Task { await loadTargets() } }
                        } else { ProgressView() }
                        TextField("Optional note for the job", text: $note, axis: .vertical)
                    }.disabled(submitting)
                }
                if let error = inbox.error { Text(error).foregroundStyle(Palette.amber) }
            }
            .navigationTitle("Follow-up").navigationBarTitleDisplayMode(.inline)
            .interactiveDismissDisabled(busy || draft != saved || !note.isEmpty)
            .confirmationDialog("Discard unsaved changes?", isPresented: $confirmDiscard, titleVisibility: .visible) {
                Button("Discard changes", role: .destructive) { close() }
            } message: { Text("The last saved prompt will stay on the Mac. Notes are only saved when you queue a job.") }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") {
                        Task {
                            if await save(), note.isEmpty { close() }
                            else { confirmDiscard = true }
                        }
                    }.disabled(busy)
                }
                if item.isOpen {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Queue") {
                            submitting = true
                            Task {
                                if await inbox.perform(.queue(item.id, profile, draft, note.trimmingCharacters(in: .whitespacesAndNewlines), true)) { close() }
                                submitting = false
                            }
                        }.disabled(busy || blank || targets?.canQueue(on: profile) != true).accessibilityIdentifier("queue-reviewed")
                    }
                }
            }
            .task { if item.isOpen { await loadTargets() } }
            .task(id: draft) {
                guard item.isOpen, draft != saved, !blank else { return }
                do { try await Task.sleep(for: .milliseconds(600)) } catch { return }
                if !busy { _ = await save() }
            }
        }
    }

    private func loadTargets() async {
        targetError = nil
        do {
            let loaded = try await inbox.targets(item.id)
            if !loaded.canQueue(on: "") {
                profile = loaded.targets?.first { $0.available == true }?.id ?? ""
            }
            targets = loaded
        }
        catch { targetError = error.localizedDescription }
    }

    private func save() async -> Bool {
        guard draft != saved else { return true }
        guard !blank, !busy else { return false }
        saving = true
        defer { saving = false }
        let text = draft
        let stored = await inbox.perform(text == item.proposedPrompt ? .reset(item.id) : .save(item.id, text))
        if stored { saved = text }
        return stored && draft == text
    }
}
