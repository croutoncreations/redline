import RedlineCore
import RedlineMobileKit
import SwiftUI

extension CoreService: ResetsService {
    func resets() throws -> ResetsView? {
        try Task.checkCancellation()
        let raw: String
        do { raw = try goResult { client.fetchResets($0) } }
        catch { if CoreIsNotFound(error as NSError) { return nil }; throw CoreFailure(error as NSError) }
        do { return try MobileJSON.decode(ResetsView.self, from: raw) }
        catch { throw CoreFailure(message: "Resets could not be read. Check that your Mac and phone apps are up to date.") }
    }
    func announcementFiresale(key: String, start: Bool) throws {
        try Task.checkCancellation()
        do { try client.firesaleAction(key, action: start ? "start" : "stop") }
        catch {
            let reason = CoreAccountRefusalReason(error as NSError)
            throw reason.isEmpty ? CoreFailure(error as NSError) : CoreFailure(message: reason)
        }
    }
}

/// What the Resets sheet was opened on; a new value each time, so a second
/// alert for the same reset still opens it.
struct ResetsRequest: Identifiable, Equatable {
    let id = UUID()
    let target: String
}

/// The row on Usage: a dismissible banner, or a quiet link when nothing is due.
struct ResetsEntry: View {
    let model: AppModel
    let now: Date
    var body: some View {
        if let resets = model.resetsModel, !resets.notSupported {
            if let text = resets.bannerText(now: now) {
                HStack(spacing: 0) {
                    Button { model.openResets(resets.notices(now: now).first?.section == "banked" ? "banked" : "") } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Resets").scaledFont(14, .semibold).foregroundStyle(Palette.textPrimary)
                            Text(text).scaledFont(12).foregroundStyle(Palette.textMuted).multilineTextAlignment(.leading)
                        }
                        .padding(.leading, 14).padding(.vertical, 10).frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
                    }.buttonStyle(.plain).accessibilityIdentifier("resets-banner")
                    Button { resets.dismissNotices() } label: {
                        Image(systemName: "xmark").foregroundStyle(Palette.textMuted).frame(width: 48, height: 48).contentShape(Rectangle())
                    }.buttonStyle(.plain).accessibilityLabel("Dismiss until something changes").accessibilityIdentifier("resets-dismiss")
                }
                .background(Palette.usedByYouText.opacity(0.09), in: RoundedRectangle(cornerRadius: 14))
                .overlay(RoundedRectangle(cornerRadius: 14).stroke(Palette.usedByYouText.opacity(0.4), lineWidth: 1))
            } else {
                Button { model.openResets("") } label: {
                    HStack(spacing: 4) { Spacer(); Text("Resets"); Image(systemName: "chevron.right").imageScale(.small) }
                        .scaledFont(13).foregroundStyle(Palette.textMuted).frame(minHeight: 44).contentShape(Rectangle())
                }.buttonStyle(.plain).accessibilityIdentifier("resets-link")
            }
        }
    }
}

/// Announced and banked resets, pending and past.
struct ResetsScreen: View {
    let model: ResetsModel
    let target: String
    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var banked: Bool
    @State private var open: Set<String>
    @State private var revealed = false
    @State private var confirming: AnnouncedReset?
    /// Fixed, so that redrawing does not restart the clock.
    @State private var opened = Date()

    init(model: ResetsModel, target: String) {
        self.model = model; self.target = target
        _banked = State(initialValue: target == "banked")
        _open = State(initialValue: [target])
    }

    var body: some View {
        NavigationStack {
            Group {
                if model.notSupported {
                    ContentUnavailableView("Update Redline on your Mac", systemImage: "arrow.clockwise", description: Text("This version of Redline on your Mac does not list resets."))
                } else {
                    ScrollViewReader { proxy in
                        ScrollView {
                            // Countdowns move while the page stays open.
                            TimelineView(.periodic(from: opened, by: 60)) { context in
                                content(now: context.date)
                                    .onChange(of: context.date) { _, now in
                                        Task { await model.refreshIfOutdated(now: now) }
                                    }
                            }
                                .padding(.horizontal, 12).padding(.vertical, 8).frame(maxWidth: 700)
                        }
                        .frame(maxWidth: .infinity)
                        // The page on hand can predate the alert: look again when it reloads.
                        .onChange(of: model.view?.announced.pending.map(\.id), initial: true) { reveal(proxy) }
                        .onChange(of: model.view?.announced.recent.map(\.id)) { reveal(proxy) }
                    }
                }
            }
            .background(Palette.background)
            .navigationTitle("Resets").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            .refreshable { await model.refresh() }
            .task { await model.refresh() }
            .confirmationDialog(confirming?.firesaleOperation == .stop ? "Stop this firesale?" : "Start a firesale?",
                                isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
                                titleVisibility: .visible, presenting: confirming) { reset in
                if reset.firesaleOperation == .stop {
                    Button("Stop firesale", role: .destructive) { Task { await model.firesale(reset, .stop) } }
                } else {
                    Button("Start firesale") { Task { await model.firesale(reset, .start) } }
                }
            } message: { reset in
                Text(reset.firesaleOperation == .stop ? "Jobs already running will continue." : "Queued jobs on the accounts this reset covers can start right away.")
            }
        }
    }

    private func reveal(_ proxy: ScrollViewProxy) {
        guard !revealed, let view = model.view, (view.announced.pending + view.announced.recent).contains(where: { $0.key == target }) else { return }
        revealed = true
        Task { @MainActor in proxy.scrollTo(target, anchor: .top) }
    }

    @ViewBuilder private func content(now: Date) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            if let view = model.view {
                Picker("Kind of reset", selection: $banked) {
                    Text(counted("Announced", view.announced.pending.count)).tag(false)
                    Text(counted("Banked", view.banked.held)).tag(true)
                }.pickerStyle(.segmented).accessibilityIdentifier("resets-section")
                if let error = model.error { ErrorNotice(message: error) { Task { await model.refresh() } } }
                if banked { bankedSection(view.banked, now: now) } else { announcedSection(view, now: now) }
            } else if let error = model.error {
                ErrorNotice(message: error) { Task { await model.refresh() } }
            } else {
                ProgressView("Loading resets…").frame(maxWidth: .infinity).padding(50)
            }
        }
    }
    private func counted(_ label: String, _ count: Int) -> String { count > 0 ? "\(label) · \(count)" : label }
    private func heading(_ text: String) -> some View {
        Text(text).scaledFont(12, .semibold).foregroundStyle(Palette.textMuted).padding(.top, 8).accessibilityAddTraits(.isHeader)
    }
    private func note(_ title: String, _ detail: String) -> some View {
        DetailCard {
            Text(title).scaledFont(14, .semibold).foregroundStyle(Palette.textPrimary)
            Text(detail).scaledFont(13).foregroundStyle(Palette.textMuted).padding(.top, 2)
        }
    }

    @ViewBuilder private func announcedSection(_ view: ResetsView, now: Date) -> some View {
        heading("Pending")
        if view.announced.pending.isEmpty {
            note(view.emptyPending.title, view.emptyPending.detail)
        }
        ForEach(view.announced.pending) { reset in
            DetailCard(border: reset.key == target ? Palette.usedByYouText : Palette.line) {
                VStack(alignment: .leading, spacing: 6) {
                    HStack { Text(reset.product).scaledFont(13).foregroundStyle(Palette.textMuted); Spacer(); StatusLabel(status: reset.status) }
                    let late = resetPassed(reset.expectedBy, now: now)
                    Text(late ? "Deadline passed" : reset.expectedBy == nil ? "No time given" : "Expected by \(resetTime(reset.expectedBy))").scaledFont(19, .semibold).foregroundStyle(Palette.textPrimary)
                    Text((late ? "It was due \(resetTime(reset.expectedBy)). Checking for an update · " : countdown(reset.expectedBy, now: now)) + "not confirmed for your account").scaledFont(13).foregroundStyle(Palette.textMuted)
                    source(reset)
                    effect(reset)
                }
            }.id(reset.key)
        }
        if view.checkFailed == true && !view.announced.pending.isEmpty { note(view.emptyPending.title, view.emptyPending.detail) }
        heading("Recent")
        if view.announced.recent.isEmpty { noHistory }
        ForEach(view.announced.recent) { reset in
            let due = reset.status == "unconfirmed" && reset.expectedBy != nil
            row(reset.key, reset.product, (due ? "Due " : "") + resetTime(due ? reset.expectedBy : reset.resolvedAt ?? reset.firstSeenAt), reset.status) {
                Text(reset.explanation).scaledFont(13).foregroundStyle(Palette.textMuted)
                source(reset)
                // A reset reported done can still be on its way to an account.
                if reset.firesaleOperation != nil { effect(reset) }
            }
        }
    }
    private func countdown(_ value: String?, now: Date) -> String {
        guard let date = DisplayTime.date(value), date > now else { return "" }
        return "in \(formatCountdown(Int(date.timeIntervalSince(now)))) · "
    }
    private var noHistory: some View { Text("Nothing in the recent history.").scaledFont(13).foregroundStyle(Palette.textMuted) }

    @ViewBuilder private func source(_ reset: AnnouncedReset) -> some View {
        let author = reset.author.flatMap { $0.isEmpty ? nil : "@\($0)" } ?? "a public post"
        Text("Announced by \(author)" + (reset.publishedAt == nil ? "" : " · \(resetTime(reset.publishedAt))")).scaledFont(13).foregroundStyle(Palette.textPrimary)
        if let post = reset.post {
            Link(destination: post) { Label("Read original post", systemImage: "arrow.up.right.square").scaledFont(14, .semibold).frame(minHeight: 44) }
        }
        ForEach(reset.trackers, id: \.rawValue) { tracker in
            Link(tracker.label, destination: tracker.url).scaledFont(13).frame(minHeight: 44)
        }
    }
    @ViewBuilder private func effectText(_ effect: ResetEffect) -> some View {
        Divider().padding(.vertical, 4)
        Text(effect.affectsSchedule ? "Changing the schedule" : "Not affecting scheduling")
            .scaledFont(13, .semibold).foregroundStyle(Palette.textPrimary)
        if effect.at != nil { Text("\(effect.atLabel ?? "At"): \(resetTime(effect.at))").scaledFont(13).foregroundStyle(Palette.textMuted) }
        if let detail = effect.detail, !detail.isEmpty { Text(detail).scaledFont(13).foregroundStyle(Palette.textMuted) }
    }
    @ViewBuilder private func effect(_ reset: AnnouncedReset) -> some View {
        effectText(reset.effect)
        if let operation = reset.firesaleOperation {
            Button(operation == .start ? "Start firesale" : "Stop firesale", role: operation == .stop ? .destructive : nil) {
                confirming = reset
            }
            .buttonStyle(.bordered).disabled(model.working).accessibilityIdentifier("reset-firesale")
        }
    }

    @ViewBuilder private func bankedSection(_ banked: BankedResets, now: Date) -> some View {
        heading("Available")
        if banked.available.isEmpty {
            if banked.limited == true { note("No banked resets to show", "Some accounts’ banked resets are only shown on your Mac.") }
            else { note("No banked resets available", "Resets granted to your accounts will appear here.") }
        }
        ForEach(banked.available) { account in
            DetailCard {
                VStack(alignment: .leading, spacing: 6) {
                    Text(account.name).scaledFont(13).foregroundStyle(Palette.textMuted)
                    Text(account.title).scaledFont(19, .semibold).foregroundStyle(Palette.textPrimary)
                    ForEach(Array(account.resets.enumerated()), id: \.offset) { _, entry in
                        Text(line(entry, now: now)).scaledFont(13).foregroundStyle(Palette.textMuted)
                        if let note = entry.note, !note.isEmpty { Text(note).scaledFont(12).foregroundStyle(Palette.amber) }
                    }
                    if account.stale { Text("From an older usage reading").scaledFont(12).foregroundStyle(Palette.amber) }
                    effectText(account.effect)
                }
            }
        }
        if banked.limited == true && !banked.available.isEmpty {
            Text("Some accounts’ banked resets are only shown on your Mac.").scaledFont(13).foregroundStyle(Palette.textMuted)
        }
        heading("Recent · 30 days")
        if banked.recent.isEmpty { noHistory }
        ForEach(banked.recent) { past in
            row(past.id, past.name, resetTime(past.at), past.status) { Text(past.detail).scaledFont(13).foregroundStyle(Palette.textMuted) }
        }
    }
    private func line(_ entry: BankedResetEntry, now: Date) -> String {
        let lead = (entry.count > 1 ? "\(entry.count) × " : "") + (entry.kindLabel.map { "\($0) · " } ?? "")
        guard let date = DisplayTime.date(entry.expiresAt) else { return lead + "No expiry reported" }
        return lead + (date > now ? "Expires" : "Expired") + " \(resetTime(entry.expiresAt))" + (date > now ? " · in \(formatCountdown(Int(date.timeIntervalSince(now))))" : "")
    }

    private func row(_ id: String, _ title: String, _ time: String, _ status: String, @ViewBuilder detail: @escaping () -> some View) -> some View {
        DetailCard(border: id == target ? Palette.usedByYouText : Palette.line) {
            DisclosureGroup(isExpanded: Binding(get: { open.contains(id) }, set: { if $0 { open.insert(id) } else { open.remove(id) } })) {
                VStack(alignment: .leading, spacing: 6) { detail() }.frame(maxWidth: .infinity, alignment: .leading).padding(.top, 8)
            } label: {
                // At large text sizes the name needs the whole line.
                let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4)) : AnyLayout(HStackLayout())
                layout {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(title).scaledFont(14).foregroundStyle(Palette.textPrimary)
                        Text(time).scaledFont(12).foregroundStyle(Palette.textMuted)
                    }
                    if !typeSize.isAccessibilitySize { Spacer(minLength: 8) }
                    StatusLabel(status: status)
                }.accessibilityElement(children: .combine)
            }
        }.id(id)
    }
}

private struct StatusLabel: View {
    let status: String
    var body: some View {
        let label = resetStatusLabel(status)
        let pending = ["promised", "scheduled"].contains(status)
        Text(label.text).scaledFont(12, .semibold).foregroundStyle(pending ? Palette.usedByYouText : Palette.tone(label.tone)).multilineTextAlignment(.trailing)
    }
}
