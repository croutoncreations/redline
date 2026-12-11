import Foundation

/// One card in the menu-bar popover, in the service's order.
public enum PopoverCard: Sendable, Equatable, Identifiable {
    /// Two or more Claude accounts, shown together as the account tray.
    case claudeTray
    /// Consecutive subscription accounts, laid out side by side when there
    /// are few enough, otherwise stacked.
    case providers([String])
    /// An API credits account: dollars, not windows, so its own card.
    case credits(String)

    public var id: String {
        switch self {
        case .claudeTray: "claude-tray"
        case .providers(let ids): "providers:" + ids.joined(separator: ",")
        case .credits(let id): "credits:" + id
        }
    }

    /// The popover's cards in the service's order (see `providers[]` in
    /// docs/api.md), so the account most in need of a look is at the top,
    /// as on the phone and the web. Several Claude accounts become one tray
    /// where the first of them ranks; neighbouring subscription accounts
    /// share a group so the popover can lay them out together.
    public static func ordered(_ snapshot: DashboardSnapshot) -> [PopoverCard] {
        let claudeCount = snapshot.providers.filter { $0.provider.lowercased() == "claude" }.count
        var cards: [PopoverCard] = []
        for provider in snapshot.providers {
            if claudeCount >= 2 && provider.provider.lowercased() == "claude" {
                if !cards.contains(.claudeTray) { cards.append(.claudeTray) }
            } else if provider.isAPICredits {
                cards.append(.credits(provider.id))
            } else if case .providers(let ids) = cards.last {
                cards[cards.count - 1] = .providers(ids + [provider.id])
            } else {
                cards.append(.providers([provider.id]))
            }
        }
        return cards
    }
}
