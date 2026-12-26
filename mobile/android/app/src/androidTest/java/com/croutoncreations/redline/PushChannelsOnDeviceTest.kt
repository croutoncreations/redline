package com.croutoncreations.redline

import android.app.Notification
import android.app.NotificationManager
import android.os.SystemClock
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assume.assumeTrue
import org.junit.Test
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.Instant

/**
 * Posts synthetic deliveries through the real notification manager. Nothing is
 * fetched, and neither the pairing nor the delivery cursor is touched.
 */
class PushChannelsOnDeviceTest {
    private val context = InstrumentationRegistry.getInstrumentation().targetContext
    private val manager = context.getSystemService(NotificationManager::class.java)
    private val firstId = 9_000_000_000L
    private val events = listOf(
        "reset.expiring" to "resets", "reset.announced" to "reset_announcements", "account.needs_login" to "accounts", "run.failed" to "errors",
        "scheduler.error" to "errors", "firesale.ended" to "firesale", "run.completed" to "jobs",
    )

    private fun tag(index: Int) = "delivery:${firstId + index}"

    @After fun clear() = events.indices.forEach { manager.cancel(tag(it), 0) }

    /** The posted notification has only local time, without UTC. */
    @Test fun resetTimeIsPostedInLocalTimeOnly() {
        val at = "2026-07-16T19:19:00Z"
        assumeTrue("the device is on UTC", ZoneId.systemDefault().rules.getOffset(Instant.parse(at)) != ZoneOffset.UTC)
        val notifications = PushNotifications(context)
        notifications.channels()
        assumeTrue("notifications are not allowed for Redline", manager.areNotificationsEnabled())
        assumeTrue("the resets channel is off", manager.getNotificationChannel("resets").importance != NotificationManager.IMPORTANCE_NONE)
        notifications.post(PushDelivery(firstId, "reset.expiring", "Codex banked reset expiring",
            "1 reset expires in 24h (Thu 19:19 UTC).", mapOf("expires_at" to at)), "test")
        SystemClock.sleep(1_500)
        val extras = manager.activeNotifications.single { it.tag == tag(0) }.notification.extras
        assertEquals(null, extras.getCharSequence(Notification.EXTRA_SUB_TEXT))
        assertEquals(false, extras.getCharSequence(Notification.EXTRA_BIG_TEXT).toString().contains("UTC"))
        // Lets a caller take a screenshot: -e hold_ms 20000
        InstrumentationRegistry.getArguments().getString("hold_ms")?.let { SystemClock.sleep(it.toLong()) }
    }

    /** Channels the person has turned off are expected to show nothing. */
    @Test fun eachEventPostsToItsOwnChannelUnlessThatChannelIsOff() {
        val notifications = PushNotifications(context)
        notifications.channels()
        assumeTrue("notifications are not allowed for Redline", manager.areNotificationsEnabled())
        events.forEachIndexed { index, (event, _) ->
            notifications.post(PushDelivery(firstId + index, event, "Sample $event", "Synthetic", mapOf("test" to "true")), "test")
        }
        val expected = events.mapIndexedNotNull { index, (_, channel) ->
            (tag(index) to channel).takeIf { manager.getNotificationChannel(channel).importance != NotificationManager.IMPORTANCE_NONE }
        }.toMap()
        SystemClock.sleep(1_500)
        val shown = manager.activeNotifications.filter { it.tag in events.indices.map(::tag) }
            .associate { it.tag to it.notification.channelId }
        assertEquals(expected, shown)
    }
}
