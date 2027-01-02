import Foundation
@preconcurrency import UserNotifications
import RedlineMobileKit

/// A visible generic alert survives missing credentials, an offline Mac, denied
/// Keychain access, or the extension deadline. No notification content goes to APNs.
final class NotificationService: UNNotificationServiceExtension, @unchecked Sendable {
    private let lock = NSLock()
    private var handler: ((UNNotificationContent) -> Void)?
    private var content: UNMutableNotificationContent?
    private var work: Task<Void, Never>?
    private var deadline: Task<Void, Never>?
    private var generation: UUID?

    override func didReceive(_ request: UNNotificationRequest, withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void) {
        finish()
        let generation = UUID()
        let fallback = (request.content.mutableCopy() as? UNMutableNotificationContent) ?? UNMutableNotificationContent()
        fallback.title = NotificationPolicy.genericTitle
        fallback.body = NotificationPolicy.genericMessage
        fallback.categoryIdentifier = NotificationPolicy.openCategory
        // Preserve only the opaque cursor and coarse kind. Never trust incoming
        // action targets, pairing stamps, or a custom action category.
        var info: [AnyHashable: Any] = [:]
        if let id = NotificationPolicy.deliveryID(request.content.userInfo) { info["delivery_id"] = String(id) }
        if let kind = request.content.userInfo["kind"] as? String, ["reset", "firesale", "job", "test"].contains(kind) { info["kind"] = kind }
        fallback.userInfo = info
        lock.lock(); self.generation = generation; handler = contentHandler; content = fallback; lock.unlock()
        guard let id = NotificationPolicy.deliveryID(request.content.userInfo),
              let configuration = try? KeychainPairingStore().load() else { finish(generation: generation); return }
        let timer = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(10)) } catch { return }
            self?.finish(generation: generation)
        }
        let task = Task.detached { [weak self] in
            let core = CoreService(configuration: configuration)
            defer { Task { await core.close() } }
            do {
                let deliveries = try await core.notifications(after: id - 1)
                // A re-pair/unpair during the fetch must not display the old Mac's text.
                let current = try KeychainPairingStore().load()
                guard !Task.isCancelled, current == configuration,
                      let delivery = NotificationPolicy.matching(id, in: deliveries) else { self?.finish(generation: generation); return }
                self?.finish(generation: generation, title: delivery.displayTitle, message: delivery.localizedMessage(), topic: delivery.topic, resets: delivery.resetsTarget,
                             action: NotificationPolicy.isFresh(delivery) ? delivery.operation : nil,
                             binding: NotificationPolicy.pairingBinding(configuration))
            } catch { self?.finish(generation: generation) }
        }
        lock.lock()
        let active = handler != nil && self.generation == generation
        if active { deadline = timer; work = task }
        lock.unlock()
        if !active { timer.cancel(); task.cancel() }
    }
    override func serviceExtensionTimeWillExpire() { finish() }
    private func finish(generation expected: UUID? = nil, title: String? = nil, message: String? = nil, topic: NotificationTopic? = nil, resets: String? = nil,
                        action: NotificationOperation? = nil, binding: String? = nil) {
        lock.lock()
        // An earlier request may finish after cancellation. It must never consume
        // the next notification's handler or replace its content.
        if let expected, generation != expected { lock.unlock(); return }
        guard let handler, let content else { lock.unlock(); return }
        self.handler = nil; self.content = nil; generation = nil
        let deadline = self.deadline, work = self.work
        self.deadline = nil; self.work = nil
        if let title, !title.isEmpty { content.title = title }
        if let message, !message.isEmpty { content.body = message }
        if let topic { content.threadIdentifier = "redline." + topic.rawValue }
        if let resets { content.userInfo["resets"] = resets }
        if topic == .followups {
            content.categoryIdentifier = NotificationPolicy.inboxCategory
            content.userInfo["kind"] = "followup"
        }
        if let action, let binding, !binding.isEmpty {
            switch action {
            case .queue: content.categoryIdentifier = NotificationPolicy.queueCategory
            case .start: content.categoryIdentifier = NotificationPolicy.startCategory
            case .stop: content.categoryIdentifier = NotificationPolicy.stopCategory
            }
            content.userInfo["redline_pairing"] = binding
            content.userInfo["redline_action"] = action.rawValue
        }
        lock.unlock()
        deadline?.cancel(); work?.cancel()
        handler(content)
    }
}
