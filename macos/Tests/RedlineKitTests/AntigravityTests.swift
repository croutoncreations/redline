import Foundation
import Testing
@testable import RedlineKit

@Test func antigravityAccountsAreNamedAndNameTheirCLI() throws {
    let json = #"""
    {"health":{"status":"ok","window":"24h0m0s","active_runs":0,"dispatch_errors":0},"scheduler":{"enabled":true,"running":false},
     "providers":[
      {"id":"agy-gemini","provider":"antigravity","antigravity_pool":"gemini","snapshot":{"weekly":{"remaining":0.96,"resets_at":"2026-12-18T20:16:45Z","period_seconds":604800},"short":{"remaining":0.84,"resets_at":"2026-12-12T01:16:45Z"},"source":"native"}},
      {"id":"agy-out","provider":"antigravity","snapshot_stale":true,"usage_source":{"reason":"signed_out"},"snapshot":{"weekly":{"remaining":0.5,"resets_at":"2026-12-18T20:16:45Z"}}},
      {"id":"agy-moved","provider":"antigravity","snapshot_stale":true,"usage_source":{"reason":"account_mismatch"},"snapshot":{"weekly":{"remaining":0.5,"resets_at":"2026-12-18T20:16:45Z"}}}]}
    """#
    let snapshot = try DashboardSnapshot.decode(Data(json.utf8))
    let gemini = try #require(snapshot.providers.first { $0.id == "agy-gemini" })
    #expect(gemini.displayName == "Antigravity")
    #expect(gemini.accountWindowLabel == "Weekly")
    #expect(gemini.weeklyPercent == 96)
    #expect(gemini.shortPercent == 84)
    let signedOut = try #require(snapshot.providers.first { $0.id == "agy-out" })
    #expect(signedOut.staleSummary == "Antigravity CLI is signed out · run agy login")
    let moved = try #require(snapshot.providers.first { $0.id == "agy-moved" })
    #expect(moved.staleSummary.contains("Google accounts"))
    #expect(ProviderRecovery.loginCommand(for: "antigravity") == "agy login")
}
