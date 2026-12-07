package com.croutoncreations.redline

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class EfficiencyModelsTest {

    private val raw = """
    {
      "range": "all",
      "groups": [
        {
          "period": "weekly", "unit": "wk",
          "totals": {"windows": 3, "early_windows": 1, "used": 0.7, "lost": 0.9, "redline": null},
          "accounts": [
            {
              "provider_account_id": "acct-a", "label": "Alpha", "provider": "claude",
              "windows": 2, "early_windows": 1, "used": 0.75, "lost": 0.5, "redline": 0.2,
              "history": [
                {"started_at": "2026-11-01T00:00:00Z", "ended_at": "2026-11-03T00:00:00Z",
                 "kind": "early", "used": 0.6, "lost": 0.4, "redline": 0.1, "redline_runs": 2},
                {"started_at": "2026-11-03T00:00:00Z", "ended_at": "2026-11-10T00:00:00.123456Z",
                 "kind": "scheduled", "used": 0.9, "lost": 0.1, "redline": 0.1, "redline_runs": 1}
              ],
              "last_window": {
                "started_at": "2026-11-03T00:00:00Z", "ended_at": "2026-11-10T00:00:00.123456Z",
                "kind": "scheduled", "used": 0.9, "lost": 0.1, "redline": 0.1, "redline_runs": 1,
                "curve": [
                  {"at": "2026-11-03T00:00:00Z", "used": 0, "redline": 0},
                  {"at": "2026-11-06T12:00:00Z", "used": 0.5, "redline": 0.05},
                  {"at": "2026-11-10T00:00:00.123456Z", "used": 0.9, "redline": 0.1}
                ]
              }
            },
            {
              "provider_account_id": "acct-b", "label": "Bravo", "provider": "codex",
              "windows": 1, "early_windows": 0, "used": 0.6, "lost": 0.4, "redline": null,
              "history": [
                {"started_at": "2026-11-02T00:00:00Z", "ended_at": "2026-11-09T00:00:00Z",
                 "kind": "scheduled", "used": 0.6, "lost": 0.4, "redline": null, "redline_runs": 0}
              ],
              "last_window": null,
              "future_field": true
            }
          ]
        },
        {
          "period": "monthly", "unit": "mo",
          "totals": {"windows": 1, "early_windows": 0, "used": 0.18, "lost": 0.82, "redline": 0.01},
          "accounts": [
            {"provider_account_id": "acct-c", "label": "Charlie", "provider": "cursor",
             "windows": 1, "early_windows": 0, "used": 0.18, "lost": 0.82, "redline": 0.01,
             "history": [], "last_window": null}
          ]
        }
      ]
    }
    """.trimIndent()

    private fun report() = parseEfficiencyReport(raw)

    @Test
    fun parsesGroupsAndSplitsWeeklyFromMonthly() {
        val report = report()
        assertEquals("wk", report.weekly?.unit)
        assertEquals(2, report.weekly?.accounts?.size)
        assertEquals("mo", report.monthly?.unit)
        assertEquals("Charlie", report.monthly?.accounts?.single()?.label)
        assertFalse(report.isEmpty)
    }

    @Test
    fun keepsUnknownRedlineAsNull() {
        val weekly = report().weekly!!
        assertNull(weekly.totals.redline)
        assertNull(weekly.accounts[1].redline)
        assertNull(weekly.accounts[1].history.single().redline)
        assertEquals(0.2, weekly.accounts[0].redline!!, 1e-9)
    }

    @Test
    fun parsesEarlyWindowsAndCurve() {
        val alpha = report().weekly!!.accounts[0]
        assertEquals(1, alpha.earlyWindows)
        assertTrue(alpha.history[0].isEarly)
        assertFalse(alpha.history[1].isEarly)
        assertEquals(3, alpha.lastWindow!!.curve.size)
        assertEquals(2, alpha.history[0].redlineRuns)
    }

    @Test
    fun emptyGroupsMeanNoCompletedWindows() {
        val report = parseEfficiencyReport("""{"range":"last","groups":[]}""")
        assertTrue(report.isEmpty)
        assertNull(report.weekly)
        assertNull(report.monthly)
    }

    @Test
    fun formatsPercentages() {
        assertEquals("51%", percentText(0.514))
        assertEquals("100%", percentText(1.0))
        assertEquals("0%", percentText(0.0))
    }

    @Test
    fun formatsHeroAmountsToTwoDecimalsForLastWindowAndOneOtherwise() {
        assertEquals("0.49 wk", amountText(0.4912, "wk", lastWindow = true))
        assertEquals("29.3 wk", amountText(29.31, "wk", lastWindow = false))
        assertEquals("+0.04 wk", redlineText(0.04, "wk", lastWindow = true))
        assertEquals("+2.4 mo", redlineText(2.4, "mo", lastWindow = false))
    }

    @Test
    fun unknownRedlineIsADashNeverZero() {
        assertEquals("—", redlineText(null, "wk", lastWindow = true))
    }

    @Test
    fun compactAmountsScaleTheirPrecision() {
        assertEquals("0.49 wk", compactAmountText(0.49, "wk"))
        assertEquals("1.4 wk", compactAmountText(1.42, "wk"))
        assertEquals("13 wk", compactAmountText(12.8, "wk"))
        assertEquals("1.7 mo", compactAmountText(1.7, "mo"))
    }

    @Test
    fun usedToneIsGoodFromEightyMidFromSixtyBadBelow() {
        assertEquals(UsedTone.GOOD, usedTone(0.8))
        assertEquals(UsedTone.GOOD, usedTone(1.0))
        assertEquals(UsedTone.MID, usedTone(0.79))
        assertEquals(UsedTone.MID, usedTone(0.6))
        assertEquals(UsedTone.BAD, usedTone(0.59))
        // Agrees with the rounded number on screen.
        assertEquals(UsedTone.GOOD, usedTone(0.7996))
    }

    @Test
    fun layoutDependsOnRangeAndAccountCount() {
        assertEquals(EfficiencyLayout.FILL_CHARTS, efficiencyLayout(EfficiencyRange.LAST, 1))
        assertEquals(EfficiencyLayout.FILL_CHARTS, efficiencyLayout(EfficiencyRange.LAST, 2))
        assertEquals(EfficiencyLayout.RANKED_LIST, efficiencyLayout(EfficiencyRange.LAST, 3))
        assertEquals(EfficiencyLayout.HISTORY_BARS, efficiencyLayout(EfficiencyRange.FOUR, 2))
        assertEquals(EfficiencyLayout.HISTORY_BARS, efficiencyLayout(EfficiencyRange.ALL, 1))
        assertEquals(EfficiencyLayout.LEADERBOARD, efficiencyLayout(EfficiencyRange.TWELVE, 3))
        assertEquals(EfficiencyLayout.LEADERBOARD, efficiencyLayout(EfficiencyRange.ALL, 8))
    }

    @Test
    fun rangesCarryWireValuesAndTitles() {
        assertEquals(listOf("last", "4", "12", "all"), EfficiencyRange.entries.map { it.wire })
        assertEquals(listOf("Last", "4 wk", "12 wk", "All"), EfficiencyRange.entries.map { it.short })
        assertEquals("Last window", EfficiencyRange.LAST.title)
        assertEquals("All time", EfficiencyRange.ALL.title)
        // Numbered ranges count each account's own windows: weeks, or months
        // for a monthly quota.
        assertEquals("Last 4 weeks", EfficiencyRange.FOUR.title)
        assertEquals("Last 12 weeks", EfficiencyRange.TWELVE.titleFor("wk"))
        assertEquals("Last 12 months", EfficiencyRange.TWELVE.titleFor("mo"))
        assertEquals("All time", EfficiencyRange.ALL.titleFor("mo"))
        assertEquals("Last 4 weeks (4 months for monthly quotas)", EfficiencyRange.FOUR.description)
    }

    @Test
    fun stackSplitsUsedIntoYouRedlineAndLost() {
        val alpha = report().weekly!!.accounts[0]
        val split = alpha.split()
        assertEquals(0.65, split.you, 1e-9)
        assertEquals(0.10, split.redline, 1e-9)
        assertEquals(0.25, split.lost, 1e-9)
        // Unknown Redline puts all usage on "you" rather than inventing a zero.
        val bravo = report().weekly!!.accounts[1].split()
        assertEquals(0.6, bravo.you, 1e-9)
        assertEquals(0.0, bravo.redline, 1e-9)
    }

    @Test
    fun fillSeriesRunsOverTheWindowAndNeverShrinks() {
        val window = report().weekly!!.accounts[0].lastWindow!!
        val points = fillSeries(window)
        assertEquals(0.0, points.first().t, 1e-9)
        assertEquals(1.0, points.last().t, 1e-6)
        assertEquals(0.5, points[1].t, 1e-3)
        assertEquals(0.45, points[1].you, 1e-9)
        assertEquals(0.5, points[1].used, 1e-9)
        assertEquals(0.9, points.last().used, 1e-9)
        points.zipWithNext().forEach { (a, b) ->
            assertTrue(b.used >= a.used)
            assertTrue(b.used - b.you >= a.used - a.you)
        }
    }

    @Test
    fun fillSeriesKeepsRedlineMeasuredAfterUsageLevelsOff() {
        // A run can finish after the reading that already counted its tokens.
        val window = EfficiencyWindow(
            startedAt = "2026-07-01T00:00:00Z", endedAt = "2026-07-08T00:00:00Z",
            used = 0.8, lost = 0.2, redline = 0.3,
            curve = listOf(
                EfficiencyCurvePoint("2026-07-01T00:00:00Z", 0.0, 0.0),
                EfficiencyCurvePoint("2026-07-04T00:00:00Z", 0.8, 0.0),
                EfficiencyCurvePoint("2026-07-08T00:00:00Z", 0.8, 0.3),
            ),
        )
        val last = fillSeries(window).last()
        assertEquals(0.8, last.used, 1e-9)
        assertEquals(0.5, last.you, 1e-9)
    }

    @Test
    fun historyBarsSitOnARealTimeAxisAndFlagEarlyResets() {
        val alpha = report().weekly!!.accounts[0]
        val bars = historyBars(alpha.history)
        assertEquals(2, bars.size)
        assertEquals(0.0, bars[0].start, 1e-9)
        assertEquals(2.0 / 9.0, bars[0].end, 1e-6)
        assertTrue(bars[0].early)
        assertFalse(bars[1].early)
        assertEquals(1.0, bars[1].end, 1e-6)
        assertEquals(0.5, bars[0].you, 1e-9)
        assertEquals(0.1, bars[0].redline, 1e-9)
        assertEquals(0.4, bars[0].lost, 1e-9)
    }

    @Test
    fun monthTicksMarkEachMonthStartInsideTheSpan() {
        val ticks = monthTicks(
            java.time.Instant.parse("2026-07-20T00:00:00Z"),
            java.time.Instant.parse("2026-09-15T00:00:00Z"),
        )
        assertEquals(listOf("Aug", "Sep"), ticks.map { it.label })
        assertTrue(ticks[0].at > 0.0 && ticks[1].at < 1.0)
    }

    // Dates follow the phone's time zone, like the web page in a browser: a
    // window ending 03:00 UTC on Jul 17 ended on Jul 16 in Los Angeles.
    @Test
    fun datesUseTheDeviceTimeZone() {
        val la = java.time.ZoneId.of("America/Los_Angeles")
        assertEquals("Jul 16", shortDate("2026-07-17T03:00:00Z", la))
        assertEquals("Jul 17", shortDate("2026-07-17T03:00:00Z", java.time.ZoneOffset.UTC))
        val ticks = monthTicks(
            java.time.Instant.parse("2026-07-20T00:00:00Z"),
            java.time.Instant.parse("2026-08-01T03:00:00Z"),
            la,
        )
        // Aug 1 03:00 UTC is still Jul 31 in Los Angeles: no August tick yet.
        assertTrue(ticks.isEmpty())
    }

    // A window of a few days (an early reset) labels its axis with times, so
    // two ticks on the same day don't read "Dec 2 … Dec 2".
    @Test
    fun shortWindowAxisLabelsIncludeTheHour() {
        val start = java.time.Instant.parse("2026-12-02T05:00:00Z")
        val labels = fillAxisLabels(start, start.plusSeconds(26 * 3600), ticks = 2, zone = java.time.ZoneOffset.UTC)
        assertEquals(listOf("Dec 2, 5 AM", "Dec 2, 6 PM", "reset"), labels)
        assertEquals(labels.size, labels.distinct().size)
        val week = fillAxisLabels(start, start.plusSeconds(7 * 86_400), ticks = 7, zone = java.time.ZoneOffset.UTC)
        assertEquals("Wed", week.first())
        assertEquals("reset", week.last())
    }

    // A month-long (Cursor) window labels its axis with dates, a few of them,
    // since 31 weekday names cannot fit or tell the weeks apart.
    @Test
    fun monthWindowAxisUsesAFewDates() {
        val start = java.time.Instant.parse("2026-10-12T00:00:00Z")
        val end = java.time.Instant.parse("2026-11-12T00:00:00Z")
        val labels = fillAxisLabels(start, end, ticks = 31, zone = java.time.ZoneOffset.UTC)
        assertEquals("Oct 12", labels.first())
        assertEquals("Oct 20", labels[8])
        assertEquals("reset", labels.last())
        assertEquals(1, fillLabelEvery(ticks = 7, spanDays = 7.0, narrow = false))
        assertEquals(2, fillLabelEvery(ticks = 7, spanDays = 7.0, narrow = true))
        assertTrue(31 / fillLabelEvery(ticks = 31, spanDays = 31.0, narrow = true) <= 4)
    }

    // The hero says what the Redline figure covers when some accounts are not
    // calibrated, and why none is shown when no account is.
    @Test
    fun redlineNoteExplainsMissingMeasurements() {
        val accounts = report().weekly!!.accounts // Alpha measured, Bravo not
        assertEquals("Redline use measured on 1 of 2 accounts; — means not measured yet", redlineNote(accounts))
        assertNull(redlineNote(accounts.take(1)))
        assertEquals(
            "— Redline use isn't measured until an account has a calibrated allowance",
            redlineNote(accounts.drop(1)),
        )
    }

    @Test
    fun leaderboardDetailNamesLossAndMeaningfulRedline() {
        val alpha = report().weekly!!.accounts[0]
        assertEquals("0.50 wk lost · +0.2 Redline", leaderboardDetail(alpha, "wk"))
        val bravo = report().weekly!!.accounts[1]
        assertEquals("0.40 wk lost", leaderboardDetail(bravo, "wk"))
    }

    private fun lastReport() = parseEfficiencyReport(raw.replace("\"range\": \"all\"", "\"range\": \"last\""))

    @Test
    fun detailFindsAWeeklyAccountWithItsGroupUnits() {
        val detail = efficiencyDetail(report(), "acct-a", allTime = null)!!
        assertEquals("Alpha", detail.account.label)
        assertEquals("wk", detail.unit)
        assertEquals("weekly", detail.period)
        assertEquals(EfficiencyRange.ALL, detail.range)
        // A range report's own history is the timeline; it is not "all time" labelled
        // separately and there is nothing to compare all time with.
        assertEquals(2, detail.history.size)
        assertFalse(detail.historyIsAllTime)
        assertNull(detail.allTimeUsed)
    }

    @Test
    fun detailFindsAMonthlyAccountInMonths() {
        val detail = efficiencyDetail(report(), "acct-c", allTime = null)!!
        assertEquals("mo", detail.unit)
        assertEquals("monthly", detail.period)
    }

    @Test
    fun detailForAnAccountNotInTheReportIsNull() {
        assertNull(efficiencyDetail(report(), "acct-z", allTime = null))
    }

    @Test
    fun lastWindowDetailTakesItsTimelineAndAverageFromAllTime() {
        val detail = efficiencyDetail(lastReport(), "acct-b", allTime = report())!!
        assertTrue(detail.historyIsAllTime)
        assertEquals(report().weekly!!.accounts[1].history, detail.history)
        assertEquals(0.6, detail.allTimeUsed!!, 1e-9)
        // Until all time arrives, the last window alone is the timeline.
        val waiting = efficiencyDetail(lastReport(), "acct-a", allTime = null)!!
        assertFalse(waiting.historyIsAllTime)
        assertEquals(2, waiting.history.size)
        assertNull(waiting.allTimeUsed)
    }

    @Test
    fun comparesWithTheAllTimeAverageInWholePoints() {
        assertEquals("▲ 5 pts", allTimeDeltaText(0.754, 0.70))
        assertEquals("▼ 12 pts", allTimeDeltaText(0.5, 0.62))
        assertEquals("▲ 0 pts", allTimeDeltaText(0.6, 0.6))
    }

    @Test
    fun accountRowsDescribeThemselvesAsOpeningTheDetail() {
        val alpha = report().weekly!!.accounts[0]
        assertEquals("Open details for Alpha", openDetailLabel(alpha))
    }

    @Test
    fun chartDescriptionSummarisesUsedLostAndRedline() {
        val alpha = report().weekly!!.accounts[0]
        assertEquals(
            "Alpha: 75% used, 25% lost at reset, Redline jobs used 10%",
            efficiencyDescription(alpha),
        )
        val bravo = report().weekly!!.accounts[1]
        assertEquals(
            "Bravo: 60% used, 40% lost at reset, Redline use unknown",
            efficiencyDescription(bravo),
        )
    }

    @Test
    fun anUnmeasuredWindowIsShownAsTotalUsageNotUsageByYou() {
        val window = EfficiencyWindow(startedAt = "2026-07-01T00:00:00Z", endedAt = "2026-07-08T00:00:00Z", used = 0.6, lost = 0.4, redline = null)
        assertEquals(
            listOf(FillSegment(0.0, 0.6, "used in total", FillPart.TOTAL), FillSegment(0.6, 1.0, "expired at reset", FillPart.LOST)),
            fillSegments(window, finalUsed = 0.6, finalYou = 0.6),
        )
        val measured = window.copy(redline = 0.1)
        assertEquals(
            listOf("used by you", "Redline jobs", "expired at reset"),
            fillSegments(measured, finalUsed = 0.6, finalYou = 0.5).map { it.label },
        )
        val bars = historyBars(listOf(window, measured))
        assertFalse(bars[0].measured)
        assertTrue(bars[1].measured)
    }

    @Test
    fun legendKeysFollowWhatWasMeasured() {
        assertEquals(listOf("Used by you", "Used by Redline jobs", "Lost at reset"), legendKeys(early = false, unmeasured = false, noneMeasured = false))
        assertEquals(listOf("Used by you", "Used by Redline jobs", "Used (not split)", "Lost at reset"), legendKeys(early = false, unmeasured = true, noneMeasured = false))
        assertEquals(listOf("Used (not split)", "Lost at reset", "Reset came early"), legendKeys(early = true, unmeasured = true, noneMeasured = true))
    }

    @Test
    fun fillMarginsShrinkSoTheChartAlwaysHasRoom() {
        // Normal: full margins with the final-split column.
        val roomy = fillMargins(width = 330f, density = 1f, textScale = 1f)
        assertEquals(34f, roomy.left, 1e-3f)
        assertEquals(104f, roomy.right, 1e-3f)
        assertTrue(roomy.showSide)
        // 264dp at font scale 2: scaled margins (276dp) would leave nothing to draw.
        val tight = fillMargins(width = 264f, density = 1f, textScale = 2f)
        assertFalse(tight.showSide)
        assertTrue(264f - tight.left - tight.right >= 120f)
    }

    @Test
    fun theAllTimeComparisonIsOnlyPairedWithAReportOfTheSameEarlySetting() {
        val withEarly = report().copy(range = "last", excludeEarly = false)
        val allTimeWithout = report().copy(range = "all", excludeEarly = true)
        val detail = efficiencyDetail(withEarly, "acct-a", allTime = allTimeWithout)!!
        assertNull(detail.allTimeUsed)
        assertFalse(detail.historyIsAllTime)
        val allTimeWith = allTimeWithout.copy(excludeEarly = false)
        assertNotNull(efficiencyDetail(withEarly, "acct-a", allTime = allTimeWith)!!.allTimeUsed)
        assertTrue(parseEfficiencyReport("""{"range":"all","exclude_early":true,"groups":[]}""").excludeEarly)
    }

    @Test
    fun theLegendFollowsWhatIsDrawn() {
        val measured = EfficiencyWindow(startedAt = "2026-07-01T00:00:00Z", endedAt = "2026-07-08T00:00:00Z", used = 0.6, lost = 0.4, redline = 0.1)
        val unknown = measured.copy(redline = null)
        // A history chart with one measured window keeps the you/Redline keys.
        assertEquals(LegendMeasure(unmeasured = true, noneMeasured = false), legendMeasure(listOf(measured, unknown)))
        assertEquals(LegendMeasure(unmeasured = true, noneMeasured = true), legendMeasure(listOf(unknown)))
        assertEquals(LegendMeasure(unmeasured = false, noneMeasured = false), legendMeasure(listOf(measured)))
    }

    @Test
    fun compactFillMarginsStillLeaveRoomWhenTheyCan() {
        val narrow = fillMargins(width = 150f, density = 1f, textScale = 2f)
        assertFalse(narrow.showSide)
        assertTrue(150f - narrow.left - narrow.right >= 120f)
    }

    @Test
    fun theListLegendMeasuresWeeklyHistoryAndMonthlyTotals() {
        val unknown = EfficiencyWindow(startedAt = "2026-07-01T00:00:00Z", endedAt = "2026-07-08T00:00:00Z", used = 0.6, lost = 0.4, redline = null)
        val measured = unknown.copy(redline = 0.1)
        val weekly = EfficiencyAccount(providerAccountId = "w", label = "W", provider = "claude", windows = 1, used = 0.6, lost = 0.4, redline = null, history = listOf(unknown))
        // Monthly total unknown (one window unpriced), so its row is grey, though one window was measured.
        val monthly = weekly.copy(providerAccountId = "m", redline = null, history = listOf(measured, unknown))
        assertEquals(LegendMeasure(unmeasured = true, noneMeasured = true), listLegendMeasure(listOf(weekly), listOf(monthly), weeklyHistory = true))
        // Without history charts, both groups follow account totals.
        assertEquals(LegendMeasure(unmeasured = true, noneMeasured = true), listLegendMeasure(listOf(weekly), listOf(monthly), weeklyHistory = false))
        val measuredWeekly = weekly.copy(redline = 0.1, history = listOf(measured))
        assertEquals(LegendMeasure(unmeasured = true, noneMeasured = false), listLegendMeasure(listOf(measuredWeekly), listOf(monthly), weeklyHistory = true))
    }
}
