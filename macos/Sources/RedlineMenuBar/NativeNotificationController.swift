import AppKit
import RedlineKit
import UserNotifications

@MainActor
final class NativeNotificationController {
    private let center = UNUserNotificationCenter.current()
    private let responseDelegate: NotificationResponseDelegate
    private var tracker = RunNotificationTracker()
    private let preferences: NotificationPreferences
    private let settingsModel: NotificationSettingsModel
    private lazy var settingsWindow = NotificationSettingsWindowController(
        model: settingsModel,
        onActivate: { [weak self] in Task { await self?.refreshAuthorization() } }
    )
    private let client: RedlineAPIClient
    private let defaults: UserDefaults
    private static let deliveryIDKey = "redline.notifications.highestDeliveryID"
    private var deliveryTracker: DeliveryNotificationTracker
    private var polling = false

    init(client: RedlineAPIClient, defaults: UserDefaults = .standard, onOpenRun: @escaping @MainActor (String) -> Void, onOpenDashboard: @escaping @MainActor (String?) -> Void) {
        self.client = client
        self.defaults = defaults
        preferences = NotificationPreferences(defaults: defaults)
        settingsModel = NotificationSettingsModel(preferences: preferences)
        let highestID = (defaults.object(forKey: Self.deliveryIDKey) as? NSNumber)?.int64Value
        deliveryTracker = DeliveryNotificationTracker(highestID: highestID)
        responseDelegate = NotificationResponseDelegate(onOpenRun: onOpenRun, onOpenDashboard: onOpenDashboard)
        center.delegate = responseDelegate
        Task { await refreshAuthorization() }
    }

    func observe(_ snapshot: DashboardSnapshot) {
        let events = tracker.observe(snapshot.runs)
        Task {
            // Read each time: permission can change in System Settings while
            // Redline stays in the background.
            let authorized = await refreshAuthorization()
            if authorized {
                for event in events where preferences.allows(event) {
                    let taskName = snapshot.tasks.first { $0.id == event.taskID }?.name ?? event.taskID
                    deliver(event, taskName: taskName)
                }
            }
            await pollDeliveries(authorized: authorized)
        }
    }

    /// Without permission, deliveries are acknowledged unseen, as job alerts
    /// are, so allowing notifications later does not replay a backlog.
    private func pollDeliveries(authorized: Bool) async {
        guard !polling else { return }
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
                if authorized && preferences.allows(event) {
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
        content.body = event.localizedMessage()
        content.sound = event.hasSound ? .default : nil
        content.userInfo = ["open_dashboard": true]
        if let route = event.dashboardRoute { content.userInfo["dashboard_route"] = route }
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
            Task { @MainActor in await self?.refreshAuthorization() }
        }
    }

    @discardableResult
    private func refreshAuthorization() async -> Bool {
        let permission: NotificationSettingsModel.Permission = await withCheckedContinuation { continuation in
            center.getNotificationSettings { settings in
                switch settings.authorizationStatus {
                case .authorized, .provisional: continuation.resume(returning: .allowed)
                case .denied: continuation.resume(returning: .denied)
                default: continuation.resume(returning: .unknown)
                }
            }
        }
        if settingsModel.permission != permission { settingsModel.permission = permission }
        return permission == .allowed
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
    private let onOpenDashboard: @MainActor (String?) -> Void

    init(onOpenRun: @escaping @MainActor (String) -> Void, onOpenDashboard: @escaping @MainActor (String?) -> Void) {
        self.onOpenRun = onOpenRun
        self.onOpenDashboard = onOpenDashboard
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse
    ) async {
        let info = response.notification.request.content.userInfo
        if info["open_dashboard"] as? Bool == true {
            await onOpenDashboard(info["dashboard_route"] as? String)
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
