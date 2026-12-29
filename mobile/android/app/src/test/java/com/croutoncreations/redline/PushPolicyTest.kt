package com.croutoncreations.redline

import java.time.ZoneId
import java.util.Locale
import org.junit.Assert.*
import org.junit.Test

class PushPolicyTest {
    @Test fun channelsFollowEventEvenForTests() {
        for ((event, channel) in listOf("reset.expiring" to "resets", "reset.redeemed" to "resets",
            "reset.redeem_failed" to "resets", "reset.announced" to "reset_announcements", "firesale.ended" to "firesale", "other" to "jobs",
            "run.started" to "jobs", "run.completed" to "jobs", "run.failed" to "errors", "scheduler.error" to "errors", "primer.failed" to "errors",
            "account.needs_login" to "accounts", "account.session_key_needed" to "accounts")) {
            val delivery = PushDelivery(1, event, "Title", "Message", mapOf("test" to "true"))
            assertEquals(channel, delivery.channel)
            assertEquals("Test: Title", delivery.displayTitle)
            assertEquals(listOf("Open"), delivery.actionLabels)
        }
        assertEquals("Test reset", PushDelivery(1, "reset.expiring", "Test reset", "", mapOf("test" to "true")).displayTitle)
        assertEquals("Title", PushDelivery(1, "run.failed", "Title", "").displayTitle)
    }

    private fun localized(event: String, message: String, data: Map<String, String>, zone: String = "America/Los_Angeles", hour24: Boolean = false) =
        PushDelivery(1, event, "", message, data).localizedMessage(ZoneId.of(zone), hour24, Locale.US)

    @Test fun resetTimesUseThePhonesZone() {
        val message = "1 reset expires in 24h (Thu 19:19 UTC)."
        val data = mapOf("expires_at" to "2026-07-16T19:19:00Z")
        val pacific = localized("reset.expiring", message, data)
        assertEquals("1 reset expires in 24h (Thu 12:19 PM).", pacific)
        assertEquals("1 reset expires in 24h (Thu 12:19).", localized("reset.expiring", message, data, hour24 = true))
        assertEquals("1 reset expires in 24h (Fri 4:19 AM).", localized("reset.expiring", message, data, "Asia/Tokyo"))
    }

    @Test fun timesAreRewrittenEvenWhereLocalTimeIsUtc() {
        for ((zone, at, written) in listOf(
            Triple("UTC", "2026-07-16T19:19:00Z", "Thu 19:19 UTC"),
            Triple("Europe/London", "2026-01-15T19:19:00Z", "Thu 19:19 UTC"),
        )) {
            assertEquals("Expires Thu 7:19 PM.", localized("reset.expiring", "Expires $written.", mapOf("expires_at" to at), zone))
        }
    }

    @Test fun everyMessageWithATimeIsLocalized() {
        val both = mapOf("deadline" to "2026-07-19T08:15:00.123456789Z", "effective_reset_at" to "2026-07-17T17:41:00Z")
        assertEquals("Tibo announced a reset by Sun 1:15 AM. Running.",
            localized("firesale.started", "Tibo announced a reset by Sun 08:15 UTC. Running.", both))
        assertEquals("38% unused before Fri 10:41 AM.",
            localized("firesale.started", "38% unused before Fri 17:41 UTC.", both))
    }

    @Test fun quotedPostsKeepTheirOwnWords() {
        val end = "window_end" to "2026-07-19T08:15:00Z"
        assertEquals("Tibo: \"by Sun 08:15 UTC\". Promised by Sun 1:15 AM.",
            localized("reset.announced", "Tibo: \"by Sun 08:15 UTC\". Promised by Sun 08:15 UTC.", mapOf(end, "quote_source" to "original_post")))
        assertEquals("Promised by Sun 1:15 AM (tracker: \"by Sun 08:15 UTC\").",
            localized("reset.announced", "Promised by Sun 08:15 UTC (tracker: \"by Sun 08:15 UTC\").", mapOf(end, "quote_source" to "tracker_summary")))
        val completed = "Tibo: \"by Sun 08:15 UTC\". Reported complete."
        assertEquals(completed, localized("reset.announced", completed, mapOf(end, "kind" to "COMPLETED")))
    }

    @Test fun messagesWithoutARecognisedTimeAreUnchanged() {
        for (data in listOf(emptyMap(), mapOf("expires_at" to "soon"), mapOf("window_end" to ""), mapOf("expires_at" to "2026-07-16T19:20:00Z"))) {
            assertEquals("Expires Thu 19:19 UTC.", localized("reset.expiring", "Expires Thu 19:19 UTC.", data))
        }
    }

    @Test fun aRunWaitingForItsUsageLimitIsJobProgressNotAnError() {
        assertEquals("jobs", PushDelivery(1, "run.failed", "", "", mapOf("outcome" to "usage_limit_waiting")).channel)
        assertEquals("errors", PushDelivery(1, "run.failed", "", "", mapOf("outcome" to "")).channel)
    }

    @Test fun startOnlyForActivePromisedOrScheduledAnnouncements() {
        for (kind in listOf("PROMISED", "SCHEDULED", "COMPLETED", "IMMINENT", "", "promised")) {
            for (retracted in listOf("true", "false", "")) {
                val delivery = PushDelivery(1, "reset.announced", "", "", mapOf("kind" to kind, "key" to "key", "retracted" to retracted))
                val eligible = kind in listOf("PROMISED", "SCHEDULED") && retracted != "true"
                assertEquals(eligible, delivery.firesaleAction != null)
                if (eligible) {
                    assertEquals(PushAction("start", "key", "Start firesale"), delivery.firesaleAction)
                    assertEquals(listOf("Start firesale", "Open"), delivery.actionLabels)
                }
            }
        }
        assertNull(PushDelivery(1, "reset.expiring", "", "", mapOf("kind" to "SCHEDULED", "key" to "key")).firesaleAction)
        assertNull(PushDelivery(1, "reset.announced", "", "", mapOf("kind" to "SCHEDULED")).firesaleAction)
    }

    @Test fun aCompletedResetStillLandingOffersStart() {
        val landing = mapOf("kind" to "COMPLETED", "key" to "key", "firesale_action" to "start")
        assertEquals(PushAction("start", "key", "Start firesale"), PushDelivery(1, "reset.announced", "", "", landing).firesaleAction)
        assertNull(PushDelivery(1, "reset.announced", "", "", landing + ("retracted" to "true")).firesaleAction)
        assertNull(PushDelivery(1, "reset.announced", "", "", landing + ("firesale_action" to "")).firesaleAction)
    }

    @Test fun stopUsesAnnouncementKey() {
        val delivery = PushDelivery(2, "firesale.started", "", "", mapOf("announcement_key" to "a", "key" to "wrong"))
        assertEquals(PushAction("stop", "a", "Stop firesale"), delivery.firesaleAction)
        assertEquals(listOf("Stop firesale", "Open"), delivery.actionLabels)
        assertNull(delivery.copy(eventType = "firesale.ended").firesaleAction)
        assertNull(delivery.copy(data = emptyMap()).firesaleAction)
    }

    @Test fun manualActionsTakePrecedenceAndDefaultDuration() {
        val delivery = PushDelivery(1, "reset.announced", "", "", mapOf("manual_account" to "main", "kind" to "PROMISED", "key" to "announcement"))
        assertEquals(PushAction("start", "main", "Start firesale", "manual", "15m"), delivery.firesaleAction)
        assertEquals("2h", delivery.copy(data = delivery.data + ("manual_for" to "2h")).firesaleAction?.until)
        val stop = delivery.copy(eventType = "firesale.started", data = mapOf("trigger" to "manual", "account" to "main", "announcement_key" to "old"))
        assertEquals(PushAction("stop", "main", "Stop firesale", "manual"), stop.firesaleAction)
        assertNull(stop.copy(data = mapOf("trigger" to "manual")).firesaleAction)
        assertNull(delivery.copy(data = mapOf("manual_account" to " ")).firesaleAction)
    }

    @Test fun cursorInitialisesWithoutReplayingAndNeverRegresses() {
        val first = PushCursor(null)
        assertFalse(first.shouldNotify(12))
        first.initialise(12)
        assertEquals(12L, first.lastSeenId)
        assertFalse(first.shouldNotify(12))
        assertTrue(first.shouldNotify(13))
        first.advance(13)
        first.advance(4)
        first.initialise(99)
        assertEquals(13L, first.lastSeenId)
        assertFalse(first.shouldNotify(13))
        val restored = PushCursor(first.lastSeenId)
        assertTrue(restored.shouldNotify(14))
        val emptyDesktop = PushCursor(null)
        emptyDesktop.initialise(0)
        assertTrue(emptyDesktop.shouldNotify(1))
    }

    @Test fun registrationRefreshesOnChangeOrAfterSevenDays() {
        val week = 7 * 24 * 60 * 60 * 1000L
        assertTrue(PushRegistration.isDue("new", "old", 100, 101))
        assertFalse(PushRegistration.isDue("same", "same", 100, 100 + week - 1))
        assertTrue(PushRegistration.isDue("same", "same", 100, 100 + week))
        assertTrue(PushRegistration.isDue("same", "same", 100, 99))
    }
}
