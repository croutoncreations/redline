import Foundation
import CoreFoundation
import CryptoKit

public struct NotificationDelivery: Decodable, Sendable {
    public let id: Int64
    public let title: String
    public let message: String
    public let eventType: String?
    public let data: [String: String]?
    public let createdAt: String?
    public var firesaleAction: NotificationFiresaleAction? {
        let data = data ?? [:]
        let action: NotificationFiresaleAction
        if eventType == "firesale.started", data["trigger"] == "manual" {
            action = .init(operation: .stop, target: data["account"] ?? "", manual: true, duration: .fifteenMinutes)
        } else if eventType == "reset.announced", ["PROMISED", "SCHEDULED"].contains(data["kind"] ?? ""), data["retracted"] != "true" {
            if let target = data["manual_account"], !target.isEmpty {
                guard let duration = FiresaleDuration(rawValue: data["manual_for"] ?? "15m") else { return nil }
                action = .init(operation: .start, target: target, manual: true, duration: duration)
            } else { action = .init(operation: .start, target: data["key"] ?? "", manual: false, duration: .fifteenMinutes) }
        } else if eventType == "firesale.started" {
            action = .init(operation: .stop, target: data["announcement_key"] ?? "", manual: false, duration: .fifteenMinutes)
        } else { return nil }
        guard !action.target.isEmpty, action.target.utf8.count <= 512,
              action.target.trimmingCharacters(in: .whitespacesAndNewlines) == action.target,
              !action.target.contains("\r"), !action.target.contains("\n") else { return nil }
        return action
    }
}

public enum NotificationOperation: String, Sendable { case start, stop }
public struct NotificationFiresaleAction: Sendable, Equatable {
    public let operation: NotificationOperation
    public let target: String
    public let manual: Bool
    public let duration: FiresaleDuration
}
public struct NotificationActionRequest: Sendable, Equatable {
    public let deliveryID: Int64
    public let operation: NotificationOperation
    public let pairingBinding: String
    public init(deliveryID: Int64, operation: NotificationOperation, pairingBinding: String) {
        self.deliveryID = deliveryID; self.operation = operation; self.pairingBinding = pairingBinding
    }
    public var ledgerKey: String { pairingBinding + ":" + String(deliveryID) + ":" + operation.rawValue }
}

public enum NotificationPolicy {
    public static let genericTitle = "Redline"
    public static let genericMessage = "A Redline update is available. Open the app to view it."
    public static let openCategory = "REDLINE_UPDATE"
    public static let startCategory = "REDLINE_FIRE_START"
    public static let stopCategory = "REDLINE_FIRE_STOP"
    public static let startAction = "START_REDLINE_FIRESALE"
    public static let stopAction = "STOP_REDLINE_FIRESALE"
    public static func pairingBinding(_ pairing: PairingConfiguration) -> String {
        let encoder = JSONEncoder(); encoder.outputFormatting = .sortedKeys
        guard let bytes = try? encoder.encode(pairing) else { return "" }
        return SHA256.hash(data: bytes).map { String(format: "%02x", $0) }.joined()
    }
    public static func request(actionIdentifier: String, info: [AnyHashable: Any], pairing: PairingConfiguration) -> NotificationActionRequest? {
        let operation: NotificationOperation
        if actionIdentifier == startAction { operation = .start }
        else if actionIdentifier == stopAction { operation = .stop }
        else { return nil }
        guard let id = deliveryID(info), let binding = info["redline_pairing"] as? String,
              binding == pairingBinding(pairing), info["redline_action"] as? String == operation.rawValue else { return nil }
        return .init(deliveryID: id, operation: operation, pairingBinding: binding)
    }
    public static func isFresh(_ delivery: NotificationDelivery, now: Date = Date()) -> Bool {
        guard let at = DisplayTime.date(delivery.createdAt) else { return false }
        return at <= now.addingTimeInterval(300) && now.timeIntervalSince(at) <= 86400
    }
    /// APNs metadata selects a delivery, never a URL, credential, or action.
    public static func deliveryID(_ info: [AnyHashable: Any]) -> Int64? {
        let value: String
        if let string = info["delivery_id"] as? String { value = string }
        else if let number = info["delivery_id"] as? NSNumber, CFGetTypeID(number) != CFBooleanGetTypeID() { value = number.stringValue }
        else { return nil }
        guard value.range(of: #"^[0-9]{1,16}$"#, options: .regularExpression) != nil,
              let id = Int64(value), id > 0, id <= 9_007_199_254_740_991 else { return nil }
        return id
    }
    public static func matching(_ id: Int64, in deliveries: [NotificationDelivery]) -> NotificationDelivery? {
        deliveries.first { $0.id == id }
    }
}
