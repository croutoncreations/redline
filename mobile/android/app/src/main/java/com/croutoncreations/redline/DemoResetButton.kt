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

@Composable
internal fun DemoResetButton(demo: DemoSession) {
    val context = LocalContext.current
    val manager = context.getSystemService(NotificationManager::class.java)
    val tag = demo.controls.tag
    var preview by remember(demo) { mutableStateOf<String?>(null) }

    fun post(title: String, message: String, next: String?) {
        manager.createNotificationChannel(NotificationChannel(DEMO_CHANNEL, "Redline demo", NotificationManager.IMPORTANCE_HIGH))
        if (!demo.controls.allows(if (next == "Start") PushChannel.ANNOUNCEMENTS else PushChannel.FIRESALE) || !manager.areNotificationsEnabled() || manager.getNotificationChannel(DEMO_CHANNEL).importance == 0) {
            preview = message
            return
        }
        val builder = NotificationCompat.Builder(context, DEMO_CHANNEL)
            .setSmallIcon(R.drawable.redline_mark).setContentTitle("Demo · $title")
            .setContentText(message).setStyle(NotificationCompat.BigTextStyle().bigText(message))
            .setTimeoutAfter(900000L).setOnlyAlertOnce(true).setAutoCancel(true)
            .setContentIntent(PendingIntent.getActivity(context, 0, Intent(context, MainActivity::class.java)
                .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP), PendingIntent.FLAG_IMMUTABLE))
        if (next != null) {
            val intent = Intent("$tag.$next").setPackage(context.packageName)
            builder.addAction(0, "$next firesale", PendingIntent.getBroadcast(context, 0, intent, PendingIntent.FLAG_IMMUTABLE))
        }
        manager.notify(tag, 0, builder.build())
    }

    fun apply(start: Boolean) {
        if (!demo.applyDemoAlert(start)) {
            post("Check Studio", "Check the sample account, scheduling and active firesales in Usage.", null)
        } else if (start) {
            post("Firesale started", STARTED, "Stop")
        } else {
            post("Firesale stopped", "Studio is back to normal scheduling.", null)
        }
    }

    // Scope the receiver to this visit. No Firebase token, live actions or saved pairing.
    DisposableEffect(demo) {
        val receiver = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                when (intent.action) {
                    "$tag.Start" -> apply(true)
                    "$tag.Stop" -> apply(false)
                }
            }
        }
        ContextCompat.registerReceiver(context, receiver, IntentFilter("$tag.Start").apply { addAction("$tag.Stop") },
            ContextCompat.RECEIVER_NOT_EXPORTED)
        onDispose {
            context.unregisterReceiver(receiver)
            manager.cancel(tag, 0)
        }
    }

    fun simulate() = post("Reset announced", MESSAGE, "Start")
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { simulate() }
    TextButton(onClick = {
        if (demo.controls.allows(PushChannel.ANNOUNCEMENTS) && Build.VERSION.SDK_INT >= 33 && !manager.areNotificationsEnabled()) {
            permission.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else simulate()
    }) { Text("Simulate reset", color = TextPrimary) }
    preview?.let { message ->
        AlertDialog(onDismissRequest = { preview = null }, title = { Text("Offline demo · Reset alert") },
            text = { Text(message) }, confirmButton = {
                TextButton(onClick = { preview = null }) { Text("Close") }
            }, dismissButton = {
                if (message == MESSAGE) TextButton(onClick = { preview = null; apply(true) }) { Text("Start firesale") }
                if (message == STARTED) TextButton(onClick = { preview = null; apply(false) }) { Text("Stop firesale") }
            })
    }
}
