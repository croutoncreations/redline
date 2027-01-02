import SwiftUI
import RedlineMobileKit
@preconcurrency import UserNotifications

protocol PushRegistrationService: Sendable {
    func registerPush(token: String, sandbox: Bool, muted: String) async throws -> String
    func unregisterPush() async throws
}

extension CoreService: PushRegistrationService {}

@MainActor @Observable
final class PushState {
    static let shared = PushState()
    private let defaults: UserDefaults
    private let unregister: () -> Void
    private(set) var enabled: Bool
    private(set) var status: String
    private(set) var lastActionResult: String?
    private(set) var request = UUID()
    private(set) var muted: Set<NotificationTopic>
    private(set) var supportsFilters: Bool
    private var token: String?
    private var attempted: UUID?
    /// Each opened notification is a new event, so repeating the same kind still navigates.
    var opened: (kind: String?, id: UUID)?
    /// Which reset the opened alert was about; set with `opened`.
    var openedResets: String?

    init(defaults: UserDefaults = .standard,
         unregister: @escaping @MainActor () -> Void = { UIApplication.shared.unregisterForRemoteNotifications() }) {
        self.defaults = defaults
        self.unregister = unregister
        supportsFilters = defaults.bool(forKey: "supportsPushFilters")
        muted = Set((defaults.stringArray(forKey: "mutedTopics") ?? []).compactMap(NotificationTopic.init(rawValue:)))
        enabled = defaults.bool(forKey: "notificationsEnabled")
        lastActionResult = defaults.string(forKey: "lastNotificationActionResult")
        status = defaults.bool(forKey: "notificationsEnabled") ? "Checking alert registration…" : "Notifications are off"
    }

    func setTopic(_ topic: NotificationTopic, enabled: Bool) {
        guard self.enabled, supportsFilters else { return }
        if enabled { muted.remove(topic) } else { muted.insert(topic) }
        if topic == .followups && !enabled { UNUserNotificationCenter.current().setBadgeCount(0) { _ in } }
        defaults.set(muted.map(\.rawValue), forKey: "mutedTopics")
        status = "Waiting for your Mac to confirm alert choices…"
        // A pending token request will pick up these choices when it finishes.
        if token != nil { request = UUID() }
    }

    func actionResult(_ message: String) {
        lastActionResult = message
        defaults.set(message, forKey: "lastNotificationActionResult")
    }

    func enable() async {
        let identity = request
        do {
            let allowed = try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .badge, .sound])
            guard identity == request, !Task.isCancelled else { return }
            guard allowed else { permissionDenied(); return }
            enabled = true
            defaults.set(true, forKey: "notificationsEnabled")
            waitForToken()
            UIApplication.shared.registerForRemoteNotifications()
        } catch {
            if identity == request { status = "Notification permission could not be requested." }
        }
    }

    func prepare() async {
        guard enabled else { return }
        let identity = request
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        guard identity == request, enabled, !Task.isCancelled else { return }
        if settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional {
            waitForToken()
            UIApplication.shared.registerForRemoteNotifications()
        } else { permissionDenied() }
    }

    // A token callback is not guaranteed while the device is offline.
    // Late tokens remain valid, but timers from previous attempts do not.
    func waitForToken(timeout: Duration = .seconds(20)) {
        token = nil
        request = UUID()
        let identity = request
        status = "Registering for alerts…"
        Task { [weak self] in
            do { try await Task.sleep(for: timeout) } catch { return }
            guard let self, self.enabled, self.request == identity else { return }
            self.status = "Still waiting for this device’s notification token. Check your connection and refresh registration."
        }
    }

    func permissionDenied() {
        if enabled { disable() }
        status = "Allow notifications for Redline in Settings to receive alerts."
    }

    func receivedToken(_ value: String) {
        guard enabled else { return }
        token = value
        // Explicit refresh can return the very same token after the Mac's configuration changed.
        request = UUID()
    }

    func registrationFailed() {
        guard enabled else { return }
        token = nil
        request = UUID()
        status = "Push registration is unavailable. Try refreshing alert registration."
    }

    func disable() {
        request = UUID()
        enabled = false
        UNUserNotificationCenter.current().setBadgeCount(0) { _ in }
        token = nil
        defaults.set(false, forKey: "notificationsEnabled")
        defaults.set(true, forKey: "pushRemovalPending")
        unregister()
        status = "Notifications are off"
    }

    var needsRemoteRemoval: Bool { enabled || defaults.bool(forKey: "pushRemovalPending") }

    func forgetPairing() {
        disable()
        defaults.removeObject(forKey: "pushRemovalPending")
        defaults.removeObject(forKey: "mutedTopics")
        muted = []
        supportsFilters = false
        defaults.removeObject(forKey: "supportsPushFilters")
        defaults.removeObject(forKey: "lastNotificationActionResult")
        defaults.removeObject(forKey: "notificationActionClaims")
        lastActionResult = nil
        opened = nil; openedResets = nil
    }

    func synchronize(with desktop: any PushRegistrationService) async {
        let identity = request
        guard attempted != identity, !Task.isCancelled else { return }
        if !enabled {
            guard defaults.bool(forKey: "pushRemovalPending") else { return }
            attempted = identity
            do {
                try await desktop.unregisterPush()
                guard identity == request else { return }
                defaults.removeObject(forKey: "pushRemovalPending")
                status = "Notifications are off"
            } catch {
                guard identity == request else { return }
                attempted = nil
                status = "Notifications are off locally. We could not confirm removal on your Mac. Reconnect to retry."
            }
            return
        }
        guard let token else { return }
        attempted = identity
        let sandbox = (Bundle.main.object(forInfoDictionaryKey: "RedlinePushEnvironment") as? String) != "production"
        do {
            let filters = muted.map(\.rawValue).sorted().joined(separator: ",")
            let delivery = try await desktop.registerPush(token: token, sandbox: sandbox, muted: filters)
            guard identity == request else { return }
            defaults.removeObject(forKey: "pushRemovalPending")
            let fields = delivery.components(separatedBy: "|")
            supportsFilters = fields.count == 1 && ["configured", "notifications_disabled", "push_unavailable", "unknown"].contains(delivery)
            if supportsFilters { defaults.set(true, forKey: "supportsPushFilters") }
            else { defaults.removeObject(forKey: "supportsPushFilters") }
            switch fields.first {
            case "configured": status = "Alerts are configured on your Mac. Delivery is unverified."
            case "notifications_disabled": status = "Enable notifications on your Mac, then refresh registration."
            case "push_unavailable": status = "Set up push delivery on your Mac, then refresh registration."
            default: status = "Device registered. Your Mac did not report delivery settings."
            }
            if !supportsFilters {
                status += " Your Mac did not confirm category filters. Update Redline on your Mac before relying on them."
            }
        } catch {
            guard identity == request else { return }
            attempted = nil
            status = "Your Mac could not confirm alert settings. Your previous choices may still apply. Reconnect to retry."
        }
    }
}

struct NotificationPreferencesView: View {
    private let push = PushState.shared
    var body: some View {
        if push.supportsFilters {
            DisclosureGroup("Alert categories") {
                ForEach(NotificationTopic.allCases, id: \.self) { topic in
                    Toggle(topic.label, isOn: Binding(
                        get: { !push.muted.contains(topic) },
                        set: { push.setTopic(topic, enabled: $0) }
                    ))
                }
                Text("These choices apply to this device once your Mac confirms them. They can’t enable events turned off on your Mac.")
                    .font(.footnote).foregroundStyle(.secondary)
            }
        }
    }
}

final class PushAppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        let open = UNNotificationAction(identifier: "OPEN_REDLINE", title: "Open Redline", options: .foreground)
        let start = UNNotificationAction(identifier: NotificationPolicy.startAction, title: "Start firesale", options: .authenticationRequired)
        let stop = UNNotificationAction(identifier: NotificationPolicy.stopAction, title: "Stop firesale", options: [.authenticationRequired, .destructive])
        let inbox = UNNotificationAction(identifier: "OPEN_INBOX", title: "Open inbox", options: .foreground)
        let queue = UNNotificationAction(identifier: NotificationPolicy.queueAction, title: "Queue", options: .authenticationRequired)
        UNUserNotificationCenter.current().setNotificationCategories([
            UNNotificationCategory(identifier: NotificationPolicy.queueCategory, actions: [queue, inbox], intentIdentifiers: []),
            UNNotificationCategory(identifier: NotificationPolicy.inboxCategory, actions: [inbox], intentIdentifiers: []),
            UNNotificationCategory(identifier: NotificationPolicy.openCategory, actions: [open], intentIdentifiers: []),
            UNNotificationCategory(identifier: NotificationPolicy.startCategory, actions: [start, open], intentIdentifiers: []),
            UNNotificationCategory(identifier: NotificationPolicy.stopCategory, actions: [stop, open], intentIdentifiers: [])
        ])
        return true
    }
    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        PushState.shared.receivedToken(deviceToken.map { String(format: "%02x", $0) }.joined())
    }
    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        PushState.shared.registrationFailed()
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        [.banner, .list, .sound]
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                             withCompletionHandler completionHandler: @escaping @Sendable () -> Void) {
        Self.processResponse(Self.responseWork(response), completion: completionHandler)
    }

    // The async delegate bridge may finish on a cooperative executor. UIKit
    // snapshots the background scene synchronously from this completion.
    nonisolated static func processResponse(_ work: @escaping @Sendable () async -> Void,
                                            completion: @escaping @Sendable () -> Void) {
        Task { @MainActor in
            await work()
            completion()
        }
    }

    // Extract the sendable values before leaving the delegate callback.
    nonisolated private static func responseWork(_ response: UNNotificationResponse) -> @Sendable () async -> Void {
        if response.actionIdentifier == UNNotificationDismissActionIdentifier { return {} }
        if [NotificationPolicy.startAction, NotificationPolicy.stopAction, NotificationPolicy.queueAction].contains(response.actionIdentifier) {
            guard let pairing = try? KeychainPairingStore().load(),
                  let request = NotificationPolicy.request(actionIdentifier: response.actionIdentifier, info: response.notification.request.content.userInfo, pairing: pairing) else { return {} }
            return { await performAction(request, pairing: pairing) }
        }
        let kind = response.notification.request.content.userInfo["kind"] as? String
        let resets = response.notification.request.content.userInfo["resets"] as? String
        return { await MainActor.run { PushState.shared.openedResets = resets; PushState.shared.opened = (kind, UUID()) } }
    }

    nonisolated private static func performAction(_ request: NotificationActionRequest, pairing: PairingConfiguration) async {
        let gate = NotificationPairingGate(pairing: pairing)
        let core = CoreService(configuration: pairing)
        let outcome = await NotificationActionCoordinator.shared.execute(request, current: { gate.allowed() }) {
            try await core.performNotificationAction(request)
        }
        // A canceled native tunnel may still be unwinding. Cleanup must not
        // extend the user-notification callback's bounded action lifetime.
        Task { await core.close() }
        guard outcome != .stale, gate.allowed() else { return }
        let message: String
        switch outcome {
        case .success:
            switch request.operation {
            case .queue: message = "Follow-up queued"
            case .start: message = "Firesale started"
            case .stop: message = "Firesale stopped"
            }
        case .failed: message = "The action could not be confirmed. Open Redline to check before retrying."
        case .duplicate: message = "This action was already handled or is unavailable. Open Redline to check its result."
        case .stale: return
        }
        await MainActor.run {
            guard gate.allowed() else { return }
            PushState.shared.actionResult(message)
            let content = UNMutableNotificationContent()
            content.title = "Redline"; content.body = message
            content.categoryIdentifier = NotificationPolicy.openCategory
            content.threadIdentifier = "redline"
            if request.operation == .queue { content.userInfo["kind"] = "followup" }
            // Queue this on the same actor as unpair's notification removal.
            // No credential, account target or private text is copied.
            UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "redline-action-\(request.deliveryID)", content: content, trigger: nil)) { _ in }
        }
    }
}
