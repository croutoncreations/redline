package com.croutoncreations.redline

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

data class PushAction(
    val action: String,
    val target: String,
    val label: String,
    val kind: String = "announcement",
    val until: String = "15m",
)

@Serializable
data class PushDelivery(
    val id: Long,
    @SerialName("event_type") val eventType: String,
    val title: String,
    val message: String,
    val data: Map<String, String> = emptyMap(),
) {
    val channel: String get() = when {
        eventType.startsWith("reset.") -> "resets"
        eventType.startsWith("firesale.") -> "firesale"
        isFollowups -> "followups"
        else -> "jobs"
    }

    private val isFollowups: Boolean get() = eventType == FOLLOWUP_PROPOSED

    /**
     * Follow-up proposals are recorded for the inbox badge even when they are
     * not worth a push, so a device woken for another event can still read
     * one. Only the ones the desktop marked push-worthy are shown.
     */
    val shouldPost: Boolean get() = !isFollowups || data["push"] == "true"

    /** Tapping the notification opens the Inbox tab rather than the app's last screen. */
    val opensInbox: Boolean get() = isFollowups

    /** A follow-up proposal changes the inbox's unread count, so the launcher badge follows it. */
    val changesFollowupBadge: Boolean get() = isFollowups

    /**
     * One-tap Queue, offered only when the run proposed exactly one important
     * item, so the tap cannot be ambiguous. The desktop sends followup_id only
     * then. It always queues on the default account.
     */
    private val followupAction: PushAction? get() =
        if (!isFollowups) null
        else data["followup_id"]?.takeIf { it.isNotBlank() }?.let { PushAction("queue", it, "Queue", "followup") }

    /** The one action button this delivery offers beside opening the app. */
    val notificationAction: PushAction? get() = if (isFollowups) followupAction else firesaleAction

    val displayTitle: String get() =
        if (data["test"] == "true" && !title.startsWith("Test", ignoreCase = true)) "Test: $title" else title

    val firesaleAction: PushAction? get() = when {
        eventType == "firesale.started" && data["trigger"] == "manual" ->
            data["account"]?.takeIf { it.isNotBlank() }?.let { PushAction("stop", it, "Stop firesale", "manual") }
        !data["manual_account"].isNullOrBlank() ->
            PushAction("start", data.getValue("manual_account"), "Start firesale", "manual", data["manual_for"] ?: "15m")
        eventType == "reset.announced" && data["kind"] in listOf("PROMISED", "SCHEDULED") && data["retracted"] != "true" ->
            data["key"]?.takeIf { it.isNotBlank() }?.let { PushAction("start", it, "Start firesale") }
        eventType == "firesale.started" ->
            data["announcement_key"]?.takeIf { it.isNotBlank() }?.let { PushAction("stop", it, "Stop firesale") }
        else -> null
    }

    val actionLabels: List<String> get() = listOfNotNull(notificationAction?.label, if (opensInbox) OPEN_INBOX else "Open")

    companion object {
        const val FOLLOWUP_PROPOSED = "followup.proposed"
        const val OPEN_INBOX = "Open inbox"
    }
}

/** What the launcher badge shows for the inbox's unread count. */
sealed interface FollowupBadge {
    data object Clear : FollowupBadge
    data class Show(val count: Int, val text: String) : FollowupBadge
}

/**
 * The badge rides on a silent notification, so it is only posted while a
 * high or critical item is unread; low and medium items wait in the app
 * without adding a badge notification. Explicitly enabled delivery notifications
 * have a separate lifetime and are not cleared by this badge policy.
 */
fun followupBadge(unread: Int, unreadHigh: Int): FollowupBadge = when {
    unread <= 0 || unreadHigh <= 0 -> FollowupBadge.Clear
    unread == 1 -> FollowupBadge.Show(1, "1 follow-up to decide")
    else -> FollowupBadge.Show(unread, "$unread follow-ups to decide")
}

/** Updates only the badge entry; delivery notifications belong to the user until dismissed. */
fun updateFollowupBadgeNotification(
    unread: Int,
    unreadHigh: Int,
    cancel: (String, Int) -> Unit,
    show: (String, Int, FollowupBadge.Show) -> Unit,
) {
    val tag = "followups:badge"
    when (val badge = followupBadge(unread, unreadHigh)) {
        FollowupBadge.Clear -> cancel(tag, 0)
        is FollowupBadge.Show -> show(tag, 0, badge)
    }
}

/** The deep link a follow-ups notification opens: the Inbox tab. */
const val INBOX_DEEP_LINK = "redline://inbox"

fun isInboxDeepLink(uri: String?): Boolean = uri?.trimEnd('/') == INBOX_DEEP_LINK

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
