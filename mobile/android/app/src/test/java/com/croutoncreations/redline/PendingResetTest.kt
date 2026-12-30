package com.croutoncreations.redline

import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PendingResetTest {
    @Test
    fun attributionOnlyOpensKnownTrackers() {
        val reset = Json.decodeFromString<PendingReset>("""{"feeds":["unknown","codex-reset","codex-reset"]}""")
        assertEquals(listOf("codex-reset.com"), resetFeedHosts(reset.feeds))
        assertEquals(3, resetFeedHosts(emptyList()).size)
    }

    private val json = Json { ignoreUnknownKeys = true }

    @Test
    fun lineSaysDueByTheDeadlineWithCountdown() {
        val reset = PendingReset(kind = "PROMISED", expectedBy = "2026-12-01T21:00:00Z")
        assertEquals("Announced reset by 9 PM (in 2h 15m)", pendingResetLine(reset, 2 * 3600 + 15 * 60L) { "9 PM" })
    }

    @Test
    fun lineNotesARunningFiresale() {
        val reset = PendingReset(expectedBy = "x", firesale = true)
        assertEquals("Announced reset by 9 PM (in 1h) · firesale running", pendingResetLine(reset, 3600) { "9 PM" })
    }

    @Test
    fun countdownIsMeasuredNowAndEndsAtTheDeadline() {
        val reset = PendingReset(expectedBy = "2026-12-01T21:00:00Z", expectedInSeconds = 99_999)
        val before = java.time.Instant.parse("2026-12-01T20:00:00Z")
        assertEquals(3600L, pendingResetSecondsLeft(reset, before))
        assertNull(pendingResetSecondsLeft(reset, java.time.Instant.parse("2026-12-01T21:00:00Z")))
        assertNull(pendingResetSecondsLeft(PendingReset(expectedBy = "not a time"), before))
    }

    @Test
    fun sourceLineNamesTheAnnouncerAndHedges() {
        assertEquals("Announced by @thsottiaux · not confirmed for this account", pendingResetSourceLine(PendingReset(source = "thsottiaux")))
        assertEquals("Announced by a public post · not confirmed for this account", pendingResetSourceLine(PendingReset()))
    }

    @Test
    fun decodesFromCoreAndIsAbsentFromAnOlderDesktop() {
        val withReset = json.decodeFromString<ProviderUsage>(
            """{"id":"codex-main","provider":"codex","pending_reset":{"kind":"SCHEDULED","expected_by":"2026-12-01T21:00:00Z","expected_in_seconds":60,"source":"thsottiaux"}}""",
        )
        assertEquals("SCHEDULED", withReset.pendingReset?.kind)
        assertEquals(60L, withReset.pendingReset?.expectedInSeconds)
        assertNull(json.decodeFromString<ProviderUsage>("""{"id":"a","provider":"codex"}""").pendingReset)
    }
}
