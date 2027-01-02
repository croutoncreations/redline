package com.croutoncreations.redline

import java.time.Instant
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

data class PushAction(
    val action: String,
    val target: String,
    val label: String,
    val kind: String = "announcement",
    val until: String = "15m",
)

/**
 * Android notification channels, in settings order. Android remembers each
 * person's choices by [id], so an id must never be renamed or reused.
 */
enum class PushChannel(val id: String, val label: String, val description: String, val urgent: Boolean) {
    RESETS("resets", "Banked resets", "Expiring, redeemed or not redeemed", true),
    ANNOUNCEMENTS("reset_announcements", "Reset announcements", "Codex and Antigravity resets announced or withdrawn", true),
    ACCOUNTS("accounts", "Accounts", "Accounts that need signing in", false),
    ERRORS("errors", "Errors", "Failed jobs, scheduler and primer errors", false),
    FIRESALE("firesale", "Firesale", "Firesales starting and ending", true),
    JOBS("jobs", "Jobs", "Jobs starting, completing or paused at a limit", false),
}

@Serializable
data class PushDelivery(
    val id: Long,
    @SerialName("event_type") val eventType: String,
    val title: String,
    val message: String,
    val data: Map<String, String> = emptyMap(),
) {
    val channel: String get() = when {
        eventType == "reset.announced" -> PushChannel.ANNOUNCEMENTS
        eventType.startsWith("reset.") -> PushChannel.RESETS
        eventType.startsWith("firesale.") -> PushChannel.FIRESALE
        eventType.startsWith("account.") -> PushChannel.ACCOUNTS
        // Paused at a usage limit: recorded as failed, but resumes by itself.
        eventType == "run.failed" && data["outcome"] == "usage_limit_waiting" -> PushChannel.JOBS
        eventType in listOf("run.failed", "scheduler.error", "primer.failed") -> PushChannel.ERRORS
        else -> PushChannel.JOBS
    }.id

    val displayTitle: String get() =
        if (data["test"] == "true" && !title.startsWith("Test", ignoreCase = true)) "Test: $title" else title

    /**
     * The desktop writes reset times as "Thu 19:19 UTC", because it cannot know
     * the phone's zone. Show the phone's own time instead. A message without a
     * recognised time is returned unchanged.
     */
    fun localizedMessage(zone: ZoneId, hour24: Boolean, locale: Locale = Locale.getDefault()): String {
        for (key in listOf("expires_at", "deadline", "effective_reset_at", "window_end")) {
            // A completed announcement states no time; a match is quoted text.
            if (key == "window_end" && data["kind"] == "COMPLETED") continue
            val instant = data[key]?.let { runCatching { Instant.parse(it) }.getOrNull() } ?: continue
            val utc = instant.atZone(ZoneOffset.UTC)
            val written = utc.format(DateTimeFormatter.ofPattern("EEE HH:mm 'UTC'", Locale.US))
            // Leave the quoted post alone: it comes before the time when it is
            // the original post, and after it when it is a tracker's summary.
            val start = if (data["quote_source"] == "original_post") message.lastIndexOf(written) else message.indexOf(written)
            if (start < 0) continue
            val local = instant.atZone(zone)
            val localText = local.format(DateTimeFormatter.ofPattern(if (hour24) "EEE HH:mm" else "EEE h:mm a", locale))
            return message.replaceRange(start, start + written.length, localText)
        }
        return message
    }

    /** What the Resets page opens on: an announcement key, "banked", or "" for the page; null for other alerts. */
    val resetsTarget: String? get() = when {
        eventType == "reset.announced" -> data["key"].orEmpty()
        eventType.startsWith("reset.") -> "banked"
        eventType.startsWith("firesale.") -> data["announcement_key"]?.takeIf { it.isNotBlank() }
        else -> null
    }

    val firesaleAction: PushAction? get() = when {
        eventType == "firesale.started" && data["trigger"] == "manual" ->
            data["account"]?.takeIf { it.isNotBlank() }?.let { PushAction("stop", it, "Stop firesale", "manual") }
        !data["manual_account"].isNullOrBlank() ->
            PushAction("start", data.getValue("manual_account"), "Start firesale", "manual", data["manual_for"] ?: "15m")
        // A completed reset can still offer one: an Antigravity reset that has
        // not reached the account yet.
        eventType == "reset.announced" && data["retracted"] != "true" &&
            (data["kind"] in listOf("PROMISED", "SCHEDULED") || data["firesale_action"] == "start") ->
            data["key"]?.takeIf { it.isNotBlank() }?.let { PushAction("start", it, "Start firesale") }
        eventType == "firesale.started" ->
            data["announcement_key"]?.takeIf { it.isNotBlank() }?.let { PushAction("stop", it, "Stop firesale") }
        else -> null
    }

    val actionLabels: List<String> get() = listOfNotNull(firesaleAction?.label, "Open")
}

/** A missing cursor is different from an initialised empty desktop (id zero). */
class PushCursor(var lastSeenId: Long?) {
    fun initialise(newestId: Long) {
        if (lastSeenId == null) lastSeenId = newestId
    }

    fun shouldNotify(id: Long): Boolean = lastSeenId?.let { id > it } ?: false

    fun advance(id: Long) {
        lastSeenId?.let { lastSeenId = maxOf(it, id) }
    }
}

object PushRegistration {
    fun isDue(tokenHash: String, registeredHash: String?, registeredAt: Long, now: Long): Boolean =
        tokenHash != registeredHash || now < registeredAt || now - registeredAt >= 7 * 24 * 60 * 60 * 1000L
}
