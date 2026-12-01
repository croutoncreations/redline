import Foundation
import Testing
@testable import RedlineKit

/// An announced Codex reset reaches the menu bar per account; an older
/// service sends none, and a passed deadline is not promised again.
@Test func providerSummaryDecodesPendingResetAndDropsPassedDeadline() throws {
    let data = Data(#"""
    {"health":{"status":"ok","window":"24h0m0s","active_runs":0,"dispatch_errors":0},"scheduler":{"enabled":true,"running":false},"providers":[
      {"id":"codex-main","provider":"codex","pending_reset":{"kind":"PROMISED","expected_by":"2026-12-01T21:00:00Z","source":"thsottiaux","url":"https://x.com/thsottiaux/status/1","firesale":true}},
      {"id":"claude-main","provider":"claude"}
    ]}
    """#.utf8)
    let providers = try DashboardSnapshot.decode(data).providers
    let reset = try #require(providers[0].pendingReset)
    #expect(reset.kind == "PROMISED")
    #expect(reset.source == "thsottiaux")
    #expect(reset.firesale)
    #expect(providers[1].pendingReset == nil)

    let before = ISO8601DateFormatter().date(from: "2026-12-01T20:00:00Z")!
    let after = ISO8601DateFormatter().date(from: "2026-12-01T21:00:01Z")!
    #expect(providers[0].pendingResetDeadline(now: before) != nil)
    #expect(providers[0].pendingResetDeadline(now: after) == nil)
}
