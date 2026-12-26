import SwiftUI
import RedlineMobileKit

struct AccountsScreen: View {
    let model: AccountsModel?
    @Environment(\.dismiss) private var dismiss
    var body: some View {
        NavigationStack {
            Group {
                if let model { AccountList(model: model) }
                else { ContentUnavailableView("Account management unavailable", systemImage: "person.crop.circle", description: Text("Hosted demos keep account management disabled. Use Explore demo to simulate this flow, or pair your Mac to manage its accounts.")) }
            }
            .navigationTitle("Accounts").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}

private struct AccountList: View {
    @Bindable var model: AccountsModel
    @State private var renaming: AccountEntry?
    @State private var toggling: AccountEntry?
    @State private var removing: AccountEntry?
    @State private var discovering = false
    private var unavailable: Bool { model.busy || model.loading || model.error != nil }
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Text("Manage accounts already available on your Mac. Sign-in and provider credentials stay on the Mac.").font(.subheadline).foregroundStyle(.secondary)
                if model.loading { ProgressView("Loading accounts…") }
                if let error = model.error { ErrorNotice(message: error) { Task { await model.refresh() } } }
                if let data = model.data {
                    if data.restartRequired {
                        Label("Saved. Restart Redline on your Mac to apply account changes.", systemImage: "arrow.clockwise.circle").foregroundStyle(Palette.amber).accessibilityIdentifier("accounts-restart")
                    }
                    ForEach(data.accounts) { account in
                        Panel {
                            VStack(alignment: .leading, spacing: 12) {
                                HStack { Text(account.label).font(.headline); Spacer(); Text(account.provider.capitalized).font(.caption).foregroundStyle(.secondary) }
                                Text(account.id).font(.system(.caption, design: .monospaced)).foregroundStyle(.secondary)
                                Text(account.state).font(.subheadline).foregroundStyle(tone(account.tone)).accessibilityIdentifier("account-state-\(account.id)")
                                Text(account.reads).font(.caption).foregroundStyle(.secondary)
                                if let error = account.lastError, !error.isEmpty { Text(error).font(.caption).foregroundStyle(Palette.amber) }
                                Text(account.signIn).font(.caption).foregroundStyle(.secondary)
                                if account.editable {
                                    HStack {
                                        Button("Rename") { renaming = account }.accessibilityIdentifier("account-rename-\(account.id)")
                                        Button(account.disabled ? "Turn on" : "Turn off") { toggling = account }.accessibilityIdentifier("account-toggle-\(account.id)")
                                        Button("Remove", role: .destructive) { removing = account }.accessibilityIdentifier("account-remove-\(account.id)")
                                    }.buttonStyle(.bordered).disabled(unavailable)
                                } else { Text("This account is read-only here. Check Redline’s configuration on your Mac.").font(.caption).foregroundStyle(.secondary) }
                            }
                        }
                    }
                    Button("Link another account", systemImage: "person.badge.plus") { discovering = true }
                        .buttonStyle(.borderedProminent).disabled(unavailable).accessibilityIdentifier("account-discover")
                }
            }.padding(20).frame(maxWidth: 800)
        }.frame(maxWidth: .infinity).background(Palette.background)
        .task { await model.refresh() }
        .refreshable { await model.refresh() }
        .sheet(item: $renaming) { account in AccountLabelSheet(model: model, account: account) }
        .sheet(isPresented: $discovering, onDismiss: { model.closeDiscovery() }) { AccountDiscoverySheet(model: model) }
        .confirmationDialog(toggling?.disabled == true ? "Turn this account on?" : "Turn this account off?", isPresented: Binding(get: { toggling != nil }, set: { if !$0 { toggling = nil } }), titleVisibility: .visible) {
            if let account = toggling {
                Button(account.disabled ? "Turn on account" : "Turn off account") { toggling = nil; Task { await model.change(.setDisabled(id: account.id, disabled: !account.disabled)) } }
            }
        } message: {
            if toggling?.disabled == true {
                Text("Turning this account on lets Redline check usage, start jobs and use resets according to your settings. Older versions may require a restart.")
            } else {
                Text("Turning this account off stops usage checks, new jobs and automatic use of banked resets. Banked resets can expire unused. Running jobs can finish. Older versions may require a restart.")
            }
        }
        .confirmationDialog("Remove this account?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }), titleVisibility: .visible) {
            if let account = removing { Button("Remove account", role: .destructive) { removing = nil; Task { await model.change(.remove(id: account.id)) } } }
        } message: { Text("Removing this account stops monitoring and can clear automation settings. Banked resets can expire unused. History stays on your Mac and you stay signed in. Accounts used by task profiles can only be turned off. Older versions may require a restart.") }
    }
    private func tone(_ value: String) -> Color { value == "good" ? Palette.good : value == "danger" ? Palette.red : value == "warn" ? Palette.amber : .secondary }
}

private struct AccountLabelSheet: View {
    @Bindable var model: AccountsModel
    let account: AccountEntry
    @State private var label: String
    @Environment(\.dismiss) private var dismiss
    init(model: AccountsModel, account: AccountEntry) { self.model = model; self.account = account; _label = State(initialValue: account.label == account.id ? "" : account.label) }
    var body: some View {
        NavigationStack {
            Form {
                Section(account.id) { TextField("Display name", text: $label).accessibilityIdentifier("account-label") }
                if let error = model.error { Section { ErrorNotice(message: error) { Task { await model.refresh() } } } }
                Section { Button("Save name") { Task { if await model.change(.rename(id: account.id, label: label)) { dismiss() } } }.disabled(model.busy || model.loading || model.error != nil).accessibilityIdentifier("account-save") }
            }.navigationTitle("Rename account").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(model.busy) } }
            .interactiveDismissDisabled(model.busy)
        }
    }
}

private struct AccountDiscoverySheet: View {
    @Bindable var model: AccountsModel
    @State private var provider = AccountProvider.claude
    @State private var linking: DiscoveredCard?
    @Environment(\.dismiss) private var dismiss
    var body: some View {
        NavigationStack {
            List {
                Picker("Provider", selection: $provider) { ForEach(AccountProvider.allCases) { Text($0.label).tag($0) } }.pickerStyle(.segmented).disabled(model.busy)
                if model.discovering { ProgressView("Looking for cards on your Mac…") }
                if let error = model.discoveryError { ErrorNotice(message: error) { Task { await model.discover(provider) } } }
                if let found = model.discovery, found.provider == provider.rawValue {
                    Text(found.hint).font(.caption).foregroundStyle(.secondary)
                    if let error = found.error, !error.isEmpty { Text(error).foregroundStyle(Palette.amber) }
                    if found.cards.isEmpty { Text("No accounts found. Sign in to OpenUsage on your Mac, then refresh.").foregroundStyle(.secondary) }
                    ForEach(found.cards) { card in
                        Button { linking = card } label: {
                            VStack(alignment: .leading, spacing: 6) {
                                Text(card.id).font(.subheadline.weight(.medium))
                                if let plan = card.plan { Text(plan).font(.caption).foregroundStyle(.secondary) }
                                if card.isLinked { Text("Already linked to \(card.linkedAccount ?? "an account")").font(.caption) }
                                if card.stale || card.error?.isEmpty == false { Text("Usage needs attention on the Mac.").font(.caption).foregroundStyle(Palette.amber) }
                            }
                        }.disabled(card.isLinked || model.busy).accessibilityIdentifier("discovered-\(card.id)")
                    }
                }
            }.navigationTitle("Link an account").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } } }
            .task(id: provider) { await model.discover(provider) }
            .refreshable { await model.discover(provider) }
            .sheet(item: $linking) { card in LinkAccountSheet(model: model, provider: provider, card: card, finished: { dismiss() }) }
        }
    }
}

private struct LinkAccountSheet: View {
    @Bindable var model: AccountsModel
    let provider: AccountProvider
    let card: DiscoveredCard
    let finished: () -> Void
    @State private var id: String
    @State private var label = ""
    @Environment(\.dismiss) private var dismiss
    init(model: AccountsModel, provider: AccountProvider, card: DiscoveredCard, finished: @escaping () -> Void) {
        self.model = model; self.provider = provider; self.card = card; self.finished = finished
        _id = State(initialValue: AccountForm.suggestedID(card: card.id))
    }
    var body: some View {
        NavigationStack {
            Form {
                Section(card.id) {
                    TextField("Account ID", text: $id).textInputAutocapitalization(.never).autocorrectionDisabled().accessibilityIdentifier("new-account-id")
                    TextField("Display name", text: $label).accessibilityIdentifier("new-account-label")
                    Text("Links a card the Mac already reads. No password or token is needed. Older versions may require a restart.").font(.caption).foregroundStyle(.secondary)
                }
                if let error = model.error { Section { ErrorNotice(message: error) { Task { await model.refresh() } } } }
                Section {
                    Button("Link account") {
                        Task { if await model.change(.add(id: id, provider: provider, label: label, card: card.id)) { finished() } }
                    }.disabled(!AccountForm.validID(id) || model.data?.accounts.contains(where: { $0.id == id }) == true || model.busy || model.error != nil)
                        .accessibilityIdentifier("account-link-confirm")
                }
            }.navigationTitle("Link account").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(model.busy) } }
            .interactiveDismissDisabled(model.busy)
        }
    }
}
