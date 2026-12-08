import SwiftUI
import RedlineMobileKit
@preconcurrency import UserNotifications

@MainActor @Observable
final class PushState {
    static let shared = PushState()
    var enabled = UserDefaults.standard.bool(forKey: "notificationsEnabled")
    var token: String?
    var status = "Notifications are off"
    /// Each opened notification is a new event, so repeating the same kind still navigates.
    var opened: (kind: String?, id: UUID)?
    var lastActionResult = UserDefaults.standard.string(forKey: "lastNotificationActionResult")
    func actionResult(_ message: String) {
        lastActionResult = message
        UserDefaults.standard.set(message, forKey: "lastNotificationActionResult")
    }
    func enable() async {
        do {
            let allowed = try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .badge, .sound])
            guard allowed else { status = "Allow notifications for Redline in Settings to receive alerts."; return }
            enabled = true; UserDefaults.standard.set(true, forKey: "notificationsEnabled")
            status = "Registering for alerts…"
            UIApplication.shared.registerForRemoteNotifications()
        } catch { status = "Notification permission could not be requested." }
    }
    func prepare() async {
        guard enabled else { return }
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        if settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional {
            UIApplication.shared.registerForRemoteNotifications()
        } else { status = "Notifications for Redline are turned off in Settings." }
    }
    func disable() {
        enabled = false; token = nil
        UserDefaults.standard.set(false, forKey: "notificationsEnabled")
        UIApplication.shared.unregisterForRemoteNotifications()
        status = "Notifications are off"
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
        PushState.shared.token = deviceToken.map { String(format: "%02x", $0) }.joined()
    }
    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        PushState.shared.status = "Push registration is unavailable. Check this build’s signing and Push Notifications capability."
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
