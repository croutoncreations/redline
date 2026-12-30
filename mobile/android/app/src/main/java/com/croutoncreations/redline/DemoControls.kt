package com.croutoncreations.redline

import android.app.NotificationChannel
import android.app.NotificationManager
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp
import androidx.core.app.NotificationCompat

/** Owned by the synthetic session. Never writes pairing, FCM or live channel preferences. */
internal class DemoControls(val hosted: Boolean) {
    val tag = "demo." + java.util.UUID.randomUUID()
    var cancelTestAlert: (() -> Unit)? = null
    var enabled by mutableStateOf(true)
    val muted = mutableStateMapOf<PushChannel, Boolean>()
    fun allows(channel: PushChannel) = enabled && muted[channel] != true
}

internal const val DEMO_CHANNEL = "offline_demo"

@Composable
private fun DemoSwitch(label: String, description: String, checked: Boolean, change: (Boolean) -> Unit) {
    ListItem(
        headlineContent = { Text(label, color = TextPrimary, fontSize = 14.sp) },
        supportingContent = { Text(description, color = TextMuted, fontSize = 12.sp) },
        trailingContent = { Switch(checked, onCheckedChange = null) },
        colors = ListItemDefaults.colors(containerColor = PanelRaised),
        modifier = Modifier.toggleable(checked, role = Role.Switch, onValueChange = change),
    )
}

@Composable
internal fun ColumnScope.DemoSettings(controls: DemoControls, unpair: () -> Unit) {
    val context = LocalContext.current
    val manager = context.getSystemService(NotificationManager::class.java)
    var result by remember(controls) { mutableStateOf<String?>(null) }
    var confirm by remember(controls) { mutableStateOf(false) }
    Text("Notifications · Demo", color = TextMuted, fontSize = 12.sp, fontWeight = FontWeight.Bold)
    DemoSwitch("Push notifications", "Sample alerts only. Leaving resets these settings.", controls.enabled) {
        controls.enabled = it
        result = null
        if (!it) {
            manager.cancel(controls.tag, 0)
            manager.cancel(controls.tag, 1)
        }
    }
    if (controls.enabled) {
        PushChannel.entries.forEach { channel ->
            DemoSwitch(channel.label, channel.description, controls.allows(channel)) {
                controls.muted[channel] = !it
                result = null
            }
        }
        TextButton(onClick = {
            val channel = PushChannel.entries.firstOrNull(controls::allows)
            if (channel == null) {
                result = "Turn on a category to test an alert."
            } else {
                val text = "Demo · " + channel.label + " test notification"
                manager.createNotificationChannel(NotificationChannel(DEMO_CHANNEL, "Redline demo", NotificationManager.IMPORTANCE_HIGH))
                if (manager.areNotificationsEnabled() && manager.getNotificationChannel(DEMO_CHANNEL).importance > 0) {
                    controls.cancelTestAlert = { manager.cancel(controls.tag, 1) }
                    manager.notify(controls.tag, 1, NotificationCompat.Builder(context, DEMO_CHANNEL)
                        .setSmallIcon(R.drawable.redline_mark).setContentTitle(text)
                        .setContentText("Sample alert from your demo desktop.").setTimeoutAfter(60000).build())
                    result = "Sent a local test notification."
                } else {
                    result = "$text. Preview only. Android notifications are off."
                }
            }
        }) { Text("Send test notification", color = TextPrimary) }
        result?.let { Text(it, color = TextPrimary) }
    }
    HorizontalDivider(color = Line)
    Text("Device · Demo", color = TextMuted, fontSize = 12.sp, fontWeight = FontWeight.Bold)
    Text("Paired desktop · Demo computer", color = TextPrimary)
    Text(if (controls.hosted) "Connection · Hosted relay" else "Connection · Offline simulation", color = TextMuted)
    TextButton(onClick = { confirm = true }) { Text("Unpair this device", color = Danger) }
    if (confirm) AlertDialog(
        onDismissRequest = { confirm = false },
        title = { Text("Unpair this device?") },
        text = { Text("This ends the demo and clears its sample settings. You can reconnect from the welcome screen.") },
        confirmButton = { TextButton(onClick = unpair) { Text("Unpair") } },
        dismissButton = { TextButton(onClick = { confirm = false }) { Text("Cancel") } },
    )
}
