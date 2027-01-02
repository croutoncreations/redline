package com.croutoncreations.redline

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.text.format.DateFormat
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import java.time.ZoneId

/** Set on an alert's intent when it should open the Resets page; see [PushDelivery.resetsTarget]. */
internal const val EXTRA_RESETS = "resets"

class PushNotifications(private val context: Context) {
    private val manager = context.getSystemService(NotificationManager::class.java)

    fun channels() {
        manager.createNotificationChannels(PushChannel.entries.map {
            NotificationChannel(it.id, it.label, if (it.urgent) NotificationManager.IMPORTANCE_HIGH else NotificationManager.IMPORTANCE_DEFAULT)
                .apply { description = it.description }
        })
    }

    fun post(delivery: PushDelivery, pairingIdentity: String) {
        val message = delivery.localizedMessage(ZoneId.systemDefault(), DateFormat.is24HourFormat(context))
        val builder = builder(delivery.id, delivery.channel, delivery.displayTitle, message, delivery.resetsTarget)
        val action = delivery.firesaleAction
        // The policy's ordering is shared with the JVM tests and the renderer.
        for (label in delivery.actionLabels) {
            val intent = if (label == "Open") open(delivery.id, delivery.resetsTarget) else {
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
                    putExtra(EXTRA_RESETS, delivery.resetsTarget)
                }
                PendingIntent.getBroadcast(context, requestCode(delivery.id, action.action), intent, flags)
            }
            builder.addAction(0, label, intent)
        }
        notify(delivery.id, builder)
    }

    fun result(id: Long, channel: String, title: String, text: String, resetsTarget: String? = null) {
        notify(id, builder(id, channel, title, text, resetsTarget).addAction(0, "Open", open(id, resetsTarget)))
    }

    private fun builder(id: Long, channel: String, title: String, text: String, resetsTarget: String?): NotificationCompat.Builder {
        channels()
        return NotificationCompat.Builder(context, channel)
            .setSmallIcon(R.drawable.redline_mark)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setContentIntent(open(id, resetsTarget))
            .setAutoCancel(true)
            .setOnlyAlertOnce(true)
    }

    private fun notify(id: Long, builder: NotificationCompat.Builder) {
        if (NotificationManagerCompat.from(context).areNotificationsEnabled()) {
            manager.notify("delivery:$id", 0, builder.build())
        }
    }

    private fun open(id: Long, resetsTarget: String?): PendingIntent {
        val intent = Intent(context, MainActivity::class.java).apply {
            data = uri(id, "open")
            putExtra(EXTRA_RESETS, resetsTarget)
            flags = Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP
        }
        return PendingIntent.getActivity(context, requestCode(id, "open"), intent, flags)
    }

    private fun uri(id: Long, action: String): Uri = Uri.parse("redline://notification/$id/$action")
    private fun requestCode(id: Long, action: String): Int = 31 * id.hashCode() + action.hashCode()
    private val flags = PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
}
