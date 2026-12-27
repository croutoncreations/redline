import AppKit
import RedlineKit
import SwiftUI

/// Chooses which alerts this Mac shows, and shows whether macOS allows them.
@MainActor
final class NotificationSettingsWindowController: NSObject, NSWindowDelegate {
    private var window: NSWindow?
    private let model: NotificationSettingsModel
    private let onActivate: @MainActor () -> Void

    /// `onActivate` runs each time the window gains focus, so returning from
    /// System Settings picks up a permission change.
    init(model: NotificationSettingsModel, onActivate: @escaping @MainActor () -> Void) {
        self.model = model
        self.onActivate = onActivate
    }

    func show() {
        if window == nil {
            let window = NSWindow(contentViewController: NSHostingController(rootView: NotificationSettingsView(model: model)))
            window.title = "Notifications"
            window.styleMask = [.titled, .closable]
            window.center()
            window.delegate = self
            window.isReleasedWhenClosed = false
            self.window = window
        }
        window?.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    func windowDidBecomeKey(_ notification: Notification) {
        model.refresh()
        onActivate()
    }
}

@MainActor
final class NotificationSettingsModel: ObservableObject {
    enum Permission { case unknown, allowed, denied }

    @Published var permission = Permission.unknown
    @Published private var enabled: Set<NotificationCategory>
    private let preferences: NotificationPreferences

    init(preferences: NotificationPreferences) {
        self.preferences = preferences
        enabled = Set(NotificationCategory.allCases.filter(preferences.isEnabled))
    }

    // The local web dashboard can change these while this window is open.
    func refresh() {
        enabled = Set(NotificationCategory.allCases.filter(preferences.isEnabled))
    }

    func binding(for category: NotificationCategory) -> Binding<Bool> {
        Binding(
            get: { self.enabled.contains(category) },
            set: { isOn in
                self.preferences.setEnabled(isOn, for: category)
                if isOn { self.enabled.insert(category) } else { self.enabled.remove(category) }
            }
        )
    }
}

struct NotificationSettingsView: View {
    @ObservedObject var model: NotificationSettingsModel

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if model.permission == .denied {
                HStack(spacing: 8) {
                    Image(systemName: "bell.slash.fill").foregroundStyle(.orange)
                    Text("macOS is blocking Redline notifications.").font(.system(size: 12))
                    Spacer()
                    Button("Open System Settings") {
                        if let url = URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension") {
                            NSWorkspace.shared.open(url)
                        }
                    }
                }
            }
            Text("Notify me on this Mac about").font(.system(size: 13, weight: .semibold))
            ForEach(NotificationCategory.allCases) { category in
                HStack {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(category.title).font(.system(size: 13))
                        Text(category.detail).font(.system(size: 11)).foregroundStyle(.secondary)
                    }
                    Spacer()
                    Toggle(category.title, isOn: model.binding(for: category))
                        .toggleStyle(.switch)
                        .labelsHidden()
                }
            }
            Divider()
            Text("Everything except job alerts also needs notifications.enabled and its events listed under notifications.events in redline.yaml. Phones have their own settings in the Redline app.")
                .font(.system(size: 11))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(20)
        .frame(width: 420)
    }
}
