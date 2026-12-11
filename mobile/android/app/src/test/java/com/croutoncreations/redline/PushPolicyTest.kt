package com.croutoncreations.redline

import org.junit.Assert.*
import org.junit.Test

class PushPolicyTest {
    @Test fun channelsFollowEventEvenForTests() {
        for ((event, channel) in listOf("reset.expiring" to "resets", "firesale.ended" to "firesale", "run.failed" to "jobs", "other" to "jobs")) {
            val delivery = PushDelivery(1, event, "Title", "Message", mapOf("test" to "true"))
            assertEquals(channel, delivery.channel)
            assertEquals("Test: Title", delivery.displayTitle)
            assertEquals(listOf("Open"), delivery.actionLabels)
        }
        assertEquals("Test reset", PushDelivery(1, "reset.expiring", "Test reset", "", mapOf("test" to "true")).displayTitle)
        assertEquals("Title", PushDelivery(1, "run.failed", "Title", "").displayTitle)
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

    @Test fun followupsUseTheirOwnChannelAndPostOnlyWhenPushWorthy() {
        val delivery = PushDelivery(3, "followup.proposed", "2 new follow-ups", "ToneClone onboarding: 1 important. Email slow",
            mapOf("count" to "2", "high" to "1", "push" to "true"))
        assertEquals("followups", delivery.channel)
        assertTrue(delivery.shouldPost)
        assertTrue(delivery.opensInbox)
        assertTrue(delivery.changesFollowupBadge)
        assertFalse(delivery.copy(data = delivery.data + ("push" to "false")).shouldPost)
        assertFalse(delivery.copy(data = delivery.data - "push").shouldPost)
        // Other events keep posting whatever their data says.
        assertTrue(PushDelivery(1, "run.failed", "", "", mapOf("push" to "false")).shouldPost)
        assertFalse(PushDelivery(1, "run.failed", "", "").opensInbox)
        assertFalse(PushDelivery(1, "run.failed", "", "").changesFollowupBadge)
    }

    @Test fun followupQueueActionOnlyForASingleImportantItem() {
        val many = PushDelivery(4, "followup.proposed", "3 new follow-ups", "", mapOf("count" to "3", "push" to "true"))
        assertNull(many.notificationAction)
        assertEquals(listOf("Open inbox"), many.actionLabels)

        val one = many.copy(data = mapOf("count" to "1", "push" to "true", "followup_id" to "fu-1"))
        assertEquals(PushAction("queue", "fu-1", "Queue", "followup"), one.notificationAction)
        assertEquals(listOf("Queue", "Open inbox"), one.actionLabels)
        assertNull(one.copy(data = one.data + ("followup_id" to " ")).notificationAction)
        // A followup_id on another event never becomes a Queue action.
        assertNull(PushDelivery(1, "run.failed", "", "", mapOf("followup_id" to "fu-1")).notificationAction)
    }

    @Test fun firesaleActionsAreTheNotificationActionForResets() {
        val delivery = PushDelivery(1, "reset.announced", "", "", mapOf("kind" to "SCHEDULED", "key" to "k"))
        assertEquals(delivery.firesaleAction, delivery.notificationAction)
    }

    @Test fun inboxDeepLinkIsRecognised() {
        assertTrue(isInboxDeepLink("redline://inbox"))
        assertTrue(isInboxDeepLink("redline://inbox/"))
        assertFalse(isInboxDeepLink("redline://notification/1/open"))
        assertFalse(isInboxDeepLink(null))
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

    @Test fun theLauncherBadgeFollowsTheUnreadCount() {
        assertEquals(FollowupBadge.Clear, followupBadge(0, 0))
        assertEquals(FollowupBadge.Show(1, "1 follow-up to decide"), followupBadge(1, 1))
        assertEquals(FollowupBadge.Show(4, "4 follow-ups to decide"), followupBadge(4, 2))
    }

    @Test fun onlyImportantUnreadItemsKeepAnEntryInTheShade() {
        // Low and medium items alone do not create a separate badge entry.
        assertEquals(FollowupBadge.Clear, followupBadge(3, 0))
    }

    @Test fun clearingTheBadgePreservesExplicitlyEnabledFollowupDeliveries() {
        val delivery = PushDelivery(7, "followup.proposed", "1 new follow-up", "Medium finding",
            mapOf("count" to "1", "high" to "0", "push" to "true"))
        assertTrue(delivery.shouldPost)
        val deliveryKey = "delivery:${delivery.id}" to 0
        val active = mutableMapOf(deliveryKey to delivery.message)
        val cancel: (String, Int) -> Unit = { tag, id -> active.remove(tag to id) }
        val show: (String, Int, FollowupBadge.Show) -> Unit = { tag, id, badge -> active[tag to id] = badge.text }

        // An earlier important item produced a silent badge beside the delivery.
        updateFollowupBadgeNotification(2, 1, cancel, show)
        assertEquals(2, active.size)
        // fetchWake posts the medium-only delivery before refreshing this count.
        updateFollowupBadgeNotification(1, 0, cancel, show)
        assertEquals(mapOf(deliveryKey to delivery.message), active)
        // Reading the inbox also clears only the badge, not delivered alerts.
        updateFollowupBadgeNotification(0, 0, cancel, show)
        assertEquals(mapOf(deliveryKey to delivery.message), active)
    }

}
