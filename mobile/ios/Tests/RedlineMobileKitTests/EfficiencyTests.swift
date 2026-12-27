import XCTest
@testable import RedlineMobileKit

/// Mirrors Android's EfficiencyModelsTest and EfficiencyViewModelTest.
final class EfficiencyTests: XCTestCase {
    static let raw = """
    {"range": "all", "groups": [
      {"period": "weekly", "unit": "wk",
       "totals": {"windows": 3, "early_windows": 1, "used": 0.7, "lost": 0.9, "redline": null},
       "accounts": [
        {"provider_account_id": "acct-a", "label": "Alpha", "provider": "claude",
         "windows": 2, "early_windows": 1, "used": 0.75, "lost": 0.5, "redline": 0.2,
         "history": [
           {"started_at": "2026-11-01T00:00:00Z", "ended_at": "2026-11-03T00:00:00Z", "kind": "early", "used": 0.6, "lost": 0.4, "redline": 0.1, "redline_runs": 2},
           {"started_at": "2026-11-03T00:00:00Z", "ended_at": "2026-11-10T00:00:00.123456Z", "kind": "scheduled", "used": 0.9, "lost": 0.1, "redline": 0.1, "redline_runs": 1}],
         "last_window": {"started_at": "2026-11-03T00:00:00Z", "ended_at": "2026-11-10T00:00:00.123456Z",
           "kind": "scheduled", "used": 0.9, "lost": 0.1, "redline": 0.1, "redline_runs": 1,
           "curve": [{"at": "2026-11-03T00:00:00Z", "used": 0, "redline": 0},
                     {"at": "2026-11-06T12:00:00Z", "used": 0.5, "redline": 0.05},
                     {"at": "2026-11-10T00:00:00.123456Z", "used": 0.9, "redline": 0.1}]}},
        {"provider_account_id": "acct-b", "label": "Bravo", "provider": "codex",
         "windows": 1, "early_windows": 0, "used": 0.6, "lost": 0.4, "redline": null,
         "history": [{"started_at": "2026-11-02T00:00:00Z", "ended_at": "2026-11-09T00:00:00Z", "kind": "scheduled", "used": 0.6, "lost": 0.4, "redline": null, "redline_runs": 0}],
         "last_window": null, "future_field": true}]},
      {"period": "monthly", "unit": "mo",
       "totals": {"windows": 1, "early_windows": 0, "used": 0.18, "lost": 0.82, "redline": 0.01},
       "accounts": [{"provider_account_id": "acct-c", "label": "Charlie", "provider": "cursor",
         "windows": 1, "early_windows": 0, "used": 0.18, "lost": 0.82, "redline": 0.01, "history": [], "last_window": null}]}]}
    """
    func report(_ range: String = "all") throws -> EfficiencyReport {
        try MobileJSON.decode(EfficiencyReport.self, from: Self.raw.replacingOccurrences(of: #""range": "all""#, with: #""range": "\#(range)""#))
    }
    func window(redline: Double?) -> EfficiencyWindow {
        EfficiencyWindow(startedAt: "2026-07-01T00:00:00Z", endedAt: "2026-07-08T00:00:00Z", used: 0.6, lost: 0.4, redline: redline)
    }
    let utc = TimeZone(identifier: "UTC")!
    func at(_ value: String) -> Date { DisplayTime.date(value)! }

    func testParsesGroupsSplitsWeeklyFromMonthlyAndKeepsUnknownRedlineNil() throws {
        let report = try report()
        XCTAssertEqual(report.weekly?.unit, "wk"); XCTAssertEqual(report.weekly?.accounts.count, 2)
        XCTAssertEqual(report.monthly?.accounts.first?.label, "Charlie"); XCTAssertFalse(report.isEmpty)
        let weekly = try XCTUnwrap(report.weekly)
        XCTAssertNil(weekly.totals.redline); XCTAssertNil(weekly.accounts[1].redline); XCTAssertNil(weekly.accounts[1].history[0].redline)
        XCTAssertEqual(weekly.accounts[0].redline!, 0.2, accuracy: 1e-9)
        let alpha = weekly.accounts[0]
        XCTAssertEqual(alpha.earlyWindows, 1); XCTAssertTrue(alpha.history[0].isEarly); XCTAssertFalse(alpha.history[1].isEarly)
        XCTAssertEqual(alpha.lastWindow?.curve.count, 3); XCTAssertEqual(alpha.history[0].redlineRuns, 2)
        let empty = try MobileJSON.decode(EfficiencyReport.self, from: #"{"range":"last","groups":[]}"#)
        XCTAssertTrue(empty.isEmpty); XCTAssertNil(empty.weekly); XCTAssertNil(empty.monthly)
        XCTAssertTrue(try MobileJSON.decode(EfficiencyReport.self, from: #"{"range":"all","exclude_early":true,"groups":[]}"#).excludeEarly)
    }
    func testFormatsPercentagesAmountsAndUnknownRedline() {
        XCTAssertEqual(Efficiency.percentText(0.514), "51%"); XCTAssertEqual(Efficiency.percentText(1), "100%"); XCTAssertEqual(Efficiency.percentText(0), "0%")
        XCTAssertEqual(Efficiency.amountText(0.4912, unit: "wk", lastWindow: true), "0.49 wk")
        XCTAssertEqual(Efficiency.amountText(29.31, unit: "wk", lastWindow: false), "29.3 wk")
        XCTAssertEqual(Efficiency.redlineText(0.04, unit: "wk", lastWindow: true), "+0.04 wk")
        XCTAssertEqual(Efficiency.redlineText(2.4, unit: "mo", lastWindow: false), "+2.4 mo")
        XCTAssertEqual(Efficiency.redlineText(nil, unit: "wk", lastWindow: true), "—")
        XCTAssertEqual(Efficiency.compactAmountText(0.49, unit: "wk"), "0.49 wk"); XCTAssertEqual(Efficiency.compactAmountText(1.42, unit: "wk"), "1.4 wk")
        XCTAssertEqual(Efficiency.compactAmountText(12.8, unit: "wk"), "13 wk"); XCTAssertEqual(Efficiency.compactAmountText(1.7, unit: "mo"), "1.7 mo")
    }
    func testUsedToneIsGoodFromEightyMidFromSixtyBadBelow() {
        XCTAssertEqual(UsedTone(used: 0.8), .good); XCTAssertEqual(UsedTone(used: 1), .good)
        XCTAssertEqual(UsedTone(used: 0.79), .mid); XCTAssertEqual(UsedTone(used: 0.6), .mid); XCTAssertEqual(UsedTone(used: 0.59), .bad)
        XCTAssertEqual(UsedTone(used: 0.7996), .good, "Agrees with the rounded number on screen")
    }
    func testLayoutDependsOnRangeAndAccountCount() {
        XCTAssertEqual(EfficiencyLayout(range: .last, accounts: 1), .fillCharts); XCTAssertEqual(EfficiencyLayout(range: .last, accounts: 2), .fillCharts)
        XCTAssertEqual(EfficiencyLayout(range: .last, accounts: 3), .rankedList); XCTAssertEqual(EfficiencyLayout(range: .four, accounts: 2), .historyBars)
        XCTAssertEqual(EfficiencyLayout(range: .all, accounts: 1), .historyBars); XCTAssertEqual(EfficiencyLayout(range: .twelve, accounts: 3), .leaderboard)
        XCTAssertEqual(EfficiencyLayout(range: .all, accounts: 8), .leaderboard)
    }
    func testRangesCarryWireValuesAndTitles() {
        XCTAssertEqual(EfficiencyRange.allCases.map(\.rawValue), ["last", "4", "12", "all"])
        XCTAssertEqual(EfficiencyRange.allCases.map(\.short), ["Last", "4 wk", "12 wk", "All"])
        XCTAssertEqual(EfficiencyRange.last.title(), "Last window"); XCTAssertEqual(EfficiencyRange.all.title(), "All time")
        XCTAssertEqual(EfficiencyRange.four.title(), "Last 4 weeks"); XCTAssertEqual(EfficiencyRange.twelve.title(unit: "mo"), "Last 12 months")
        XCTAssertEqual(EfficiencyRange.all.title(unit: "mo"), "All time")
        XCTAssertEqual(EfficiencyRange.four.accessibilityLabel, "Last 4 weeks (4 months for monthly quotas)")
    }
    func testStackSplitsUsedIntoYouRedlineAndLost() throws {
        let weekly = try XCTUnwrap(report().weekly)
        let split = weekly.accounts[0].split
        XCTAssertEqual(split.you, 0.65, accuracy: 1e-9); XCTAssertEqual(split.redline, 0.10, accuracy: 1e-9); XCTAssertEqual(split.lost, 0.25, accuracy: 1e-9)
        // Unknown Redline puts all usage on "you" rather than inventing a zero.
        XCTAssertEqual(weekly.accounts[1].split.you, 0.6, accuracy: 1e-9); XCTAssertEqual(weekly.accounts[1].split.redline, 0)
    }
    func testFillSeriesRunsOverTheWindowAndNeverShrinks() throws {
        let points = Efficiency.fillSeries(try XCTUnwrap(report().weekly?.accounts[0].lastWindow))
        XCTAssertEqual(points.first!.t, 0, accuracy: 1e-9); XCTAssertEqual(points.last!.t, 1, accuracy: 1e-6)
        XCTAssertEqual(points[1].t, 0.5, accuracy: 1e-3); XCTAssertEqual(points[1].you, 0.45, accuracy: 1e-9)
        XCTAssertEqual(points[1].used, 0.5, accuracy: 1e-9); XCTAssertEqual(points.last!.used, 0.9, accuracy: 1e-9)
        for (a, b) in zip(points, points.dropFirst()) { XCTAssertGreaterThanOrEqual(b.used, a.used); XCTAssertGreaterThanOrEqual(b.used - b.you, a.used - a.you) }
        // A run can finish after the reading that already counted its tokens.
        var late = window(redline: 0.3); late.used = 0.8
        late.curve = [EfficiencyCurvePoint(at: "2026-07-01T00:00:00Z", used: 0), EfficiencyCurvePoint(at: "2026-07-04T00:00:00Z", used: 0.8),
                      EfficiencyCurvePoint(at: "2026-07-08T00:00:00Z", used: 0.8, redline: 0.3)]
        XCTAssertEqual(Efficiency.fillSeries(late).last!.used, 0.8, accuracy: 1e-9); XCTAssertEqual(Efficiency.fillSeries(late).last!.you, 0.5, accuracy: 1e-9)
    }
    func testHistoryBarsSitOnARealTimeAxisAndFlagEarlyResets() throws {
        let bars = Efficiency.historyBars(try XCTUnwrap(report().weekly?.accounts[0].history))
        XCTAssertEqual(bars.count, 2); XCTAssertEqual(bars[0].start, 0, accuracy: 1e-9); XCTAssertEqual(bars[0].end, 2.0 / 9.0, accuracy: 1e-6)
        XCTAssertTrue(bars[0].early); XCTAssertFalse(bars[1].early); XCTAssertEqual(bars[1].end, 1, accuracy: 1e-6)
        XCTAssertEqual(bars[0].you, 0.5, accuracy: 1e-9); XCTAssertEqual(bars[0].redline, 0.1, accuracy: 1e-9); XCTAssertEqual(bars[0].lost, 0.4, accuracy: 1e-9)
    }
    func testDatesAndMonthTicksUseTheDeviceTimeZone() {
        let ticks = Efficiency.monthTicks(start: at("2026-07-20T00:00:00Z"), end: at("2026-09-15T00:00:00Z"), timeZone: utc)
        XCTAssertEqual(ticks.map(\.label), ["Aug", "Sep"]); XCTAssertTrue(ticks[0].at > 0 && ticks[1].at < 1)
        let la = TimeZone(identifier: "America/Los_Angeles")!
        XCTAssertEqual(Efficiency.shortDate("2026-07-17T03:00:00Z", timeZone: la), "Jul 16")
        XCTAssertEqual(Efficiency.shortDate("2026-07-17T03:00:00Z", timeZone: utc), "Jul 17")
        // Aug 1 03:00 UTC is still Jul 31 in Los Angeles: no August tick yet.
        XCTAssertTrue(Efficiency.monthTicks(start: at("2026-07-20T00:00:00Z"), end: at("2026-08-01T03:00:00Z"), timeZone: la).isEmpty)
    }
    func testFillAxisLabelsUseHoursDaysOrAFewDates() {
        let start = at("2026-12-02T05:00:00Z")
        let labels = Efficiency.fillAxisLabels(start: start, end: start.addingTimeInterval(26 * 3600), ticks: 2, timeZone: utc)
        XCTAssertEqual(labels, ["Dec 2, 5 AM", "Dec 2, 6 PM", "reset"])
        let week = Efficiency.fillAxisLabels(start: start, end: start.addingTimeInterval(7 * 86400), ticks: 7, timeZone: utc)
        XCTAssertEqual(week.first, "Wed"); XCTAssertEqual(week.last, "reset")
        let month = Efficiency.fillAxisLabels(start: at("2026-10-12T00:00:00Z"), end: at("2026-11-12T00:00:00Z"), ticks: 31, timeZone: utc)
        XCTAssertEqual(month.first, "Oct 12"); XCTAssertEqual(month[8], "Oct 20"); XCTAssertEqual(month.last, "reset")
        XCTAssertEqual(Efficiency.fillLabelEvery(ticks: 7, spanDays: 7, narrow: false), 1)
        XCTAssertEqual(Efficiency.fillLabelEvery(ticks: 7, spanDays: 7, narrow: true), 2)
        XCTAssertLessThanOrEqual(31 / Efficiency.fillLabelEvery(ticks: 31, spanDays: 31, narrow: true), 4)
    }
    func testNotesDetailsAndDescriptionsMatchAndroid() throws {
        let accounts = try XCTUnwrap(report().weekly?.accounts)
        XCTAssertEqual(Efficiency.redlineNote(accounts), "Redline use measured on 1 of 2 accounts; — means not measured yet")
        XCTAssertNil(Efficiency.redlineNote(Array(accounts.prefix(1))))
        XCTAssertEqual(Efficiency.redlineNote(Array(accounts.dropFirst())), "— Redline use isn't measured until an account has a calibrated allowance")
        XCTAssertEqual(Efficiency.leaderboardDetail(accounts[0], unit: "wk"), "0.50 wk lost · +0.2 Redline")
        XCTAssertEqual(Efficiency.leaderboardDetail(accounts[1], unit: "wk"), "0.40 wk lost")
        XCTAssertEqual(Efficiency.allTimeDeltaText(used: 0.754, allTimeUsed: 0.70), "▲ 5 pts")
        XCTAssertEqual(Efficiency.allTimeDeltaText(used: 0.5, allTimeUsed: 0.62), "▼ 12 pts")
        XCTAssertEqual(Efficiency.allTimeDeltaText(used: 0.6, allTimeUsed: 0.6), "▲ 0 pts")
        XCTAssertEqual(Efficiency.openDetailLabel(accounts[0]), "Open details for Alpha")
        XCTAssertEqual(accounts[0].accessibilityDescription, "Alpha: 75% used, 25% lost at reset, Redline jobs used 10%")
        XCTAssertEqual(accounts[1].accessibilityDescription, "Bravo: 60% used, 40% lost at reset, Redline use unknown")
    }
    func testDetailFindsAccountsAndTakesLastWindowHistoryFromAllTime() throws {
        let detail = try XCTUnwrap(EfficiencyDetail(report: report(), id: "acct-a", allTime: nil))
        XCTAssertEqual(detail.account.label, "Alpha"); XCTAssertEqual(detail.unit, "wk"); XCTAssertEqual(detail.period, "weekly")
        XCTAssertEqual(detail.range, .all); XCTAssertEqual(detail.history.count, 2); XCTAssertFalse(detail.historyIsAllTime); XCTAssertNil(detail.allTimeUsed)
        XCTAssertEqual(EfficiencyDetail(report: try report(), id: "acct-c", allTime: nil)?.unit, "mo")
        XCTAssertNil(EfficiencyDetail(report: try report(), id: "acct-z", allTime: nil))
        let last = try XCTUnwrap(EfficiencyDetail(report: report("last"), id: "acct-b", allTime: report()))
        XCTAssertTrue(last.historyIsAllTime); XCTAssertEqual(last.history, try report().weekly?.accounts[1].history)
        XCTAssertEqual(last.allTimeUsed!, 0.6, accuracy: 1e-9)
        let waiting = try XCTUnwrap(EfficiencyDetail(report: report("last"), id: "acct-a", allTime: nil))
        XCTAssertFalse(waiting.historyIsAllTime); XCTAssertEqual(waiting.history.count, 2); XCTAssertNil(waiting.allTimeUsed)
        XCTAssertEqual(EfficiencyReport.account("acct-c", in: [nil, try report()])?.unit, "mo")
    }
    func testAllTimeComparisonOnlyPairsReportsWithTheSameEarlySetting() throws {
        var withEarly = try report("last"); withEarly.excludeEarly = false
        var allTime = try report(); allTime.excludeEarly = true
        let mismatched = try XCTUnwrap(EfficiencyDetail(report: withEarly, id: "acct-a", allTime: allTime))
        XCTAssertNil(mismatched.allTimeUsed); XCTAssertFalse(mismatched.historyIsAllTime)
        allTime.excludeEarly = false
        XCTAssertNotNil(EfficiencyDetail(report: withEarly, id: "acct-a", allTime: allTime)?.allTimeUsed)
    }
    func testUnmeasuredWindowsAreTotalUsageAndTheLegendFollowsWhatIsDrawn() {
        let unknown = window(redline: nil), measured = window(redline: 0.1)
        XCTAssertEqual(Efficiency.fillSegments(unknown, finalUsed: 0.6, finalYou: 0.6),
                       [FillSegment(v0: 0, v1: 0.6, label: "used in total", part: .total), FillSegment(v0: 0.6, v1: 1, label: "expired at reset", part: .lost)])
        XCTAssertEqual(Efficiency.fillSegments(measured, finalUsed: 0.6, finalYou: 0.5).map(\.label), ["used by you", "Redline jobs", "expired at reset"])
        let bars = Efficiency.historyBars([unknown, measured]); XCTAssertFalse(bars[0].measured); XCTAssertTrue(bars[1].measured)
        XCTAssertEqual(Efficiency.legendKeys(early: false, measure: LegendMeasure(unmeasured: false, noneMeasured: false)), ["Used by you", "Used by Redline jobs", "Lost at reset"])
        XCTAssertEqual(Efficiency.legendKeys(early: false, measure: LegendMeasure(unmeasured: true, noneMeasured: false)), ["Used by you", "Used by Redline jobs", "Used (not split)", "Lost at reset"])
        XCTAssertEqual(Efficiency.legendKeys(early: true, measure: LegendMeasure(unmeasured: true, noneMeasured: true)), ["Used (not split)", "Lost at reset", "Reset came early"])
        XCTAssertEqual(Efficiency.legendMeasure([measured, unknown]), LegendMeasure(unmeasured: true, noneMeasured: false))
        XCTAssertEqual(Efficiency.legendMeasure([unknown]), LegendMeasure(unmeasured: true, noneMeasured: true))
        XCTAssertEqual(Efficiency.legendMeasure([measured]), LegendMeasure(unmeasured: false, noneMeasured: false))
        let weekly = EfficiencyAccount(providerAccountId: "w", label: "W", provider: "claude", windows: 1, used: 0.6, lost: 0.4, redline: nil, history: [unknown])
        var monthly = weekly; monthly.providerAccountId = "m"; monthly.history = [measured, unknown]
        XCTAssertEqual(Efficiency.listLegendMeasure(weekly: [weekly], monthly: [monthly], weeklyHistory: true), LegendMeasure(unmeasured: true, noneMeasured: true))
        XCTAssertEqual(Efficiency.listLegendMeasure(weekly: [weekly], monthly: [monthly], weeklyHistory: false), LegendMeasure(unmeasured: true, noneMeasured: true))
        var measuredWeekly = weekly; measuredWeekly.redline = 0.1; measuredWeekly.history = [measured]
        XCTAssertEqual(Efficiency.listLegendMeasure(weekly: [measuredWeekly], monthly: [monthly], weeklyHistory: true), LegendMeasure(unmeasured: true, noneMeasured: false))
    }
    func testFillMarginsShrinkSoTheChartAlwaysHasRoom() {
        XCTAssertEqual(Efficiency.fillMargins(width: 330, textScale: 1), FillMargins(left: 34, right: 104, showSide: true))
        let tight = Efficiency.fillMargins(width: 264, textScale: 2)
        XCTAssertFalse(tight.showSide); XCTAssertGreaterThanOrEqual(264 - tight.left - tight.right, 120)
        let narrow = Efficiency.fillMargins(width: 150, textScale: 2)
        XCTAssertFalse(narrow.showSide); XCTAssertGreaterThanOrEqual(150 - narrow.left - narrow.right, 120)
    }
    func testDemoReportFollowsRangeAndEarlyChoiceAndEmptyScenario() async throws {
        let demo = DemoService()
        let lastReport = try await demo.efficiency(range: .last, excludeEarly: false)
        let last = try XCTUnwrap(lastReport)
        XCTAssertEqual(last.range, "last"); XCTAssertEqual(last.weekly?.accounts.count, 4); XCTAssertEqual(last.monthly?.accounts.first?.provider, "cursor")
        XCTAssertTrue(last.weekly!.accounts.allSatisfy { $0.windows == 1 && $0.lastWindow?.curve.isEmpty == false })
        XCTAssertNotNil(Efficiency.redlineNote(last.weekly!.accounts), "Demo shows an unmeasured account")
        let allReport = try await demo.efficiency(range: .all, excludeEarly: false)
        let all = try XCTUnwrap(allReport)
        XCTAssertGreaterThan(all.weekly!.totals.earlyWindows, 0)
        let fourReport = try await demo.efficiency(range: .four, excludeEarly: true)
        let four = try XCTUnwrap(fourReport)
        XCTAssertTrue(four.excludeEarly); XCTAssertEqual(four.weekly?.totals.earlyWindows, 0); XCTAssertEqual(four.weekly?.accounts.first?.windows, 4)
        let used = all.weekly!.accounts.map { Efficiency.percent($0.used) }
        XCTAssertEqual(used, used.sorted(by: >))
        let emptyReport = try await DemoService(scenario: .empty).efficiency(range: .last, excludeEarly: false)
        XCTAssertEqual(emptyReport?.isEmpty, true)
    }
}

@MainActor
final class EfficiencyModelTests: XCTestCase {
    actor Source: EfficiencyService {
        var calls: [String] = []
        var failure: (any Error)?
        var missing = false
        var held: [CheckedContinuation<Void, Never>] = []
        var hold = false
        func set(failure: (any Error)?, missing: Bool = false) { self.failure = failure; self.missing = missing }
        func set(hold: Bool) { self.hold = hold }
        func release() { held.forEach { $0.resume() }; held = [] }
        func efficiency(range: EfficiencyRange, excludeEarly: Bool) async throws -> EfficiencyReport? {
            calls.append("\(range.rawValue)\(excludeEarly ? "-x" : "")")
            if hold { await withCheckedContinuation { held.append($0) } }
            if missing { return nil }
            if let failure { throw failure }
            return try MobileJSON.decode(EfficiencyReport.self, from: #"{"range":"\#(range.rawValue)","exclude_early":\#(excludeEarly),"groups":[{"period":"weekly","unit":"wk","totals":{"windows":1,"used":0.5,"lost":0.5,"redline":null},"accounts":[{"provider_account_id":"a","label":"Alpha","provider":"claude","windows":1,"used":0.5,"lost":0.5,"redline":null}]}]}"#)
        }
    }
    struct Failure: LocalizedError { var errorDescription: String? { "asleep" } }

    func testOpensOnLastWindowAndRangeOrEarlyChangesRefetch() async {
        let source = Source(), model = EfficiencyModel(service: source)
        XCTAssertEqual(model.range, .last); XCTAssertTrue(model.includeEarly)
        await model.refresh()
        XCTAssertEqual(model.report?.range, "last"); XCTAssertFalse(model.loading)
        await model.selectRange(.last); await model.setIncludeEarly(true)
        await model.selectRange(.all); await model.setIncludeEarly(false)
        let calls = await source.calls
        XCTAssertEqual(calls, ["last", "all", "all-x"])
    }
    func testANewRequestSupersedesTheOneInFlight() async {
        let source = Source(), model = EfficiencyModel(service: source)
        await source.set(hold: true)
        let first = Task { await model.refresh() }
        while await source.calls.isEmpty { await Task.yield() }
        await source.set(hold: false)
        await model.selectRange(.twelve)
        await source.release(); await first.value
        XCTAssertEqual(model.report?.range, "12"); XCTAssertFalse(model.loading)
    }
    func testOldDesktopFailuresAndRecoveryKeepData() async {
        let source = Source(), model = EfficiencyModel(service: source)
        await source.set(failure: nil, missing: true)
        await model.refresh()
        XCTAssertTrue(model.notSupported); XCTAssertNil(model.error); XCTAssertFalse(model.loading)
        await source.set(failure: Failure())
        await model.refresh()
        XCTAssertFalse(model.notSupported); XCTAssertEqual(model.error, "asleep"); XCTAssertNil(model.report)
        await source.set(failure: nil)
        await model.refresh(); XCTAssertNotNil(model.report); XCTAssertNil(model.error)
        await source.set(failure: Failure())
        await model.refresh(); XCTAssertNotNil(model.report, "A failed refresh keeps the data"); XCTAssertEqual(model.error, "asleep")
    }
    func testOpeningAnAccountFetchesAllTimeOnceAndFollowsTheEarlyChoice() async {
        let source = Source(), model = EfficiencyModel(service: source)
        await model.refresh()
        await model.openAccount("a")
        XCTAssertEqual(model.selectedAccount, "a"); XCTAssertEqual(model.allTime?.range, "all")
        model.closeAccount(); XCTAssertNil(model.selectedAccount)
        await model.openAccount("a")
        var calls = await source.calls
        XCTAssertEqual(calls, ["last", "all"])
        await model.selectRange(.four); XCTAssertEqual(model.selectedAccount, "a")
        await model.setIncludeEarly(false)
        calls = await source.calls
        XCTAssertEqual(calls.last, "all-x"); XCTAssertEqual(model.allTime?.excludeEarly, true)
    }
    func testAllTimeRangeIsItsOwnComparisonAndAFailedComparisonLeavesTheDetailUsable() async {
        let source = Source(), model = EfficiencyModel(service: source)
        await model.selectRange(.all); await model.openAccount("a")
        var calls = await source.calls
        XCTAssertEqual(calls, ["all"])
        let other = Source(), failing = EfficiencyModel(service: other)
        await failing.refresh(); await other.set(failure: Failure())
        await failing.openAccount("a")
        calls = await other.calls
        XCTAssertEqual(calls, ["last", "all"]); XCTAssertNil(failing.allTime); XCTAssertNil(failing.error)
        XCTAssertNotNil(failing.report); XCTAssertFalse(failing.allTimeLoading)
    }
    func testInvalidatedModelIgnoresLateResults() async {
        let source = Source(), model = EfficiencyModel(service: source)
        await source.set(hold: true)
        let pending = Task { await model.refresh() }
        while await source.calls.isEmpty { await Task.yield() }
        model.invalidate(); await source.release(); await pending.value
        XCTAssertNil(model.report); XCTAssertFalse(model.loading)
        await model.refresh()
        let calls = await source.calls
        XCTAssertEqual(calls.count, 1)
    }
}
