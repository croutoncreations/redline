package com.croutoncreations.redline

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat

class PushNotifications(private val context: Context) {
    private val manager = context.getSystemService(NotificationManager::class.java)

    fun channels() {
        manager.createNotificationChannels(listOf(
            NotificationChannel("resets", "Resets", NotificationManager.IMPORTANCE_HIGH),
            NotificationChannel("firesale", "Firesale", NotificationManager.IMPORTANCE_HIGH),
            NotificationChannel("jobs", "Jobs", NotificationManager.IMPORTANCE_DEFAULT),
            NotificationChannel("followups", "Follow-ups", NotificationManager.IMPORTANCE_DEFAULT),
            // Low importance: the waiting count makes no sound and never pops up.
            NotificationChannel(FOLLOWUP_BADGE_CHANNEL, "Follow-ups waiting", NotificationManager.IMPORTANCE_MIN),
        ))
    }

    fun post(delivery: PushDelivery, pairingIdentity: String) {
        if (!delivery.shouldPost) return
        val builder = builder(delivery.id, delivery.channel, delivery.displayTitle, delivery.message, delivery.opensInbox)
        val action = delivery.notificationAction
        // The policy's ordering is shared with the JVM tests and the renderer.
        for (label in delivery.actionLabels) {
            val intent = when (label) {
                "Open" -> open(delivery.id)
                PushDelivery.OPEN_INBOX -> openInbox(delivery.id)
                else -> {
                    checkNotNull(action)
                    val intent = Intent(context, NotificationActionReceiver::class.java).apply {
                        data = uri(delivery.id, action.action)
                        putExtra("id", delivery.id)
                        putExtra("channel", delivery.channel)
                        putExtra("title", delivery.displayTitle)
                        putExtra("target", action.target)
                        putExtra("kind", action.kind)
                        putExtra("until", action.until)
                        putExtra("action", action.action)
                        putExtra("pairing", pairingIdentity)
                    }
                    PendingIntent.getBroadcast(context, requestCode(delivery.id, action.action), intent, flags)
                }
            }
            builder.addAction(0, label, intent)
        }
        notify(delivery.id, builder)
    }

    fun result(id: Long, channel: String, title: String, text: String) {
        val inbox = channel == "followups"
        val builder = builder(id, channel, title, text, inbox)
        if (inbox) builder.addAction(0, PushDelivery.OPEN_INBOX, openInbox(id)) else builder.addAction(0, "Open", open(id))
        notify(id, builder)
    }

    /**
     * Keeps the launcher badge at the inbox's unread count: a silent
     * notification carries the number, and at zero every follow-ups
     * notification goes, and the badge with them.
     */
    fun showFollowupBadge(unread: Int, unreadHigh: Int) {
        when (val badge = followupBadge(unread, unreadHigh)) {
            FollowupBadge.Clear -> cancelFollowups()
            is FollowupBadge.Show -> {
                val builder = builder(0, FOLLOWUP_BADGE_CHANNEL, badge.text, "Open the Inbox to queue, snooze or dismiss them.", inbox = true)
                    .setNumber(badge.count)
                    .setSilent(true)
                    .setShowWhen(false)
                    .setAutoCancel(false)
                if (NotificationManagerCompat.from(context).areNotificationsEnabled()) {
                    manager.notify(FOLLOWUP_BADGE_TAG, 0, builder.build())
                }
            }
        }
    }

    private fun cancelFollowups() {
        manager.activeNotifications
            .filter { it.notification.channelId == "followups" || it.notification.channelId == FOLLOWUP_BADGE_CHANNEL }
            .forEach { manager.cancel(it.tag, it.id) }
    }

    private companion object {
        const val FOLLOWUP_BADGE_CHANNEL = "followups-badge"
        const val FOLLOWUP_BADGE_TAG = "followups:badge"
    }

    private fun builder(id: Long, channel: String, title: String, text: String, inbox: Boolean = false): NotificationCompat.Builder {
        channels()
        return NotificationCompat.Builder(context, channel)
            .setSmallIcon(R.drawable.redline_mark)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setContentIntent(if (inbox) openInbox(id) else open(id))
            .setAutoCancel(true)
            .setOnlyAlertOnce(true)
    }

    private fun notify(id: Long, builder: NotificationCompat.Builder) {
        if (NotificationManagerCompat.from(context).areNotificationsEnabled()) {
            manager.notify("delivery:$id", 0, builder.build())
        }
    }

    private fun open(id: Long): PendingIntent {
        val intent = Intent(context, MainActivity::class.java).apply {
            data = uri(id, "open")
            flags = Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP
        }
        return PendingIntent.getActivity(context, requestCode(id, "open"), intent, flags)
    }

    /** Opens the Inbox tab through the redline://inbox deep link. */
    private fun openInbox(id: Long): PendingIntent {
        val intent = Intent(context, MainActivity::class.java).apply {
            data = Uri.parse(INBOX_DEEP_LINK)
            flags = Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP
        }
        return PendingIntent.getActivity(context, requestCode(id, "inbox"), intent, flags)
    }

    private fun uri(id: Long, action: String): Uri = Uri.parse("redline://notification/$id/$action")
    private fun requestCode(id: Long, action: String): Int = 31 * id.hashCode() + action.hashCode()
    private val flags = PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
}
