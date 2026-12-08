package com.croutoncreations.redline

import core.Core

/** [InboxSource] backed by the gomobile-bound Go core. */
class CoreInboxSource(private val client: CoreClientHolder) : InboxSource {

    override fun listFollowupsJson(states: String): String = client.client().listFollowups(states)

    override fun followupSummaryJson(): String = client.client().followupSummary()

    override fun markAllFollowupsReadJson(): String = client.client().markFollowupsRead(true, "")

    override fun markFollowupReadJson(id: String): String = client.client().markFollowupRead(id)

    override fun followupTargetsJson(id: String): String = client.client().followupTargets(id)

    override fun followupSettingsJson(): String = client.client().followupSettings()

    override fun queueFollowupJson(id: String, profileId: String, prompt: String, note: String, reviewed: Boolean): String =
        client.client().queueFollowup(id, profileId, prompt, note, false, reviewed)

    override fun dismissFollowupJson(id: String): String = client.client().dismissFollowup(id, "")

    override fun snoozeFollowupJson(id: String, duration: String): String =
        client.client().snoozeFollowup(id, duration)

    override fun saveFollowupPromptJson(id: String, prompt: String): String =
        client.client().saveFollowupPrompt(id, prompt)

    override fun resetFollowupPromptJson(id: String): String = client.client().resetFollowupPrompt(id)

    override fun undoFollowupJson(id: String): String = client.client().undoFollowup(id)

    override fun restoreFollowupJson(id: String): String = client.client().restoreFollowup(id)

    override fun errorMessage(error: Throwable): String = when {
        client.isHostOffline(error) -> "Your Mac is not connected to the relay"
        error is LoadTimedOut -> "Couldn't reach your Mac"
        error is Exception -> runCatching { Core.followupErrorMessage(error) }.getOrNull()
            ?.takeIf { it.isNotBlank() } ?: "Couldn't reach your Mac"
        else -> "Couldn't reach your Mac"
    }

    override fun isUnauthorized(error: Throwable): Boolean = client.isUnauthorized(error)

    override fun isEntitlementRefused(error: Throwable): Boolean = client.isEntitlementRefused(error)

    override fun isHostOffline(error: Throwable): Boolean = client.isHostOffline(error)

    override fun isTooManyPhones(error: Throwable): Boolean = client.isTooManyPhones(error)
}
