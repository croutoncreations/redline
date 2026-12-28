package com.croutoncreations.redline

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CapacityRingsModelsTest {
    @Test
    fun musePersonalAssistantUsesOnlyTheWeeklyRing() {
        val muse = account("muse", provider = "muse", weekly = 48, session = null)
        assertTrue(muse.isMuse)
        assertEquals("Muse personal assistant", ringProviderName(muse.provider))
        assertEquals("M", providerGlyph(muse.provider))
        assertEquals(48, ringWindow(muse.weekly, false)?.remainingPercent)
        assertNull(ringWindow(muse.session, false))
        assertFalse(account("claude").isMuse)
    }


    private fun account(
        id: String,
        provider: String = "claude",
        weekly: Int? = 60,
        session: Int? = 70,
        decision: String = "RUN",
        paused: Boolean = false,
        status: String = "ok",
    ) = ProviderUsage(
        id = id, provider = provider, label = id, accountStatus = status, paused = paused,
        weekly = weekly?.let { Window(remainingPercent = it, resetsInSeconds = 3600, elapsedPercent = 40) },
        session = session?.let { Window(remainingPercent = it, resetsInSeconds = 600, elapsedPercent = 30) },
        scheduling = Scheduling(decision = decision),
    )

    @Test
    fun paceGapIsSpareAboveEvenSpendAndBehindBelowIt() {
        // 40% of the window gone: an even spend leaves 60.
        assertEquals(PaceGap.Spare(28), paceGapOf(88, 40))
        assertEquals(PaceGap.Behind(12), paceGapOf(48, 40))
        assertEquals(PaceGap.OnPace, paceGapOf(63, 40))
    }

    @Test
    fun smallSurplusIsNotCalledSpare() {
        // Behind keeps paceOf's 5-point tolerance; spare needs 15.
        assertEquals(PaceGap.OnPace, paceGapOf(74, 40))
        assertEquals(PaceGap.Spare(15), paceGapOf(75, 40))
        assertEquals(PaceGap.Behind(6), paceGapOf(54, 40))
    }

    @Test
    fun paceIsUnknownRatherThanGuessed() {
        assertEquals(PaceGap.Unknown, paceGapOf(50, 0))
        assertEquals(PaceGap.Unknown, paceGapOf(50, 40, known = false))
        val stale = ringWindow(Window(remainingPercent = 50, elapsedPercent = 40), outOfDate = true)!!
        assertEquals(PaceGap.Unknown, stale.gap)
        val notStarted = ringWindow(Window(remainingPercent = 100, notStarted = true, elapsedPercent = 10), outOfDate = false)!!
        assertEquals(PaceGap.Unknown, notStarted.gap)
    }

    @Test
    fun gapWordingNeverPromisesARunOutTime() {
        assertEquals("28 pts ahead · ~28% spare before reset", paceGapWords(PaceGap.Spare(28)))
        assertEquals("12 pts behind pace", paceGapWords(PaceGap.Behind(12)))
        assertEquals("+5", paceGapShort(PaceGap.Spare(5)))
        assertEquals("\u221212", paceGapShort(PaceGap.Behind(12)))
        assertEquals("?", paceGapShort(PaceGap.Unknown))
    }

    @Test
    fun summaryCountsAndTakesTheMinimumNeverASum() {
        val summary = capacitySummary(
            listOf(
                account("a", weekly = 80, session = 12),
                account("b", weekly = 40, session = 90),
                account("c", paused = true),
            ),
        )
        assertEquals(2, summary.dispatching)
        assertEquals(3, summary.total)
        assertEquals("1 held: paused", summary.heldLine)
        assertEquals(LowestRunning("a", "5-hour", 12, 600), summary.lowest)
    }

    @Test
    fun onlyBrokenSessionsNeedAttention() {
        val (attention, rest) = capacitySections(
            listOf(
                account("fine"),
                account("paused", paused = true),
                account("low", weekly = 20),
                account("used", weekly = 0, decision = "WAIT"),
                account("waiting", decision = "WAIT"),
                account("signed", status = "signed_out"),
                account("broken").copy(error = "token rejected"),
                account("stale-signed").copy(stale = true, staleReason = "Claude CLI signed out"),
                account("stale-plain").copy(stale = true),
            ),
        )
        assertEquals(listOf("signed", "broken", "stale-signed"), attention.map { it.id })
        assertEquals(listOf("fine", "paused", "low", "used", "waiting", "stale-plain"), rest.map { it.id })
    }

    @Test
    fun creditsArePacedOverTheGrantAndShowDollars() {
        val credits = CreditsView(headline = "\$86.99 left", remainingPercent = 87, elapsedPercent = 30)
        val window = creditsWindow(credits, outOfDate = false)!!
        assertEquals(PaceGap.Spare(17), window.gap)
        assertEquals("\$86.99", creditsAmount(credits))
        assertEquals("\$1,250", creditsAmount(credits.copy(headline = "\$1,250.40 left")))
        assertEquals("—", creditsAmount(CreditsView(signedOut = true, headline = "Session key needed")))
        assertNull(creditsWindow(CreditsView(noPromo = true), outOfDate = false))
    }

    @Test
    fun monthlyAllowanceIsLabelledMonthly() {
        assertEquals("Mo", longWindowShort(account("c").copy(weeklyLabel = "Monthly allowance")))
        assertEquals("Monthly", longWindowName(account("c").copy(weeklyLabel = "Monthly allowance")))
        assertEquals("Wk", longWindowShort(account("c")))
    }

    @Test
    fun cursorSplitsIntoPoolsAndGrokTiles() {
        val cursor = CursorUsage(
            groups = listOf(
                CursorGroup("monthly", "Monthly", listOf(CursorMeter(label = "Cursor Models", hasLimit = true), CursorMeter(label = "Other Models", hasLimit = true))),
                CursorGroup("weekly", "Weekly", listOf(CursorMeter(label = "Grok Bot", hasLimit = true))),
                CursorGroup("on_demand", "On-demand", listOf(CursorMeter(label = "Spend", hasLimit = false))),
            ),
        )
        assertEquals(listOf("Grok models", "Grok Bot"), cursorTiles(cursor).map { it.title })
    }

    @Test
    fun cursorIsNamedGrokOnTheRingLayoutOnly() {
        assertEquals("Grok", ringProviderName("cursor"))
        assertEquals("Grok", providerFilterLabel("cursor"))
        assertEquals("Claude", ringProviderName("claude"))
        // The classic layout and other screens keep the provider's own name.
        assertEquals("Cursor", providerDisplayName("cursor"))
        assertEquals("Antigravity", providerDisplayName("antigravity"))
        assertEquals("Antigravity", ringProviderName("antigravity"))
        assertEquals("Ag", providerGlyph("antigravity"))
    }

    @Test
    fun statusFollowsDispatchNotUsage() {
        assertEquals("Eligible", tileStatus(account("a", weekly = 5)).label)
        assertEquals("Held · used up", tileStatus(account("a", weekly = 0, decision = "WAIT")).label)
        assertEquals("Waiting", tileStatus(account("a", decision = "WAIT")).label)
        assertEquals("Out of date", tileStatus(account("a").copy(stale = true)).label)
        assertEquals("Sign in", tileStatus(account("a", status = "signed_out")).label)
    }

    @Test
    fun staleNumbersAreNotTheLowest() {
        assertNull(tightestRemaining(account("a", weekly = 3).copy(stale = true)))
    }

    @Test
    fun gridShrinksWithTheFleetAndGoesSingleColumnAtLargeFont() {
        assertEquals(1, tileColumns(1, 1f))
        assertEquals(2, tileColumns(3, 1f))
        assertEquals(3, tileColumns(12, 1f))
        assertEquals(1, tileColumns(12, 1.3f))
    }

    @Test
    fun filtersOnlyForAMixedFleet() {
        val claudes = (1..8).map { account("c$it") }
        assertFalse(showProviderFilters(claudes))
        assertTrue(showProviderFilters(claudes + account("x", provider = "codex")))
        assertFalse(showProviderFilters(listOf(account("a"), account("b", provider = "codex"))))
        assertEquals("credits", providerFilterKey(account("o", provider = "openai-api-credits")))
    }

    @Test
    fun bankedExpiriesGroupByDateAndSayExpires() {
        val group = ResetKindGroup(label = "Fable", available = 3, expiries = listOf("a", "a", "b"))
        assertEquals("expires Dec 6 ×2 · Dec 14", kindExpiryLine(group) { if (it == "a") "Dec 6" else "Dec 14" })
        assertEquals("", kindExpiryLine(ResetKindGroup(label = "Full", available = 1)))
    }

    @Test
    fun resetChipCountsAndWarnsWithinADay() {
        val now = java.time.Instant.parse("2026-12-02T12:00:00Z")
        val base = account("a")
        assertNull(resetChip(base, now))
        assertNull(resetChip(base.copy(bankedResets = 0), now))
        val later = base.copy(resetCredits = ResetCredits(available = 2, expiries = listOf("2026-12-05T12:00:00Z")))
        assertEquals(ResetChip(2, null), resetChip(later, now))
        assertEquals("2", resetChip(later, now)!!.label)
        val soon = base.copy(resetCredits = ResetCredits(available = 3, expiries = listOf("2026-12-02T08:00:00Z", "2026-12-03T06:00:00Z", "2026-12-09T00:00:00Z")))
        // The lapsed one is ignored; the next is 18h away.
        assertEquals(ResetChip(3, 18 * 3600), resetChip(soon, now))
        assertEquals("3 · 18h", resetChip(soon, now)!!.label)
        assertEquals("3 banked resets, one expires in 18h", resetChipSentence(resetChip(soon, now)!!))
        // Out of date: the count stays, the urgency does not.
        assertEquals(ResetChip(3, null), resetChip(soon.copy(stale = true), now))
        // An older desktop sends only the count.
        assertEquals(ResetChip(1, null), resetChip(base.copy(bankedResets = 1), now))
    }

    @Test
    fun shortCountdownRollsRoundedMinutesOverToAnHour() {
        assertEquals("59m", shortCountdown(59 * 60))
        assertEquals("1h", shortCountdown(59 * 60 + 1))
        assertEquals("1h", shortCountdown(3599))
        assertEquals("1h", shortCountdown(3600))
        assertEquals("2h", shortCountdown(3601))
    }

    @Test
    fun floorsLineSaysArmedOrWhenItArms() {
        val scheduling = Scheduling(weeklyFloors = listOf(WeeklyFloor(50, 0, armed = true), WeeklyFloor(20, 7200)))
        assertEquals("50% armed · 20% arms in 2h", weeklyFloorsLine(scheduling))
    }

    @Test
    fun aPausedAccountNeverSaysDispatching() {
        // The core can copy paused with a RUN decision; the badge says Paused.
        val paused = account("p", decision = "RUN", paused = true)
        assertEquals("Paused · no new jobs start until you resume", ringSchedulingLine(paused, paused.scheduling!!))
        val running = account("r", decision = "RUN")
        assertTrue(ringSchedulingLine(running, running.scheduling!!).startsWith("Eligible"))
        val none = account("n", decision = "", paused = true)
        assertEquals("", ringSchedulingLine(none, none.scheduling!!))
    }
}
