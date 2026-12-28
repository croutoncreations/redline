import Foundation
import Testing
@testable import RedlineKit

struct TrayCapacityTests {
    let now = Date(timeIntervalSince1970: 1800000000)

    func stamp(_ seconds: Int) -> String {
        ISO8601DateFormatter().string(from: now.addingTimeInterval(Double(seconds)))
    }

    @Test func elapsedBankedDeadlineInvalidatesTheWholeReading() throws {
        let json = #"{"id":"demo","provider":"claude","account_status":"ok","snapshot":{"banked_resets":2,"banked_resets_expire_at":"\#(stamp(-1))","banked_resets_expiries":["\#(stamp(-1))","\#(stamp(500))"]}}"#
        let account = try JSONDecoder().decode(ProviderSummary.self, from: Data(json.utf8))
        let row = AccountTrayRow(account: account, now: now)
        #expect(row.credits?.hasPrefix("was 2") == true)
        #expect(row.spoken.contains("1 since expired"))
        let badge = try #require(TrayResetBadge(account.snapshot, status: .ok, now: now))
        #expect(badge.stale && !badge.soon && badge.expiry == nil)
        let single = UsageSnapshot(short: nil, weekly: nil, allowances: [], source: nil, bankedResets: 1, bankedResetsExpireAt: stamp(0))
        #expect(TrayResetBadge(single, status: .ok, now: now)?.stale == true)
    }

    @Test func nearestFutureDeadlineAndStaleBalance() throws {
        let snapshot = UsageSnapshot(short: nil, weekly: nil, allowances: [], source: nil, bankedResets: 2,
                                     bankedResetsExpireAt: stamp(-10), bankedResetsExpiries: [stamp(120000), stamp(64800)])
        let badge = try #require(TrayResetBadge(snapshot, status: .ok, now: now))
        #expect(badge.soon && badge.expiry == "18h")
        let stale = try #require(TrayResetBadge(snapshot, status: .stale, now: now))
        #expect(stale.stale && stale.count == 2 && !stale.soon && stale.expiry == nil)
        #expect(TrayResetBadge(snapshot, status: .signedOut, now: now) == nil)
        #expect(TrayResetBadge(nil, status: .ok, now: now) == nil)
    }

    @Test func roundedMinutesRollOverToAnHour() {
        func expiry(_ seconds: Int) -> String? {
            let snapshot = UsageSnapshot(short: nil, weekly: nil, allowances: [], source: nil, bankedResets: 1, bankedResetsExpireAt: stamp(seconds))
            return TrayResetBadge(snapshot, status: .ok, now: now)?.expiry
        }
        #expect(expiry(59 * 60) == "59m")
        #expect(expiry(59 * 60 + 1) == "1h")
        #expect(expiry(3599) == "1h")
        #expect(expiry(3600) == "1h")
        #expect(expiry(3601) == "2h")
    }

    @Test func partialBreakdownCannotOverrideSummary() throws {
        let partial = [BankedResetDetail(id: "a", expiresAt: stamp(60), resetsLeft: 1)]
        let balance = UsageSnapshot(short: nil, weekly: nil, allowances: [], source: nil, bankedResets: 2,
                                    bankedResetsExpireAt: stamp(172800), bankedResetDetails: partial)
        #expect(TrayResetBadge(balance, status: .ok, now: now)?.soon == false)
        let missing = UsageSnapshot(short: nil, weekly: nil, allowances: [], source: nil, bankedResets: 2, bankedResetDetails: partial)
        #expect(TrayResetBadge(missing, status: .ok, now: now)?.expiry == nil)
    }

    @Test func grantDeadlinesExcludePausedAndFutureGrants() throws {
        let grants = [BankedResetDetail(id: "a", expiresAt: stamp(60), resetsLeft: 1, paused: true),
                      BankedResetDetail(id: "b", expiresAt: stamp(120), startsAt: stamp(70), resetsLeft: 1),
                      BankedResetDetail(id: "c", kind: "fable", expiresAt: stamp(86400), resetsLeft: 1)]
        let snapshot = UsageSnapshot(short: nil, weekly: nil, allowances: [], source: nil,
                                     bankedResets: 1, bankedResetDetails: grants)
        let badge = try #require(TrayResetBadge(snapshot, status: .ok, now: now))
        #expect(badge.soon && badge.expiry == "24h")
        #expect(TrayResetBadge(snapshot, status: .ok, now: now.addingTimeInterval(-1))?.soon == false)
    }

    @Test func meterUsesPeriodAndSkipsUnavailablePace() {
        func meter(_ left: Int?, seconds: Int) -> TrayMeter {
            let raw = UsageWindow(remaining: 0.5, resetsAt: stamp(seconds), periodSeconds: 18000)
            let window = AccountTrayWindow(value: "", reset: "", detail: "", spoken: "", percent: left, outOfDate: left == nil)
            return TrayMeter(window, raw, label: "5-hour", period: 604800, now: now)
        }
        #expect(meter(65, seconds: 9000).signedGap == "+15")
        #expect(meter(50, seconds: 9000).signedGap == "0")
        #expect(meter(45, seconds: 9000).signedGap == "−5")
        #expect(meter(nil, seconds: 9000).signedGap == "—")
        #expect(meter(nil, seconds: 9000).resetText == "last known")
        #expect(meter(65, seconds: 9000).pace == "15 pts spare")
        #expect(meter(45, seconds: 9000).pace == "On pace")
        #expect(meter(44, seconds: 9000).pace == "6 pts behind")
        #expect(meter(nil, seconds: 9000).mark == nil)
        #expect(meter(50, seconds: 0).mark == nil)
        #expect(meter(100, seconds: 17999).mark == nil)
        #expect(meter(75, seconds: 1).pace == "On pace")
        #expect(meter(75, seconds: 1).signedGap == "0")
    }
}

extension TrayCapacityTests {
    @Test func promotionalPaceWeightsGrantsByAmount() throws {
        let json = #"""
        {"id":"credit","provider":"anthropic-api-credits","account_status":"ok",
         "snapshot":{"credits":{"promo_remaining":60,"promo_granted":100,"expires_at":"\#(stamp(100))",
           "grants":[{"kind":"promo","amount":75,"remaining":40,"effective_at":"\#(stamp(-300))","expires_at":"\#(stamp(100))"},
                     {"kind":"promo","amount":25,"remaining":20,"effective_at":"\#(stamp(-100))","expires_at":"\#(stamp(300))"},
                     {"kind":"purchase","amount":500,"remaining":500,"expires_at":"\#(stamp(600))"}]}}}
        """#
        let account = try JSONDecoder().decode(ProviderSummary.self, from: Data(json.utf8))
        let card = try #require(APICreditsCard(account: account, now: now))
        let meter = TrayMeter.promotional(account, card: card, now: now)
        #expect(meter.percent == 60)
        #expect(meter.mark == 37 && meter.gap == 23)
        #expect(meter.resetText == "2m")
        let later = now.addingTimeInterval(101)
        let stale = try #require(APICreditsCard(account: account, now: later))
        let expired = TrayMeter.promotional(account, card: stale, now: later)
        #expect(expired.percent == nil && expired.mark == nil && expired.resetText == "last known")
    }

    @Test func grokUsesReportedWindowAndSuppressesStalePace() throws {
        let json = #"{"key":"bot","label":"Grok Bot","group":"weekly","unit":"percent","used":30,"limit":100,"window_seconds":7200,"resets_at":"\#(stamp(3600))"}"#
        let raw = try JSONDecoder().decode(CursorMeter.self, from: Data(json.utf8))
        let meter = TrayMeter.grok(raw, stale: false, now: now)
        #expect(meter.percent == 70 && meter.gap == 20 && meter.resetText == "1h")
        let staleLine = CursorUsageFormat.resetLine(for: raw, now: now, stale: true)
        #expect(staleLine.hasPrefix("Last reported reset") && !staleLine.contains("in 1h"))
        let stale = TrayMeter.grok(raw, stale: true, now: now)
        #expect(stale.percent == nil && stale.mark == nil && stale.resetText == "last known")
    }
}
