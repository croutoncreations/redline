import SwiftUI

@main
struct RedlineApp: App {
    @UIApplicationDelegateAdaptor(PushAppDelegate.self) private var appDelegate
    @State private var model = AppModel()
    var body: some Scene {
        WindowGroup {
            Group {
                if model.connected { SessionView(model: model).id(model.generation) }
                else { PairingView(model: model) }
            }
            .tint(Palette.red).preferredColorScheme(.dark)
        }
    }
}

struct SessionView: View {
    @Bindable var model: AppModel
    @Environment(\.scenePhase) private var scenePhase
    @State private var settings = false
    var push = PushState.shared
    var body: some View {
        TabView(selection: $model.tab) {
            NavigationStack { UsageScreen(model: model).toolbar { settingsButton } }
                .tabItem { Label("Usage", systemImage: "chart.pie") }.tag(AppModel.Tab.usage)
            NavigationStack { EfficiencyScreen(model: model).toolbar { settingsButton } }
                .tabItem { Label("Efficiency", systemImage: "gauge.with.dots.needle.bottom.50percent") }.tag(AppModel.Tab.efficiency)
            NavigationStack { QueueScreen(model: model).toolbar { settingsButton } }
                .tabItem { Label("Queue", systemImage: "line.3.horizontal.decrease") }.tag(AppModel.Tab.queue)
            NavigationStack { RunsScreen(model: model, showingSettings: settings).toolbar { settingsButton } }
                .tabItem { Label("Runs", systemImage: "terminal") }.tag(AppModel.Tab.runs)
                .badge(model.runData?.runs.filter { $0.unread == true }.count ?? 0)
            if let inbox = model.inbox, inbox.supported {
                NavigationStack { InboxScreen(model: model).toolbar { settingsButton } }
                    .tabItem { Label("Inbox", systemImage: "tray") }.tag(AppModel.Tab.inbox)
                    .badge(inbox.unread)
            }
        }
        .onChange(of: model.inbox?.supported) { _, supported in
            if supported != true && model.tab == .inbox { model.tab = .usage }
        }
        .sheet(isPresented: $settings) { SettingsScreen(model: model) }
        .sheet(item: $model.resetsRequest) { request in
            if let resets = model.resetsModel { ResetsScreen(model: resets, target: request.target).id(request.id) }
        }
        .alert("Redline", isPresented: Binding(get: { model.actionMessage != nil }, set: { if !$0 { model.actionMessage = nil } })) {
            Button("OK") { model.actionMessage = nil }
        } message: { Text(model.actionMessage ?? "") }
        .onChange(of: scenePhase) { _, phase in
            if phase != .active { model.suspendForeground() }
            if phase == .background { model.beginNextReviewSession() }
        }
        .task(id: "\(scenePhase == .active)-\(model.tab.rawValue)") {
            if scenePhase == .active { await model.runForeground() }
        }
        .task(id: scenePhase) { if scenePhase == .active, !model.isDemo { await push.prepare() } }
        .task(id: push.request) { await model.synchronizePush() }
        // The notification delegate can receive a launch tap before this view exists.
        .onChange(of: push.opened?.id, initial: true) { _, id in
            guard let opened = push.opened, opened.id == id else { return }
            let resets = push.openedResets
            push.opened = nil; push.openedResets = nil
            settings = false
            model.openNotification(kind: opened.kind, resets: resets)
        }
    }
    private var settingsButton: some ToolbarContent {
        ToolbarItem(placement: .topBarTrailing) {
            Button("Settings", systemImage: "gearshape") { settings = true }.labelStyle(.iconOnly).accessibilityIdentifier("settings")
        }
    }
}

struct SettingsScreen: View {
    @Bindable var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var confirmUnpair = false
    @State private var showingAccounts = false
    @AppStorage("usageLayout") private var layout = UsageLayout.rings.rawValue
    var body: some View {
        NavigationStack {
            Form {
                SchedulingSettings(model: model)
                Section("Appearance") {
                    Picker("Usage layout", selection: $layout) {
                        Text("Rings").tag(UsageLayout.rings.rawValue)
                        Text("Classic").tag(UsageLayout.classic.rawValue)
                    }.pickerStyle(.segmented).accessibilityIdentifier("usage-layout")
                }
                Section("Accounts") {
                    Button("Manage accounts") { showingAccounts = true }.accessibilityIdentifier("settings-accounts")
                }
                Section("Connection") {
                    LabeledContent("Desktop", value: model.isHostedDemo ? "Crouton HQ demo" : model.isDemo ? "Built-in demo" : model.pairing?.displayHost ?? "Paired desktop")
                    LabeledContent("Status", value: model.connectionLabel)
                    if let received = model.lastReceived { LabeledContent("Last received") { Text(received, style: .time) } }
                    if let expiry = model.hostedDemoExpiresAt { LabeledContent("Demo ends") { Text(expiry, style: .time) } }
                }
                if model.isDemo {
                    Section { Text("All accounts, jobs and logs are synthetic. Actions stay in this demo and never run an agent.").foregroundStyle(.secondary) }
                }
                Section("Notifications") {
                    if model.isDemo { Text("Demo sessions do not register this device for push alerts.").foregroundStyle(.secondary) }
                    else {
                        if let result = PushState.shared.lastActionResult { Text(result).font(.subheadline).foregroundStyle(.secondary) }
                        Text(PushState.shared.status).font(.subheadline).foregroundStyle(.secondary)
                        Button(PushState.shared.enabled ? "Refresh alert registration" : "Enable notifications") {
                            Task { await PushState.shared.enable() }
                        }
                        if PushState.shared.enabled {
                            NotificationPreferencesView()
                            DisclosureGroup("Test alert delivery") {
                                Text("Run this command in Terminal on your Mac. It sends a test alert to registered devices that allow banked reset alerts.")
                                Text("redline notification test --push").font(.system(.footnote, design: .monospaced)).textSelection(.enabled)
                            }
                            Button("Turn off notifications", role: .destructive) { PushState.shared.disable() }
                        }
                    }
                }
                Section { PrivacyPolicyLink() }
                Section {
                    Button(model.isDemo ? "Leave demo" : "Unpair this device", role: .destructive) { confirmUnpair = true }
                        .accessibilityIdentifier("unpair")
                } footer: {
                    if !model.isDemo { Text("Removes the credential and cached data from this app. Revoke the device on your Mac to invalidate its session there.") }
                }
            }
            .navigationTitle("Settings").navigationBarTitleDisplayMode(.inline)
            .sheet(isPresented: $showingAccounts) { AccountsScreen(model: model.accountsModel) }
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            .confirmationDialog(model.isDemo ? "Leave this demo?" : "Unpair this device?", isPresented: $confirmUnpair, titleVisibility: .visible) {
                Button(model.isDemo ? "Leave demo" : "Unpair", role: .destructive) { model.unpair(); dismiss() }
            } message: {
                if !model.isDemo { Text("This clears local credentials and turns off alerts. If your Mac is offline, it may keep the push token. Revoke this device on your Mac to end its session.") }
            }
        }
    }
}
