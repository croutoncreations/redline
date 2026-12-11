package com.croutoncreations.redline

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** What a finished run found, written for the person reading the inbox. */
@Serializable
data class FollowupFinding(
    val summary: String = "",
    val evidence: List<String> = emptyList(),
    val impact: String = "",
)

/**
 * One proposed follow-up job, as the desktop's /v1/followups returns it.
 *
 * [prompt] is what the job will run with: the edited draft if there is one,
 * otherwise [proposedPrompt].
 */
@Serializable
data class Followup(
    val id: String,
    @SerialName("run_id") val runId: String = "",
    @SerialName("task_id") val taskId: String = "",
    @SerialName("task_name") val taskName: String = "",
    val title: String = "",
    val finding: FollowupFinding = FollowupFinding(),
    val severity: String = "medium",
    val kind: String = "",
    val size: String = "",
    val repository: String = "",
    @SerialName("proposed_prompt") val proposedPrompt: String = "",
    val prompt: String = "",
    val edited: Boolean = false,
    @SerialName("report_url") val reportUrl: String = "",
    val state: String = "proposed",
    val read: Boolean = false,
    @SerialName("seen_count") val seenCount: Int = 0,
    @SerialName("snoozed_until") val snoozedUntil: String? = null,
    @SerialName("expires_at") val expiresAt: String? = null,
    @SerialName("queued_profile_id") val queuedProfileId: String = "",
    @SerialName("dismissed_reason") val dismissedReason: String = "",
    @SerialName("created_at") val createdAt: String = "",
) {
    /** Proposed or snoozed: the states the Queue, Snooze and Dismiss actions accept. */
    val isOpen: Boolean get() = state == "proposed" || state == "snoozed"
}

/** The inbox counts. The badge is [unread]. */
@Serializable
data class FollowupSummary(
    val open: Int = 0,
    val unread: Int = 0,
    @SerialName("unread_high") val unreadHigh: Int = 0,
    val snoozed: Int = 0,
    @SerialName("by_severity") val bySeverity: Map<String, Int> = emptyMap(),
)

@Serializable
data class FollowupList(
    val items: List<Followup> = emptyList(),
    val summary: FollowupSummary = FollowupSummary(),
)

/** One account a follow-up can run on, most weekly allowance left first. */
@Serializable
data class FollowupTarget(
    @SerialName("profile_id") val profileId: String,
    @SerialName("account_id") val accountId: String = "",
    @SerialName("account_label") val accountLabel: String = "",
    @SerialName("harness_type") val harnessType: String = "",
    val model: String = "",
    @SerialName("weekly_remaining") val weeklyRemaining: Double = 0.0,
    val known: Boolean = false,
    val available: Boolean = false,
    val reason: String = "",
    val source: Boolean = false,
) {
    val label: String get() = accountLabel.ifBlank { accountId.ifBlank { profileId } }

    /** "94% left", or why it cannot run. */
    val detail: String get() = when {
        !available -> reason.ifBlank { "unavailable" }
        known -> "${(weeklyRemaining * 100).toInt()}% left"
        else -> "usage unknown"
    }
}

/** The account picker for one follow-up. */
@Serializable
data class FollowupTargets(
    @SerialName("default_profile_id") val defaultProfileId: String = "",
    @SerialName("default_error") val defaultError: String = "",
    @SerialName("default_target") val defaultTarget: String = "",
    val targets: List<FollowupTarget> = emptyList(),
) {
    val defaultLabel: String get() =
        targets.find { it.profileId == defaultProfileId }?.label ?: defaultProfileId

    fun labelFor(profileId: String): String =
        targets.find { it.profileId == profileId }?.label ?: profileId

    /** The account picker's first row: the desktop's default rule. */
    val defaultRowTitle: String get() = when (defaultTarget) {
        "", "any" -> "Any account with surplus"
        "source" -> "Same account as the source run"
        else -> "Default account"
    }

    /** Flexible routing is decided at dispatch, not pinned to this preview. */
    val defaultRowDetail: String get() = when {
        defaultProfileId.isNotBlank() && defaultTarget in listOf("", "any") -> "Chooses an eligible compatible account at dispatch"
        defaultProfileId.isNotBlank() -> defaultLabel
        else -> defaultError.ifBlank { "no account can run it now" }
    }
}

/** Names only pinned routes; a preferred profile does not identify the eventual runner. */
fun followupQueuedText(task: FollowupQueuedTask, targets: FollowupTargets?): String {
    if (task.fallbackExecutionProfileIds.isNotEmpty()) {
        val count = (listOf(task.executionProfileId) + task.fallbackExecutionProfileIds).filter { it.isNotBlank() }.distinct().size
        return "Queued · any of $count profiles"
    }
    val label = targets?.targets?.find { it.profileId == task.executionProfileId && task.executionProfileId.isNotBlank() }?.label
    return if (label.isNullOrBlank()) "Queued" else "Queued on $label"
}

/** The desktop's follow-up settings; only what the app acts on. */
@Serializable
data class FollowupSettings(
    @SerialName("require_review") val requireReview: Boolean = false,
)

@Serializable
data class FollowupQueuedTask(
    val id: String = "",
    val name: String = "",
    @SerialName("execution_profile_id") val executionProfileId: String = "",
    @SerialName("fallback_execution_profile_ids") val fallbackExecutionProfileIds: List<String> = emptyList(),
)

/** The desktop's answer to a queue. A failed immediate dispatch still leaves the job queued. */
@Serializable
data class FollowupQueueResult(
    val followup: Followup,
    val task: FollowupQueuedTask = FollowupQueuedTask(),
    @SerialName("dispatch_error") val dispatchError: String = "",
)

/** Follow-ups proposed by one run, in the desktop's order (most severe first). */
data class FollowupGroup(val runId: String, val taskName: String, val items: List<Followup>)

/**
 * Groups follow-ups by the run that proposed them.
 *
 * The desktop already orders the list most severe first, then newest; a group
 * appears where its first item does, and items keep their order within it, so
 * the most important run stays at the top.
 */
fun groupFollowupsByRun(items: List<Followup>): List<FollowupGroup> =
    items.groupBy { it.runId }.map { (runId, group) ->
        FollowupGroup(runId, group.first().taskName.ifBlank { runId }, group)
    }

/**
 * The inbox's three lists, matching the mobile web tabs. Open is proposed
 * only: the desktop's "open" also includes snoozed items, which have their
 * own list here so they do not show twice.
 */
enum class InboxFilter(val label: String, val states: String) {
    OPEN("Open", "proposed"),
    SNOOZED("Snoozed", "snoozed"),
    DONE("Done", "queued,dismissed,expired"),
}

/** The snooze choices the desktop accepts. */
val followupSnoozeChoices = listOf("1d" to "1 day", "3d" to "3 days", "7d" to "1 week")
