package com.croutoncreations.redline

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout

class NotificationActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (!BuildConfig.PUSH_ENABLED) return
        val id = intent.getLongExtra("id", -1)
        val action = intent.getStringExtra("action") ?: return
        val target = intent.getStringExtra("target") ?: intent.getStringExtra("key") ?: return
        val kind = intent.getStringExtra("kind") ?: "announcement"
        val until = intent.getStringExtra("until") ?: "15m"
        val pairing = intent.getStringExtra("pairing") ?: return
        val queue = action == "queue" && kind == "followup"
        if (!queue && (kind !in listOf("announcement", "manual") || action !in listOf("start", "stop"))) return
        if (id < 0) return
        val pending = goAsync()
        CoroutineScope(Dispatchers.IO).launch {
            try {
                val settings = RedlineSettings(context)
                val holder = CoreClientHolder.shared(settings)
                val push = PushClient(context, settings, holder)
                val text = try {
                    withTimeout(9_000) {
                        if (queue) {
                            val profile = push.queueFollowup(pairing, target)
                            if (profile.isBlank()) "Queued" else "Queued on $profile"
                        } else {
                            push.firesaleAction(pairing, target, action, kind, until)
                            if (action == "start") "Firesale started" else "Firesale stopped"
                        }
                    }
                } catch (_: TimeoutCancellationException) {
                    "Request timed out; open Redline to check the result"
                } catch (error: Exception) {
                    if (queue) "Couldn't queue: ${push.followupError(error)}"
                    else "Firesale action failed: ${error.message ?: "desktop unreachable"}"
                }
                // An old PendingIntent must not resurrect a removed pairing's alert.
                if (settings.isPaired && pairing == PushClient.identity(settings)) {
                    val channel = intent.getStringExtra("channel") ?: if (queue) "followups" else "firesale"
                    PushNotifications(context).result(id, channel, intent.getStringExtra("title") ?: "Redline", text)
                }
            } catch (_: Exception) {
                Log.w("RedlinePush", "Notification action could not access local settings")
            } finally {
                pending.finish()
            }
        }
    }
}
