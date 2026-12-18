import Foundation
import Testing
@testable import RedlineKit

struct TrayCapacityTests {
    let now = Date(timeIntervalSince1970: 1800000000)

    func stamp(_ seconds: Int) -> String {
        ISO8601DateFormatter().string(from: now.addingTimeInterval(Double(seconds)))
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
    }
}
