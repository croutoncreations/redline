package com.croutoncreations.redline

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalContext
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat

private const val STARTED = "Studio can run extra sample jobs for 15 minutes."
private const val MESSAGE = "Studio resets soon. Try a 15-minute run."

// The demo survives activity recreation. Only hold the application context.
internal class DemoAlerts(private val demo: DemoSession, private val context: Context) {
    private val manager = context.getSystemService(NotificationManager::class.java)
    private val tag = demo.controls.tag
    var preview by mutableStateOf<String?>(null)

    private fun post(title: String, message: String, next: String?) {
        manager.createNotificationChannel(NotificationChannel(DEMO_CHANNEL, "Redline demo", NotificationManager.IMPORTANCE_HIGH))
        if (!demo.controls.allows(if (next == "Start") PushChannel.ANNOUNCEMENTS else PushChannel.FIRESALE) || !manager.areNotificationsEnabled() || manager.getNotificationChannel(DEMO_CHANNEL).importance == 0) {
            manager.cancel(tag, 0)
            preview = message
            return
        }
        preview = null
        val builder = NotificationCompat.Builder(context, DEMO_CHANNEL)
            .setSmallIcon(R.drawable.redline_mark).setContentTitle("Demo · $title")
            .setContentText(message).setStyle(NotificationCompat.BigTextStyle().bigText(message))
            .setTimeoutAfter(900000L).setOnlyAlertOnce(true).setAutoCancel(true)
            .setContentIntent(PendingIntent.getActivity(context, 7042, Intent(context, MainActivity::class.java)
                .putExtra(EXTRA_RESETS, "demo-reset")
                .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
        if (next != null) {
            val intent = Intent("$tag.$next").setPackage(context.packageName)
            builder.addAction(0, "$next firesale", PendingIntent.getBroadcast(context, 0, intent, PendingIntent.FLAG_IMMUTABLE))
        }
        manager.notify(tag, 0, builder.build())
    }

    fun handleAction(start: Boolean) {
        if (!demo.applyDemoAlert(start)) {
            post("Check Studio", "Check the sample account, scheduling and active firesales in Usage.", null)
        } else if (start) {
            post("Firesale started", STARTED, "Stop")
        } else {
            post("Firesale stopped", "Studio is back to normal scheduling.", null)
        }
    }

    // Scope the receiver to this visit. No Firebase token, live actions or saved pairing.
    private val receiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            when (intent.action) {
                "$tag.Start" -> handleAction(true)
                "$tag.Stop" -> handleAction(false)
            }
        }
    }

    init {
        ContextCompat.registerReceiver(context, receiver, IntentFilter("$tag.Start").apply { addAction("$tag.Stop") },
            ContextCompat.RECEIVER_NOT_EXPORTED)
    }

    fun close() {
        context.unregisterReceiver(receiver)
        manager.cancel(tag, 0)
    }

    fun notificationsEnabled() = manager.areNotificationsEnabled()
    fun simulate() = post("Reset announced", MESSAGE, "Start")
}

@Composable
internal fun DemoResetButton(demo: DemoSession) {
    val context = LocalContext.current.applicationContext
    val alerts = remember(demo) { demo.alerts ?: DemoAlerts(demo, context).also { demo.alerts = it } }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { alerts.simulate() }
    TextButton(onClick = {
        if (demo.controls.allows(PushChannel.ANNOUNCEMENTS) && Build.VERSION.SDK_INT >= 33 && !alerts.notificationsEnabled()) {
            permission.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else alerts.simulate()
    }) { Text("Simulate reset", color = TextPrimary) }
    alerts.preview?.let { message ->
        AlertDialog(onDismissRequest = { alerts.preview = null }, title = { Text("Offline demo · Reset alert") },
            text = { Text(message) }, confirmButton = {
                TextButton(onClick = { alerts.preview = null }) { Text("Close") }
            }, dismissButton = {
                if (message == MESSAGE) TextButton(onClick = { alerts.preview = null; alerts.handleAction(true) }) { Text("Start firesale") }
                if (message == STARTED) TextButton(onClick = { alerts.preview = null; alerts.handleAction(false) }) { Text("Stop firesale") }
            })
    }
}
