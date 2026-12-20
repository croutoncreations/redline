import Foundation
import Testing
import RedlineKit
@testable import RedlineMenuBar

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
    let source = try snapshot([
        ("codex-main", "codex"),
        ("claude-steve", "claude"),
        ("openai-credits", "openai-api-credits"),
        ("claude-joe", "claude"),
        ("cursor-main", "cursor"),
    ])
    #expect(TrayItem.items(source).map(\.id) == source.providers.map { "account:" + $0.id })
}

@Test func creditAndSubscriptionAccountsShareTheGrid() throws {
    let source = try snapshot([
        ("claude-main", "claude"), ("credits", "openai-api-credits"), ("cursor-main", "cursor"),
    ])
    #expect(UsageLayout(count: TrayItem.items(source).count) == .grid)
}

@Test func noAccountsMeansNoCards() throws {
    #expect(TrayItem.items(try snapshot([])).isEmpty)
}
