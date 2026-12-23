import AppKit
import RedlineKit
import UserNotifications

@MainActor
final class NativeNotificationController {
    private let center = UNUserNotificationCenter.current()
    private let responseDelegate: NotificationResponseDelegate
    private var tracker = RunNotificationTracker()
    private var authorized = false
    private let preferences: NotificationPreferences
    private let settingsModel: NotificationSettingsModel
    private lazy var settingsWindow = NotificationSettingsWindowController(
        model: settingsModel,
        onActivate: { [weak self] in self?.refreshAuthorization() }
    )
    private let client: RedlineAPIClient
    private let defaults: UserDefaults
    private static let deliveryIDKey = "redline.notifications.highestDeliveryID"
    private var deliveryTracker: DeliveryNotificationTracker
    private var polling = false

    init(client: RedlineAPIClient, defaults: UserDefaults = .standard, onOpenRun: @escaping @MainActor (String) -> Void, onOpenDashboard: @escaping @MainActor () -> Void) {
        self.client = client
        self.defaults = defaults
        preferences = NotificationPreferences(defaults: defaults)
        settingsModel = NotificationSettingsModel(preferences: preferences)
        let highestID = (defaults.object(forKey: Self.deliveryIDKey) as? NSNumber)?.int64Value
        deliveryTracker = DeliveryNotificationTracker(highestID: highestID)
        responseDelegate = NotificationResponseDelegate(onOpenRun: onOpenRun, onOpenDashboard: onOpenDashboard)
        center.delegate = responseDelegate
        refreshAuthorization()
    }

    func observe(_ snapshot: DashboardSnapshot) {
        let events = tracker.observe(snapshot.runs)
        guard authorized else { return }
        Task { await pollDeliveries() }
        for event in events where preferences.allows(event) {
            let taskName = snapshot.tasks.first { $0.id == event.taskID }?.name ?? event.taskID
            deliver(event, taskName: taskName)
        }
    }

    private func pollDeliveries() async {
        guard authorized, !polling else { return }
        polling = true
        defer { polling = false }
        if deliveryTracker.highestID == nil {
            guard let deliveries = try? await client.notifications() else { return }
            deliveryTracker.seed(deliveries)
            persistDeliveryCursor()
            return
        }
        let limit = DeliveryNotificationTracker.pageLimit
        for _ in 0..<DeliveryNotificationTracker.maxPagesPerPoll {
            guard let deliveries = try? await client.notifications(afterID: deliveryTracker.highestID, limit: limit) else { return }
            var outcomes: [(id: Int64, handled: Bool)] = []
            for event in deliveryTracker.pending(deliveries) {
                let handled: Bool
                if preferences.allows(event) {
                    handled = await enqueue(event)
                } else {
                    // Acknowledged, so switching a category back on does not
                    // replay what was muted.
                    handled = true
                }
                outcomes.append((id: event.id, handled: handled))
                if !handled { break }
            }
            let allHandled = deliveryTracker.record(outcomes)
            persistDeliveryCursor()
            if !allHandled || deliveries.count < limit { return }
        }
    }

    private func persistDeliveryCursor() {
        if let highestID = deliveryTracker.highestID {
            defaults.set(highestID, forKey: Self.deliveryIDKey)
        }
    }

    private func enqueue(_ event: NotificationDelivery) async -> Bool {
        let content = UNMutableNotificationContent()
        content.title = event.title
        content.body = event.message
        content.sound = event.hasSound ? .default : nil
        content.userInfo = ["open_dashboard": true]
        let identifier = event.identifier
        let request = UNNotificationRequest(identifier: identifier, content: content, trigger: nil)
        // Call from the main actor inside the continuation: the async add overload
        // sends the non-Sendable center across isolation under strict concurrency.
        return await withCheckedContinuation { continuation in
            center.add(request) { error in
                if let error {
                    NSLog("Redline notification %@ failed: %@", identifier, error.localizedDescription)
                }
                continuation.resume(returning: error == nil)
            }
        }
    }

    /// Opens the settings window, asking macOS for permission the first time.
    func showSettings() {
        settingsWindow.show()
        // Returns the existing answer without prompting once one was given.
        center.requestAuthorization(options: [.alert, .sound]) { [weak self] _, error in
            if let error {
                NSLog("Redline notification permission request failed: %@", error.localizedDescription)
            }
            Task { @MainActor in self?.refreshAuthorization() }
        }
    }

    private func refreshAuthorization() {
        center.getNotificationSettings { [weak self] settings in
            let status = settings.authorizationStatus
            let isAuthorized = status == .authorized || status == .provisional
            let isDenied = status == .denied
            Task { @MainActor in
                self?.authorized = isAuthorized
                self?.settingsModel.permission = isAuthorized ? .allowed : isDenied ? .denied : .unknown
            }
        }
    }

    private func deliver(_ event: RunNotificationEvent, taskName: String) {
        let content = UNMutableNotificationContent()
        switch event.state {
        case "running":
            content.title = "Redline job started"
        case "completed":
            content.title = "Redline job completed"
        case "failed" where event.isUsageLimited:
            content.title = "Redline job paused at usage limit"
        default:
            content.title = "Redline job failed"
        }
        content.body = "\(taskName) · \(event.providerAccountID)" + (event.error.map { "\n\($0)" } ?? "")
        if event.isUsageLimited {
            content.body += "\nIt resumes automatically after the limit resets."
        }
        content.sound = event.state == "failed" && !event.isUsageLimited ? .default : nil
        content.userInfo = ["run_id": event.runID]
        center.add(UNNotificationRequest(identifier: "redline-run-\(event.runID)", content: content, trigger: nil))
    }
}

private final class NotificationResponseDelegate: NSObject, UNUserNotificationCenterDelegate, @unchecked Sendable {
    private let onOpenRun: @MainActor (String) -> Void
    private let onOpenDashboard: @MainActor () -> Void

    init(onOpenRun: @escaping @MainActor (String) -> Void, onOpenDashboard: @escaping @MainActor () -> Void) {
        self.onOpenRun = onOpenRun
        self.onOpenDashboard = onOpenDashboard
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse
    ) async {
        let info = response.notification.request.content.userInfo
        if info["open_dashboard"] as? Bool == true {
            await onOpenDashboard()
        } else if let runID = info["run_id"] as? String {
            await onOpenRun(runID)
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        notification.request.content.sound == nil ? [.banner, .list] : [.banner, .list, .sound]
    }
}
