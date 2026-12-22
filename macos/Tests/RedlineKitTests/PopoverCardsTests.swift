import Foundation
import Testing
@testable import RedlineKit

/// Synthetic accounts only. The service sends them in display order; the
/// popover keeps it.
private func snapshot(_ accounts: [(id: String, provider: String)]) throws -> DashboardSnapshot {
    let providers = accounts.map { #"{"id":"\#($0.id)","provider":"\#($0.provider)","account_status":"ok"}"# }
    return try DashboardSnapshot.decode(Data("""
    {"health":{"status":"healthy","window":"24h","active_runs":0,"dispatch_errors":0},
     "scheduler":{"enabled":true,"running":false},
     "providers":[\(providers.joined(separator: ","))]}
    """.utf8))
}

@Test func popoverCardsKeepTheServicesOrder() throws {
    // Codex is losing allowance soonest, so it leads; the Claude tray sits
    // where its first account ranks; a credits account is not pushed last.
    let cards = PopoverCard.ordered(try snapshot([
        ("codex-main", "codex"),
        ("claude-steve", "claude"),
        ("openai-credits", "openai-api-credits"),
        ("claude-joe", "claude"),
        ("cursor-main", "cursor"),
    ]))
    #expect(cards == [
        .providers(["codex-main"]),
        .claudeTray,
        .credits("openai-credits"),
        .providers(["cursor-main"]),
    ])
}

@Test func neighbouringSubscriptionAccountsShareARowGroup() throws {
    let cards = PopoverCard.ordered(try snapshot([
        ("claude-main", "claude"), ("codex-main", "codex"), ("cursor-main", "cursor"),
    ]))
    // One Claude account keeps its ordinary card, grouped with its neighbours.
    #expect(cards == [.providers(["claude-main", "codex-main", "cursor-main"])])
}

@Test func noAccountsMeansNoCards() throws {
    #expect(PopoverCard.ordered(try snapshot([])).isEmpty)
}
