import Foundation

public enum AccountProvider: String, CaseIterable, Sendable, Identifiable {
    case claude, codex
    public var id: String { rawValue }
    public var label: String { self == .claude ? "Claude" : "Codex" }
}
public struct AccountsView: Decodable, Sendable {
    public let accounts: [AccountEntry]
    public let restartRequired: Bool
}
public struct AccountEntry: Decodable, Sendable, Identifiable {
    public let id: String
    public let provider: String
    public let label: String
    public let reads: String
    public let editable: Bool
    public let disabled: Bool
    public let running: Bool
    public let pending: String?
    public let state: String
    public let tone: String
    public let lastError: String?
    public let signIn: String
}
public struct AccountDiscovery: Decodable, Sendable {
    public let provider: String
    public let cards: [DiscoveredCard]
    public let error: String?
    public let hint: String
}
public struct DiscoveredCard: Decodable, Sendable, Identifiable {
    public let id: String
    public let plan: String?
    public let stale: Bool
    public let hasWeekly: Bool
    public let error: String?
    public let linkedAccount: String?
    public var isLinked: Bool { linkedAccount?.isEmpty == false }
}
public enum AccountChange: Sendable {
    case add(id: String, provider: AccountProvider, label: String, card: String)
    case rename(id: String, label: String)
    case setDisabled(id: String, disabled: Bool)
    case remove(id: String)
}
public protocol AccountService: Sendable {
    func accounts() async throws -> AccountsView
    func discoverAccounts(provider: AccountProvider) async throws -> AccountDiscovery
    func changeAccount(_ change: AccountChange) async throws -> AccountsView
}
public enum AccountForm {
    public static func suggestedID(card: String) -> String {
        String(card.lowercased().replacingOccurrences(of: "@", with: "-").filter { $0.isASCII && ($0.isLetter || $0.isNumber || "-._".contains($0)) }.prefix(63))
    }
    public static func validID(_ id: String) -> Bool {
        id.range(of: #"^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$"#, options: .regularExpression) != nil
    }
}

/// Account changes are staged, just like the Mac: usage remains unchanged until
/// restart. No files, provider credentials, discovery process or network is used.
public actor DemoAccountService: AccountService {
    private var changes: [String: [String: Any]] = [:]
    public init() {}
    public func accounts() throws -> AccountsView {
        let usage = try MobileJSON.decode(UsageView.self, from: DemoService.fixture("usage"))
        var rows = usage.providers.map { account -> [String: Any] in
            ["id": account.id, "provider": account.provider, "label": account.name,
             "reads": "Example \(account.providerName) account on the Mac", "editable": account.id == "studio", "disabled": false,
             "running": true, "state": "Up to date", "tone": "good", "sign_in": "Sign in with the provider or OpenUsage on the Mac."]
        }
        for (id, change) in changes {
            if let index = rows.firstIndex(where: { $0["id"] as? String == id }) { rows[index].merge(change) { _, new in new } }
            else { rows.append(change) }
        }
        return try MobileJSON.decode(AccountsView.self, from: String(decoding: JSONSerialization.data(withJSONObject: ["accounts": rows, "restart_required": !changes.isEmpty]), as: UTF8.self))
    }
    public func discoverAccounts(provider: AccountProvider) throws -> AccountDiscovery {
        let current = try accounts()
        let cards: [[String: Any]] = ["\(provider.rawValue)@studio", "\(provider.rawValue)@new-example"].map { card in
            var row: [String: Any] = ["id": card, "plan": "Example plan", "stale": false, "has_weekly": true]
            if card.hasSuffix("@studio") && provider == .claude { row["linked_account"] = "studio" }
            if let linked = current.accounts.first(where: { $0.reads == "OpenUsage card \(card)" }) { row["linked_account"] = linked.id }
            return row
        }
        return try MobileJSON.decode(AccountDiscovery.self, from: String(decoding: JSONSerialization.data(withJSONObject: ["provider": provider.rawValue, "cards": cards, "hint": "These cards are synthetic. On a real Mac, sign in to OpenUsage first."]), as: UTF8.self))
    }
    public func changeAccount(_ change: AccountChange) throws -> AccountsView {
        let current = try accounts()
        switch change {
        case let .add(id, provider, label, card):
            guard AccountForm.validID(id), !current.accounts.contains(where: { $0.id == id }),
                  let found = try discoverAccounts(provider: provider).cards.first(where: { $0.id == card }), !found.isLinked else { throw DemoAccountError.refused }
            changes[id] = ["id": id, "provider": provider.rawValue, "label": label.isEmpty ? id : label, "reads": "OpenUsage card \(card)",
                           "editable": true, "disabled": false, "running": false, "pending": "add", "state": "Saved · restart Redline on the Mac to apply", "tone": "warn", "sign_in": "Sign in in OpenUsage on the Mac."]
        case let .rename(id, label):
            guard current.accounts.contains(where: { $0.id == id && $0.editable }) else { throw DemoAccountError.refused }
            changes[id, default: [:]].merge(["label": label.isEmpty ? id : label, "pending": "change", "state": "Saved · restart Redline on the Mac to apply", "tone": "warn"]) { _, new in new }
        case let .setDisabled(id, disabled):
            guard current.accounts.contains(where: { $0.id == id && $0.editable }) else { throw DemoAccountError.refused }
            changes[id, default: [:]].merge(["disabled": disabled, "pending": disabled ? "disable" : "enable", "state": "Saved · restart Redline on the Mac to apply", "tone": "warn"]) { _, new in new }
        case let .remove(id):
            guard current.accounts.contains(where: { $0.id == id && $0.editable && !$0.running }) else { throw DemoAccountError.inUse }
            changes.removeValue(forKey: id)
        }
        return try accounts()
    }
    private enum DemoAccountError: LocalizedError {
        case refused, inUse
        var errorDescription: String? { self == .inUse ? "This example account is used by task profiles. Switch it off instead." : "This account change is unavailable. Refresh the example accounts." }
    }
}
