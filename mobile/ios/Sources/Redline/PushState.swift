import SwiftUI
import RedlineMobileKit
@preconcurrency import UserNotifications

protocol PushRegistrationService: Sendable {
    func registerPush(token: String, sandbox: Bool) async throws -> String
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
    private var token: String?
    private var attempted: UUID?
    /// Each opened notification is a new event, so repeating the same kind still navigates.
    var opened: (kind: String?, id: UUID)?

    init(defaults: UserDefaults = .standard,
         unregister: @escaping @MainActor () -> Void = { UIApplication.shared.unregisterForRemoteNotifications() }) {
        self.defaults = defaults
        self.unregister = unregister
        enabled = defaults.bool(forKey: "notificationsEnabled")
        lastActionResult = defaults.string(forKey: "lastNotificationActionResult")
        status = defaults.bool(forKey: "notificationsEnabled") ? "Checking alert registration…" : "Notifications are off"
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
        defaults.removeObject(forKey: "lastNotificationActionResult")
        defaults.removeObject(forKey: "notificationActionClaims")
        lastActionResult = nil
        opened = nil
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
            let delivery = try await desktop.registerPush(token: token, sandbox: sandbox)
            guard identity == request else { return }
            defaults.removeObject(forKey: "pushRemovalPending")
            switch delivery {
            case "configured": status = "Alerts are configured on your Mac. Delivery is unverified."
            case "notifications_disabled": status = "Enable notifications on your Mac, then refresh registration."
            case "push_unavailable": status = "Set up push delivery on your Mac, then refresh registration."
            default: status = "Device registered. Update Redline on your Mac to check delivery settings."
            }
        } catch {
            guard identity == request else { return }
            attempted = nil
            status = "Alert registration failed. Reconnect to your Mac and try again."
        }
    }
}

final class PushAppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        let open = UNNotificationAction(identifier: "OPEN_REDLINE", title: "Open Redline", options: .foreground)
        let start = UNNotificationAction(identifier: NotificationPolicy.startAction, title: "Start firesale", options: .authenticationRequired)
        let stop = UNNotificationAction(identifier: NotificationPolicy.stopAction, title: "Stop firesale", options: [.authenticationRequired, .destructive])
        UNUserNotificationCenter.current().setNotificationCategories([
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
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        if response.actionIdentifier == UNNotificationDismissActionIdentifier { return }
        if response.actionIdentifier == NotificationPolicy.startAction || response.actionIdentifier == NotificationPolicy.stopAction {
            guard let pairing = try? KeychainPairingStore().load(),
                  let request = NotificationPolicy.request(actionIdentifier: response.actionIdentifier, info: response.notification.request.content.userInfo, pairing: pairing) else { return }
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
            case .success: message = request.operation == .start ? "Firesale started" : "Firesale stopped"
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
                // Queue this on the same actor as unpair's notification removal.
                // No credential, account target or private text is copied.
                UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "redline-action-\(request.deliveryID)", content: content, trigger: nil)) { _ in }
            }
            return
        }
        let kind = response.notification.request.content.userInfo["kind"] as? String
        await MainActor.run { PushState.shared.opened = (kind, UUID()) }
    }
}
