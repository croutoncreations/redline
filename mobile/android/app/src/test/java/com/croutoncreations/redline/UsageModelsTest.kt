package com.croutoncreations.redline

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class UsageModelsTest {

    /** The app must decode exactly what mobile/core emits. */
    @Test
    fun decodesCoreUsageJson() {
        val raw = """
        {
          "generated_at": "2026-07-20T19:00:00Z",
          "providers": [{
            "id": "claude-main", "provider": "claude",
            "paused": false, "stale": false,
            "session": {"remaining_percent": 62, "resets_in_seconds": 14400,
                        "resets_at": "2026-07-20T23:00:00Z"},
            "weekly": {"remaining_percent": 53, "resets_in_seconds": 345600,
                       "resets_at": "2026-07-24T19:00:00Z"},
            "pools": [{"key": "model:fable:weekly", "label": "Fable", "scope": "model",
                       "remaining_percent": 100, "resets_in_seconds": 345600,
                       "resets_at": "2026-07-24T19:00:00Z", "reset_inferred": true}]
          }]
        }
        """.trimIndent()

        val view = redlineJson.decodeFromString(UsageView.serializer(), raw)

        assertEquals(1, view.providers.size)
        val provider = view.providers[0]
        assertEquals("claude-main", provider.id)
        assertEquals(62, provider.session?.remainingPercent)
        assertEquals(53, provider.weekly?.remainingPercent)
        assertEquals(1, provider.pools.size)
        assertEquals("Fable", provider.pools[0].label)
        assertTrue(provider.pools[0].resetInferred)
    }

    @Test
    fun `decodes the reserve attached to a Spark short pool`() {
        val raw = """
        {"providers":[{"id":"codex-main","provider":"codex","pools":[
          {"key":"model:spark:short","label":"Spark","scope":"model","role":"short",
           "reserve_percent":25,"remaining_percent":80,"resets_in_seconds":3600}
        ]}]}
        """.trimIndent()

        val spark = redlineJson.decodeFromString(UsageView.serializer(), raw).providers[0].pools[0]
        assertEquals("short", spark.role)
        assertEquals(25, spark.reservePercent)
    }

    /** A newer desktop must not break an older app. */
    @Test
    fun ignoresUnknownFields() {
        val raw = """
        {"generated_at": "2026-07-20T19:00:00Z", "future_field": 42,
         "providers": [{"id": "a", "provider": "claude", "brand_new": {"x": 1}}]}
        """.trimIndent()

        val view = redlineJson.decodeFromString(UsageView.serializer(), raw)
        assertEquals("a", view.providers[0].id)
    }

    /** A provider with no snapshot renders without windows rather than crashing. */
    @Test
    fun handlesProviderWithoutSnapshot() {
        val raw = """
        {"providers": [{"id": "c", "provider": "codex", "error": "no usage snapshot yet"}]}
        """.trimIndent()

        val view = redlineJson.decodeFromString(UsageView.serializer(), raw)
        val provider = view.providers[0]
        assertNull(provider.session)
        assertNull(provider.weekly)
        assertEquals("No data", providerStatus(provider))
    }

    @Test
    fun formatsCountdowns() {
        assertEquals("now", formatCountdown(0))
        assertEquals("now", formatCountdown(-10))
        assertEquals("under a minute", formatCountdown(30))
        assertEquals("5m", formatCountdown(5 * 60))
        assertEquals("2h", formatCountdown(2 * 3600))
        assertEquals("2h 30m", formatCountdown(2 * 3600 + 30 * 60))
    }

    /**
     * Days must keep their hours.
     *
     * "1 day" covered everything from 24 to 47 hours, which is a 23 hour
     * ambiguity on exactly the number someone is planning around: whether a
     * window reopens tonight or tomorrow evening changes what you do next.
     */
    @Test
    fun countdownsOverADayKeepTheirHoursAndMinutes() {
        assertEquals("1d", formatCountdown(24 * 3600))
        assertEquals("1d 1h", formatCountdown(25 * 3600))
        assertEquals("1d 23h", formatCountdown(47 * 3600))
        assertEquals("2d", formatCountdown(48 * 3600))
        assertEquals("4d 6h", formatCountdown(4 * 24 * 3600 + 6 * 3600))
        // Minutes still matter just under a day, where the wait is short
        // enough to wait out.
        assertEquals("23h 45m", formatCountdown(23 * 3600 + 45 * 60))
        // Past a day, minutes are noise beside the hours.
        assertEquals("3d 2h", formatCountdown(3 * 24 * 3600 + 2 * 3600 + 45 * 60))
    }

    /**
     * The countdown is built into a sentence by the caller, so a value that
     * reads correctly alone can still be wrong in place: "now" produced
     * "Resets in now", and an inferred reset produced "Resets ~now".
     *
     * The label is therefore assembled in one place that knows about both.
     */
    @Test
    fun `an imminent reset reads as a sentence`() {
        assertEquals("Resets now", resetLabel(seconds = 0, inferred = false))
        assertEquals("Resets now", resetLabel(seconds = -30, inferred = false))
        assertEquals("Resets now", resetLabel(seconds = 20, inferred = false))

        // An inferred reset is a guess and still has to say so, without
        // becoming "Resets ~now".
        assertEquals("Resets about now", resetLabel(seconds = 0, inferred = true))
        assertEquals("Resets about now", resetLabel(seconds = 20, inferred = true))
    }

    @Test
    fun `an ordinary reset keeps the countdown`() {
        assertEquals("Resets in 2h 30m", resetLabel(seconds = 2 * 3600 + 30 * 60, inferred = false))
        assertEquals("Resets ~2h 30m", resetLabel(seconds = 2 * 3600 + 30 * 60, inferred = true))
        assertEquals("Resets in 1d 14h", resetLabel(seconds = 38 * 3600, inferred = false))
    }

    /**
     * The absolute time answers the other question people ask: not "how long"
     * but "when", which is what you match against a calendar.
     */
    @Test
    fun formatsTheAbsoluteResetTime() {
        // A fixed instant so the assertion does not depend on today.
        val friday = "2026-09-04T21:00:00Z"
        val zone = java.time.ZoneId.of("America/Los_Angeles")
        val now = java.time.Instant.parse("2026-09-02T21:00:00Z")

        // Two days out: named day plus time, because "Friday" is how people
        // hold a date in their head.
        assertEquals("Fri 2:00 PM", formatResetAt(friday, zone, now))

        // Later today: the day name would be noise.
        assertEquals(
            "8:30 PM",
            formatResetAt("2026-09-03T03:30:00Z", zone, java.time.Instant.parse("2026-09-03T01:00:00Z")),
        )

        // Tomorrow is worth naming as such rather than by weekday.
        assertEquals(
            "Tomorrow 2:00 PM",
            formatResetAt("2026-09-03T21:00:00Z", zone, now),
        )

        // Beyond a week a weekday alone is ambiguous, so use a date.
        assertEquals(
            "Sep 30, 2:00 PM",
            formatResetAt("2026-09-30T21:00:00Z", zone, now),
        )
    }

    /** A missing or unparseable timestamp must not crash or show junk. */
    @Test
    fun absoluteResetTimeToleratesBadInput() {
        val zone = java.time.ZoneId.of("America/Los_Angeles")
        val now = java.time.Instant.parse("2026-09-02T21:00:00Z")
        assertEquals("", formatResetAt("", zone, now))
        assertEquals("", formatResetAt("not a timestamp", zone, now))
    }

    /**
     * A five hour window the provider could not report must decode as unknown
     * rather than as absent, because the screen renders those differently: an
     * absent row says the limit does not exist, and that is the wrong thing to
     * tell someone deciding whether to start a run.
     */
    @Test
    fun `an unreadable session window decodes as unknown`() {
        val raw = """
            {"generated_at":"2026-09-03T14:57:00Z","providers":[
              {"id":"claude-main","provider":"claude","session_unknown":true,
               "weekly":{"remaining_percent":54,"resets_in_seconds":93600}}
            ]}
        """.trimIndent()

        val view = redlineJson.decodeFromString(UsageView.serializer(), raw)
        val provider = view.providers[0]

        assertNull("the window must not be invented", provider.session)
        assertTrue("the row should be shown as unknown", provider.sessionUnknown)
        // The weekly numbers were fine and must survive.
        assertEquals(54, provider.weekly?.remainingPercent)
        // Nothing here is an error or staleness: the data was fresh, one field
        // of it was simply missing.
        assertEquals("Live", providerStatus(provider))
    }

    /**
     * An untouched five hour window has not started: the provider only starts
     * its clock on first use. It decodes as a full window flagged not-started,
     * with no reset time, rather than as unknown.
     */
    @Test
    fun `an unstarted session window decodes as full and not started`() {
        val raw = """
            {"generated_at":"2026-09-27T19:19:00Z","providers":[
              {"id":"claude-main","provider":"claude",
               "session":{"remaining_percent":100,"not_started":true},
               "weekly":{"remaining_percent":87,"resets_in_seconds":403200}}
            ]}
        """.trimIndent()

        val provider = redlineJson.decodeFromString(UsageView.serializer(), raw).providers[0]
        val session = provider.session!!
        assertTrue(session.notStarted)
        assertEquals(100, session.remainingPercent)
        assertEquals("", session.resetsAt)
        assertFalse(provider.sessionUnknown)
    }

    /**
     * The sentence under an unstarted window says how it actually works --
     * five hours from first use -- rather than a countdown to a reset the
     * provider has not set.
     */
    @Test
    fun `an unstarted window describes its clock rather than a countdown`() {
        assertEquals(
            "Starts on first use · resets 5h after",
            windowResetSentence(Window(remainingPercent = 100, notStarted = true)),
        )
        // A started window keeps its ordinary countdown.
        assertEquals(
            "Resets in 2h 30m",
            windowResetSentence(Window(remainingPercent = 40, resetsInSeconds = 2 * 3600 + 30 * 60)),
        )
    }

    /** An older desktop sends no such field, and the row stays absent. */
    @Test
    fun `an older desktop payload leaves the row absent`() {
        val raw = """
            {"generated_at":"2026-09-03T14:57:00Z","providers":[
              {"id":"codex-main","provider":"codex",
               "weekly":{"remaining_percent":0,"resets_in_seconds":300000}}
            ]}
        """.trimIndent()

        val provider = redlineJson.decodeFromString(UsageView.serializer(), raw).providers[0]
        assertNull(provider.session)
        assertFalse(provider.sessionUnknown)
    }

    /** Error outranks paused: without data there is nothing to label paused. */
    @Test
    fun statusPrioritisesErrorThenPausedThenStale() {
        assertEquals(
            "No data",
            providerStatus(ProviderUsage(error = "boom", paused = true, stale = true)),
        )
        assertEquals("Paused", providerStatus(ProviderUsage(paused = true, stale = true)))
        assertEquals("Stale", providerStatus(ProviderUsage(stale = true)))
        assertEquals("Live", providerStatus(ProviderUsage()))
    }

    /**
     * Stale because the Mac's CLI signed out: the badge says so, and the line
     * under it is the short fix rather than the desktop's full paragraph.
     */
    @Test
    fun signedOutStaleProviderSaysSoAndShowsTheShortFix() {
        val signedOut = ProviderUsage(
            stale = true,
            error = "Usage data is stale; scheduling is paused until a fresh snapshot is available. Claude Code is signed out on this Mac; run `claude auth login` to sign in again",
            staleReason = "Claude Code is signed out · run claude auth login on your computer",
        )
        assertEquals("Signed out", providerStatus(signedOut))
        assertEquals("Claude Code is signed out · run claude auth login on your computer", providerProblem(signedOut))

        // Unchanged for any other stale cause: an error string outranks "Stale",
        // exactly as before this change.
        val plainStale = ProviderUsage(stale = true, error = "Usage data is stale; scheduling is paused until a fresh snapshot is available.")
        assertEquals("No data", providerStatus(plainStale))
        assertEquals(plainStale.error, providerProblem(plainStale))
        assertEquals("", providerProblem(ProviderUsage()))
    }

    /** A stale reason is not by itself a sign-out: the badge must not claim one. */
    @Test
    fun onlyASignOutStaleReasonSaysSignedOut() {
        val oldAtSource = ProviderUsage(
            stale = true,
            error = "OpenUsage reports this account's usage as out of date.",
            staleReason = "OpenUsage says these numbers are out of date",
        )
        assertEquals("No data", providerStatus(oldAtSource))
        assertEquals("Stale", providerStatus(oldAtSource.copy(error = "")))

        val otherGoogleAccount = ProviderUsage(
            stale = true,
            staleReason = "agy is signed in to a different Google account than before · sign it back in on your computer",
        )
        assertEquals("Accounts differ", providerStatus(otherGoogleAccount))

        val openUsageSignedOut = ProviderUsage(
            stale = true,
            staleReason = "Signed out in OpenUsage · sign this account in to OpenUsage on your computer",
        )
        assertEquals("Signed out", providerStatus(openUsageSignedOut))
    }
}

/**
 * The header must describe what is actually happening, derived from all of
 * the state rather than from the stream's opinion alone.
 *
 * Three fields each told a partial truth. The stream said "relayed" the moment
 * it found a relay configured -- before any relayed request had succeeded --
 * so on a real phone the pill read "relayed" above "Cannot reach Redline" for
 * a day while the relay had never carried a byte. Meanwhile [UsageUiState.transport]
 * knew the last successful route and [UsageUiState.failure] knew the last
 * attempt had failed, and neither was consulted.
 *
 * A route is only a fact once a request has travelled it.
 */
class ConnectionStatusTest {

    private val data = UsageView()

    @Test
    fun `a configured relay that has never carried data is not relayed`() {
        val state = UsageUiState(live = LiveState.RELAYED, failure = UsageUiState.Failure.UNREACHABLE)
        assertEquals(ConnectionStatus.UNREACHABLE, state.connection)
    }

    @Test
    fun `relayed means a relayed request succeeded`() {
        val state = UsageUiState(live = LiveState.RELAYED, view = data, transport = Transport.Relay)
        assertEquals(ConnectionStatus.RELAYED, state.connection)
    }

    @Test
    fun `a failure over good data is stale, whichever route carried the data`() {
        for (route in Transport.values()) {
            val state = UsageUiState(
                live = LiveState.RELAYED,
                view = data,
                transport = route,
                failure = UsageUiState.Failure.UNREACHABLE,
            )
            assertEquals("route $route", ConnectionStatus.STALE, state.connection)
        }
    }

    @Test
    fun `a live stream outranks everything`() {
        val state = UsageUiState(live = LiveState.LIVE, view = data, transport = Transport.Direct)
        assertEquals(ConnectionStatus.LIVE, state.connection)
    }

    @Test
    fun `connecting and reconnecting are reported while there is nothing to contradict them`() {
        assertEquals(ConnectionStatus.CONNECTING, UsageUiState(live = LiveState.CONNECTING).connection)
        assertEquals(
            ConnectionStatus.RECONNECTING,
            UsageUiState(live = LiveState.RECONNECTING, view = data).connection,
        )
    }

    @Test
    fun `direct data with no stream yet is neither live nor offline`() {
        // First load succeeded over the tailnet but the stream has not reported.
        val state = UsageUiState(live = LiveState.OFFLINE, view = data, transport = Transport.Direct)
        assertEquals(ConnectionStatus.CONNECTING, state.connection)
    }

    @Test
    fun `nothing loaded and nothing failing is quiet`() {
        assertEquals(ConnectionStatus.NONE, UsageUiState().connection)
    }

    @Test
    fun `a failure with nothing on screen is unreachable`() {
        val state = UsageUiState(failure = UsageUiState.Failure.UNREACHABLE)
        assertEquals(ConnectionStatus.UNREACHABLE, state.connection)
    }
}

/**
 * The pace mark: where the remaining bar's edge would be if usage were spread
 * evenly across the window. The bar shows what is left, so the mark sits at
 * 100 minus the elapsed fraction, and the two are read together -- bar past the
 * mark means there is more left than the clock would suggest; bar short of it
 * means the window is being spent faster than it is passing.
 */
class PaceTest {

    @Test
    fun `the mark is where the bar would be on an even spend`() {
        assertEquals(80, paceMarkPercent(elapsedPercent = 20))
        assertEquals(50, paceMarkPercent(elapsedPercent = 50))
        assertEquals(0, paceMarkPercent(elapsedPercent = 100))
    }

    @Test
    fun `more left than the clock suggests is ahead`() {
        assertEquals(Pace.AHEAD, paceOf(remainingPercent = 70, elapsedPercent = 50))
    }

    @Test
    fun `less left than the clock suggests is behind`() {
        assertEquals(Pace.BEHIND, paceOf(remainingPercent = 30, elapsedPercent = 50))
    }

    @Test
    fun `within a few points either way is on pace`() {
        assertEquals(Pace.ON_PACE, paceOf(remainingPercent = 50, elapsedPercent = 50))
        assertEquals(Pace.ON_PACE, paceOf(remainingPercent = 53, elapsedPercent = 50))
        assertEquals(Pace.ON_PACE, paceOf(remainingPercent = 47, elapsedPercent = 50))
    }

    @Test
    fun `the window model carries the elapsed fraction`() {
        val window = redlineJson.decodeFromString(
            Window.serializer(),
            """{"remaining_percent":58,"resets_in_seconds":3600,"elapsed_percent":42}""",
        )
        assertEquals(42, window.elapsedPercent)
    }

    @Test
    fun `an older desktop that sends no elapsed reads as the window start`() {
        val window = redlineJson.decodeFromString(
            Window.serializer(),
            """{"remaining_percent":58,"resets_in_seconds":3600}""",
        )
        assertEquals(0, window.elapsedPercent)
    }
}

/**
 * The line under a provider's meters that says what Redline is doing with it.
 *
 * The zones on the bars show WHERE the scheduler's lines are; this says which
 * side of them the provider is on and, when it is waiting, what it is waiting
 * for. Assembled in one tested place so the words and the drawn lines cannot
 * disagree.
 */
class SchedulingLineTest {

    private val floors = listOf(
        WeeklyFloor(percent = 50, armsInSeconds = 86_400, armed = false),
        WeeklyFloor(percent = 20, armsInSeconds = 259_200, armed = false),
    )

    @Test
    fun `dispatching says so`() {
        val s = Scheduling(reservePercent = 25, weeklyFloors = floors, decision = "ADMIT", reason = "weekly remaining exceeds prorated short-window throughput")
        assertEquals("Eligible · weekly remaining exceeds prorated short-window throughput", schedulingLine(s))
    }

    @Test
    fun `waiting with a projected start names the time`() {
        val s = Scheduling(decision = "WAIT", reason = "no actionable weekly overflow", projectedTriggerAt = "2026-09-06T20:00:00Z")
        val line = schedulingLine(s, formatTime = { "Sun 8:03 PM" })
        assertEquals("Waiting · jobs from Sun 8:03 PM if usage stays flat", line)
    }

    @Test
    fun `waiting with no projection says when the next floor arms`() {
        val s = Scheduling(weeklyFloors = floors, decision = "WAIT", reason = "no actionable weekly overflow")
        assertEquals("Waiting · 50% floor arms in 1d", schedulingLine(s))
    }

    @Test
    fun `waiting on an armed floor names the floor`() {
        val armed = listOf(WeeklyFloor(percent = 50, armsInSeconds = 0, armed = true), floors[1])
        val s = Scheduling(weeklyFloors = armed, decision = "WAIT", reason = "no pace threshold matched")
        assertEquals("Waiting · runs while weekly stays above 50%", schedulingLine(s))
    }

    @Test
    fun `waiting with nothing to wait for gives the reason`() {
        val s = Scheduling(decision = "WAIT", reason = "current 5-hour reserve protected")
        assertEquals("Waiting · current 5-hour reserve protected", schedulingLine(s))
    }

    @Test
    fun `no decision yet is quiet`() {
        assertEquals("", schedulingLine(Scheduling(reservePercent = 25)))
    }

    @Test
    fun `the armed floor is the last armed one, the next is the first unarmed`() {
        val s = Scheduling(weeklyFloors = listOf(
            WeeklyFloor(50, 0, true), WeeklyFloor(20, 0, true), WeeklyFloor(10, 3600, false),
        ))
        assertEquals(20, s.armedFloor?.percent)
        assertEquals(10, s.nextFloor?.percent)
    }
}

/**
 * A window that has run out is not behind pace. Its numbers are the last
 * sample before the reset, and judging them against a mark at zero would flag
 * every snapshot from the final minutes -- seen on a real phone as an amber
 * tick at the left edge of a bar reading "Resets now".
 */
class PaceAtTheResetTest {
    @Test
    fun `a spent window is on pace, whatever is left in it`() {
        assertEquals(Pace.ON_PACE, paceOf(remainingPercent = 28, elapsedPercent = 100))
        assertEquals(Pace.ON_PACE, paceOf(remainingPercent = 0, elapsedPercent = 100))
    }
}
