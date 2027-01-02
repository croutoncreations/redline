import XCTest
@testable import RedlineMobileKit

/// Ported from Android's CapacityRingsModelsTest so both apps keep the same rules.
final class CapacityRingsModelsTests: XCTestCase {
    func testPendingResetCreditsUseOnlyKnownFeedsAndStaticLinks() {
        let reset = decode(PendingReset.self, #"""
        {"kind":"PROMISED","expected_by":"2026-11-03T08:00:00Z","source":"author","url":"https://example.org/",
         "feeds":["willreset","codex-reset","codex-reset","https://example.org/","resetbeacon.invalid"]}
        """#)
        XCTAssertEqual(reset.trackers.map(\.url.absoluteString), ["https://codex-reset.com/", "https://willreset.com/"])
        XCTAssertEqual(reset.trackers.map(\.label), ["Data: codex-reset.com", "Data: willreset.com"])
        XCTAssertFalse(reset.usesFallbackTrackers)
        XCTAssertTrue(pendingResetSourceLine(reset).contains("@author"))
    }

    func testPendingResetCreditsIncludeAllPossibleSourcesOnLegacyHosts() {
        for extra in ["", #","feeds":[]"#, #","feeds":["unknown"]"#] {
            let reset = decode(PendingReset.self, #"{"kind":"SCHEDULED","expected_by":"2026-11-03T08:00:00Z"\#(extra)}"#)
            XCTAssertTrue(reset.usesFallbackTrackers)
            XCTAssertEqual(reset.trackers.map(\.url.absoluteString),
                           ["https://codex-reset.com/", "https://resetbeacon.com/", "https://willreset.com/"])
        }
    }

    func testAntigravityIdentity() {
        XCTAssertEqual(providerDisplayName("antigravity"), "Antigravity")
        XCTAssertEqual(providerGlyph("antigravity"), "Ag")
    }
    private func account(_ id: String, provider: String = "codex", weekly: Int? = 60, session: Int? = 70,
                         decision: String = "RUN", paused: Bool = false, status: String = "ok", extra: [String: Any] = [:]) -> ProviderUsage {
        var object: [String: Any] = ["id": id, "provider": provider, "label": id, "account_status": status, "paused": paused,
                                     "scheduling": ["decision": decision]]
        if let weekly { object["weekly"] = ["remaining_percent": weekly, "resets_in_seconds": 3600, "elapsed_percent": 40] }
        if let session { object["session"] = ["remaining_percent": session, "resets_in_seconds": 600, "elapsed_percent": 30] }
        object.merge(extra) { $1 }
        return try! MobileJSON.decode(ProviderUsage.self, from: String(decoding: JSONSerialization.data(withJSONObject: object), as: UTF8.self))
    }
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) -> T { try! MobileJSON.decode(type, from: json) }

    func testPaceGapIsSpareAboveEvenSpendAndBehindBelowIt() {
        // 40% of the window gone: an even spend leaves 60.
        XCTAssertEqual(PaceGap.calculate(remaining: 88, elapsed: 40), .spare(28))
        XCTAssertEqual(PaceGap.calculate(remaining: 48, elapsed: 40), .behind(12))
        XCTAssertEqual(PaceGap.calculate(remaining: 63, elapsed: 40), .onPace)
    }

    func testSmallSurplusIsNotCalledSpare() {
        XCTAssertEqual(PaceGap.calculate(remaining: 74, elapsed: 40), .onPace)
        XCTAssertEqual(PaceGap.calculate(remaining: 75, elapsed: 40), .spare(15))
        XCTAssertEqual(PaceGap.calculate(remaining: 54, elapsed: 40), .behind(6))
    }

    func testPaceIsUnknownRatherThanGuessed() {
        XCTAssertEqual(PaceGap.calculate(remaining: 50, elapsed: 0), .unknown)
        XCTAssertEqual(PaceGap.calculate(remaining: 50, elapsed: 40, known: false), .unknown)
        let stale = ringWindow(decode(AllowanceWindow.self, #"{"remaining_percent":50,"elapsed_percent":40}"#), outOfDate: true)!
        XCTAssertEqual(stale.gap, .unknown)
        let notStarted = ringWindow(decode(AllowanceWindow.self, #"{"remaining_percent":100,"not_started":true,"elapsed_percent":10}"#), outOfDate: false)!
        XCTAssertEqual(notStarted.gap, .unknown)
    }

    func testGapWordingNeverPromisesARunOutTime() {
        XCTAssertEqual(PaceGap.spare(28).words, "28 pts ahead · ~28% spare before reset")
        XCTAssertEqual(PaceGap.behind(12).words, "12 pts behind pace")
        XCTAssertEqual(PaceGap.spare(5).short, "+5")
        XCTAssertEqual(PaceGap.behind(12).short, "\u{2212}12")
        XCTAssertEqual(PaceGap.unknown.short, "?")
    }

    func testSummaryCountsAndTakesTheMinimumNeverASum() {
        let summary = capacitySummary([account("a", weekly: 80, session: 12), account("b", weekly: 40, session: 90), account("c", paused: true)])
        XCTAssertEqual(summary.dispatching, 2)
        XCTAssertEqual(summary.total, 3)
        XCTAssertEqual(summary.heldLine, "1 held: paused")
        XCTAssertEqual(summary.lowest, LowestRunning(accountName: "a", window: "5-hour", remainingPercent: 12, resetsInSeconds: 600))
    }

    func testOnlyBrokenSessionsNeedAttention() {
        let (attention, rest) = capacitySections([
            account("fine"), account("paused", paused: true), account("low", weekly: 20),
            account("used", weekly: 0, decision: "WAIT"), account("waiting", decision: "WAIT"),
            account("signed", status: "signed_out"), account("broken", extra: ["error": "token rejected"]),
            account("stale-signed", extra: ["stale": true, "stale_reason": "Claude CLI signed out"]),
            account("stale-plain", extra: ["stale": true]),
        ])
        XCTAssertEqual(attention.map(\.id), ["signed", "broken", "stale-signed"])
        XCTAssertEqual(rest.map(\.id), ["fine", "paused", "low", "used", "waiting", "stale-plain"])
    }

    func testCreditsArePacedOverTheGrantAndShowDollars() {
        let credits = decode(CreditsView.self, #"{"headline":"$86.99 left","detail":"","remaining_percent":87,"elapsed_percent":30}"#)
        XCTAssertEqual(creditsWindow(credits, outOfDate: false)?.gap, .spare(17))
        XCTAssertEqual(creditsAmount(credits), "$86.99")
        XCTAssertEqual(creditsAmount(decode(CreditsView.self, #"{"headline":"$1,250.40 left","detail":"","remaining_percent":87}"#)), "$1,250")
        XCTAssertEqual(creditsAmount(decode(CreditsView.self, #"{"headline":"Session key needed","detail":"","remaining_percent":0,"signed_out":true}"#)), "—")
        XCTAssertNil(creditsWindow(decode(CreditsView.self, #"{"headline":"","detail":"","remaining_percent":0,"no_promo":true}"#), outOfDate: false))
    }

    func testMonthlyAllowanceIsLabelledMonthly() {
        XCTAssertEqual(account("c", extra: ["weekly_label": "Monthly allowance"]).shortWindowName, "Mo")
        XCTAssertEqual(account("c", extra: ["weekly_label": "Monthly allowance"]).windowName, "Monthly")
        XCTAssertEqual(account("c").shortWindowName, "Wk")
    }

    func testCursorSplitsIntoPoolsAndGrokTiles() {
        let cursor = decode(CursorUsage.self, """
        {"state":"Up to date","groups":[
          {"key":"monthly","heading":"Monthly","meters":[{"key":"a","label":"Cursor Models","value_label":"","has_limit":true,"remaining_percent":50},{"key":"b","label":"Other Models","value_label":"","has_limit":true,"remaining_percent":50}]},
          {"key":"weekly","heading":"Weekly","meters":[{"key":"c","label":"Grok Bot","value_label":"","has_limit":true,"remaining_percent":50}]},
          {"key":"on_demand","heading":"On-demand","meters":[{"key":"d","label":"Spend","value_label":"","has_limit":false,"remaining_percent":0}]}]}
        """)
        XCTAssertEqual(cursorTiles(cursor).map(\.title), ["Grok models", "Grok Bot"])
    }

    func testCursorIsNamedGrokOnTheRingLayoutOnly() {
        XCTAssertEqual(ringProviderName("cursor"), "Grok")
        XCTAssertEqual(providerFilterLabel("cursor"), "Grok")
        XCTAssertEqual(ringProviderName("claude"), "Claude")
        XCTAssertEqual(providerDisplayName("cursor"), "Cursor")
    }

    func testFreshStatusLineRendersCurrentButStaysUnschedulable() throws {
        let claude = try MobileJSON.decode(ProviderUsage.self, from: #"""
        {"id":"work","provider":"claude","label":"Work","stale":true,"account_status":"stale",
         "session":{"remaining_percent":60,"elapsed_percent":10,"resets_at":"2026-12-28T01:00:00Z"},
         "weekly":{"remaining_percent":70,"elapsed_percent":20,"resets_at":"2026-12-29T00:00:00Z"}}
        """#)
        let now = try XCTUnwrap(DisplayTime.date("2026-12-28T00:00:00Z"))
        XCTAssertTrue(account("incomplete", provider: "claude").displayOutOfDate(at: now))
        XCTAssertTrue(account("stale", extra: ["stale": true]).displayOutOfDate(at: now))
        let text = tileSentence(claude, now: now)
        XCTAssertTrue(text.contains("View only"))
        XCTAssertTrue(text.contains("5-hour 60 percent left, resets in 1h"))
        XCTAssertFalse(text.contains("out of date"))
        XCTAssertTrue(tileSentence(claude, stale: true, now: now).contains("out of date"))
        XCTAssertTrue(tileSentence(claude, now: now.addingTimeInterval(3600)).contains("out of date"))
        XCTAssertTrue(claude.isStale)
        XCTAssertFalse(claude.allowsControls)
        XCTAssertEqual(capacitySummary([claude], now: now).dispatching, 0)
    }

    func testStatusLineNeverEnablesControlsOrCountsAsDispatching() {
        let claude = account("Work", provider: "claude", extra: ["stale": true, "stale_reason": "Status line only"])
        XCTAssertEqual(tileStatus(claude).label, "View only")
        XCTAssertFalse(claude.needsAttention)
        XCTAssertNil(resetChip(account("Work", provider: "claude", extra: ["banked_resets": 4])))
        XCTAssertEqual(capacitySummary([claude]).dispatching, 0)
        XCTAssertFalse(account("other", provider: "CLAUDE").allowsControls)
        XCTAssertFalse(allowsAccountControls(" Anthropic "))
        XCTAssertFalse(allowsAccountControls(""))
        XCTAssertFalse(account("other", provider: "duet").allowsControls)
        XCTAssertFalse(account("other", provider: "anthropic-api-credits").allowsControls)
        XCTAssertTrue(account("main", provider: "codex").allowsControls)
    }

    func testStatusFollowsDispatchNotUsage() {
        XCTAssertEqual(tileStatus(account("a", weekly: 5)).label, "Eligible")
        XCTAssertEqual(tileStatus(account("a", weekly: 0, decision: "WAIT")).label, "Held · used up")
        XCTAssertEqual(tileStatus(account("a", decision: "WAIT")).label, "Waiting")
        XCTAssertEqual(tileStatus(account("a", extra: ["stale": true])).label, "Out of date")
        XCTAssertEqual(tileStatus(account("a", status: "signed_out")).label, "Sign in")
        // A phone that lost its Mac reads every account as last received.
        XCTAssertEqual(tileStatus(account("a"), stale: true).label, "Out of date")
    }

    func testAPausedAccountNeverSaysEligible() {
        // The desktop keeps the last recorded decision after a pause.
        let scheduling: [String: Any] = ["decision": "RUN", "reason": "surplus"]
        let paused = account("p", paused: true, extra: ["scheduling": scheduling])
        XCTAssertEqual(ringSchedulingLine(paused, paused.scheduling!), "Paused · no new jobs start until you resume")
        let running = account("r", extra: ["scheduling": scheduling])
        XCTAssertEqual(ringSchedulingLine(running, running.scheduling!), "Eligible · surplus")
        let undecided = account("n", paused: true, extra: ["scheduling": ["reserve_percent": 25]])
        XCTAssertEqual(ringSchedulingLine(undecided, undecided.scheduling!), "")
    }

    func testStaleNumbersAreNotTheLowest() {
        XCTAssertNil(tightestRemaining(account("a", weekly: 3, extra: ["stale": true])))
    }

    func testGridShrinksWithTheFleetAndGoesSingleColumnAtLargeFont() {
        XCTAssertEqual(tileColumns(count: 1, fontScale: 1), 1)
        XCTAssertEqual(tileColumns(count: 3, fontScale: 1), 2)
        XCTAssertEqual(tileColumns(count: 12, fontScale: 1), 3)
        XCTAssertEqual(tileColumns(count: 12, fontScale: 1.3), 1)
    }

    func testFiltersOnlyForAMixedFleet() {
        let claudes = (1...8).map { account("c\($0)", provider: "claude") }
        XCTAssertFalse(showProviderFilters(claudes))
        XCTAssertTrue(showProviderFilters(claudes + [account("x", provider: "codex")]))
        XCTAssertFalse(showProviderFilters([account("a"), account("b", provider: "codex")]))
        XCTAssertEqual(providerFilterKey(account("o", provider: "openai-api-credits")), "credits")
    }

    func testBankedExpiriesGroupByDateAndSayExpires() {
        let group = decode(ResetKind.self, #"{"kind":"fable","label":"Fable","available":3,"expiries":["a","a","b"]}"#)
        XCTAssertEqual(kindExpiryLine(group) { $0 == "a" ? "Dec 6" : "Dec 14" }, "expires Dec 6 ×2 · Dec 14")
        XCTAssertEqual(kindExpiryLine(decode(ResetKind.self, #"{"kind":"full","label":"Full","available":1}"#)), "")
    }

    func testResetChipCountsAndWarnsWithinADay() {
        let now = DisplayTime.date("2026-12-02T12:00:00Z")!
        XCTAssertNil(resetChip(account("a"), now: now))
        XCTAssertNil(resetChip(account("a", extra: ["banked_resets": 0]), now: now))
        let later = account("a", extra: ["reset_credits": ["available": 2, "expiries": ["2026-12-05T12:00:00Z"]]])
        XCTAssertEqual(resetChip(later, now: now), ResetChip(count: 2, soonSeconds: nil))
        XCTAssertEqual(resetChip(later, now: now)?.label, "2")
        let soonCredits: [String: Any] = ["available": 3, "expiries": ["2026-12-02T08:00:00Z", "2026-12-03T06:00:00Z", "2026-12-09T00:00:00Z"]]
        let soon = account("a", extra: ["reset_credits": soonCredits])
        // The lapsed one is ignored; the next is 18h away.
        XCTAssertEqual(resetChip(soon, now: now), ResetChip(count: 3, soonSeconds: 18 * 3600))
        XCTAssertEqual(resetChip(soon, now: now)?.label, "3 · 18h")
        XCTAssertEqual(resetChipSentence(resetChip(soon, now: now)!), "3 banked resets, one expires in 18h")
        // Out of date: the count stays, the urgency does not.
        XCTAssertEqual(resetChip(account("a", extra: ["reset_credits": soonCredits, "stale": true]), now: now), ResetChip(count: 3, soonSeconds: nil))
        // An older desktop sends only the count.
        XCTAssertEqual(resetChip(account("a", extra: ["banked_resets": 1]), now: now), ResetChip(count: 1, soonSeconds: nil))
    }

    func testShortCountdownRollsRoundedMinutesOverToAnHour() {
        XCTAssertEqual(shortCountdown(59 * 60), "59m")
        XCTAssertEqual(shortCountdown(59 * 60 + 1), "1h")
        XCTAssertEqual(shortCountdown(3599), "1h")
        XCTAssertEqual(shortCountdown(3600), "1h")
        XCTAssertEqual(shortCountdown(3601), "2h")
    }

    func testFloorsLineSaysArmedOrWhenItArms() {
        let scheduling = decode(Scheduling.self, #"{"weekly_floors":[{"percent":50,"arms_in_seconds":0,"armed":true},{"percent":20,"arms_in_seconds":7200}]}"#)
        XCTAssertEqual(weeklyFloorsLine(scheduling), "50% armed · 20% arms in 2h")
    }

    func testTileSentenceReadsStatusChipAndWindows() {
        let studio = account("Studio", extra: ["plan": "Pro", "banked_resets": 2])
        XCTAssertEqual(tileSentence(studio),
                       "Studio, Codex Pro. Eligible. 2 banked resets. Weekly 60 percent left, resets in 1h, on pace. 5-hour 70 percent left, resets in 10m, on pace.")
    }

    func testCountdownKeepsTheUnitBelow() {
        XCTAssertEqual(formatCountdown(0), "now")
        XCTAssertEqual(formatCountdown(30), "under a minute")
        XCTAssertEqual(formatCountdown(2 * 3600 + 30 * 60), "2h 30m")
        XCTAssertEqual(formatCountdown(25 * 3600), "1d 1h")
        XCTAssertEqual(formatCountdown(48 * 3600), "2d")
    }
}
