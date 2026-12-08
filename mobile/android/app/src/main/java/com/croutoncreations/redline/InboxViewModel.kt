package com.croutoncreations.redline

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import kotlin.coroutines.coroutineContext
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** Where follow-ups come from. Every call returns the desktop's JSON. */
interface InboxSource {
    fun listFollowupsJson(states: String): String
    fun followupSummaryJson(): String
    fun markAllFollowupsReadJson(): String
    fun markFollowupReadJson(id: String): String
    fun followupTargetsJson(id: String): String
    fun followupSettingsJson(): String

    /** [reviewed] says the owner saw the prompt on the review screen. */
    fun queueFollowupJson(id: String, profileId: String, prompt: String, note: String, reviewed: Boolean): String
    fun dismissFollowupJson(id: String): String
    fun snoozeFollowupJson(id: String, duration: String): String
    fun saveFollowupPromptJson(id: String, prompt: String): String
    fun resetFollowupPromptJson(id: String): String
    fun undoFollowupJson(id: String): String
    fun restoreFollowupJson(id: String): String
    fun isUnauthorized(error: Throwable): Boolean

    /** The desktop's own reason for refusing an action, when it gave one. */
    fun errorMessage(error: Throwable): String = error.message ?: "Couldn't reach your Mac"

    fun isEntitlementRefused(error: Throwable): Boolean = false
    fun isHostOffline(error: Throwable): Boolean = false
    fun isTooManyPhones(error: Throwable): Boolean = false
}

/**
 * A snackbar line. [undoId] offers Undo: un-queueing a job that has not
 * started, or, with [undoRestores], restoring a dismissed follow-up.
 */
data class InboxMessage(val text: String, val undoId: String? = null, val undoRestores: Boolean = false)

enum class ReviewTab { FINDING, PROMPT }

/**
 * The review screen for one follow-up; [draft] is the prompt being edited.
 * [autosaved] records that a pause in typing already saved the draft, so
 * closing still says "Draft saved".
 */
data class InboxReview(
    val id: String,
    val tab: ReviewTab = ReviewTab.FINDING,
    val draft: String,
    val note: String = "",
    val profileId: String = "",
    val autosaved: Boolean = false,
)

data class InboxUiState(
    val loading: Boolean = false,
    val filter: InboxFilter = InboxFilter.OPEN,
    val list: FollowupList? = null,
    val summary: FollowupSummary = FollowupSummary(),
    val failure: UsageUiState.Failure? = null,
    val working: Set<String> = emptySet(),
    val message: InboxMessage? = null,
    val targets: Map<String, FollowupTargets> = emptyMap(),
    val sheetFor: String? = null,
    val review: InboxReview? = null,
    /** The desktop's "Require review before queueing": cards offer Review, not Queue. */
    val requireReview: Boolean = false,
    val summaryLoaded: Boolean = false,
) {
    val groups: List<FollowupGroup> get() = groupFollowupsByRun(list?.items.orEmpty())

    /** The bottom-bar badge: open follow-ups nobody has acted on or marked read. */
    val badge: Int get() = summary.unread

    /** The unread count once the desktop has answered; null before, so the launcher badge is left alone. */
    val knownUnread: Int? get() = if (summaryLoaded) summary.unread else null
    val knownUnreadHigh: Int get() = summary.unreadHigh

    /** An account's label from any loaded account list; the profile id only when none knows it. */
    fun accountLabel(profileId: String): String =
        targets.values.firstNotNullOfOrNull { list -> list.targets.find { it.profileId == profileId }?.label } ?: profileId

    /** "2 of 5": where the reviewed follow-up sits in the list on screen. */
    val reviewPosition: Pair<Int, Int>? get() {
        val items = list?.items ?: return null
        val index = items.indexOfFirst { it.id == review?.id }
        return if (index < 0) null else (index + 1) to items.size
    }

    val reviewItem: Followup? get() = review?.let { open -> list?.items?.find { it.id == open.id } }

    /** Shows "Edited" once the draft differs from what the run proposed. */
    val reviewEdited: Boolean get() {
        val item = reviewItem ?: return false
        return review!!.draft != item.proposedPrompt
    }
}

/** How long typing must pause before the review saves the draft, as on mobile web. */
internal const val AUTOSAVE_DELAY_MILLIS = 600L

class InboxViewModel(
    private val source: InboxSource,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
) : ViewModel() {

    private val _state = MutableStateFlow(InboxUiState())
    val state: StateFlow<InboxUiState> = _state.asStateFlow()

    private var loadJob: Job? = null
    private var autosaveJob: Job? = null

    /** Profiles whose account label was looked up for the Done list, so a missing one is not asked for again. */
    private val labelLookups = mutableSetOf<String>()

    fun refresh() {
        val filter = _state.value.filter
        loadSettings()
        loadJob?.cancel()
        loadJob = viewModelScope.launch {
            _state.update { it.copy(loading = true) }
            val result = runCatching {
                boundedLoad(ioDispatcher) {
                    redlineJson.decodeFromString(FollowupList.serializer(), source.listFollowupsJson(filter.states))
                }
            }
            coroutineContext.ensureActive()
            result.fold(
                onSuccess = { list ->
                    _state.update {
                        it.copy(loading = false, list = list, summary = list.summary, summaryLoaded = true, failure = null)
                    }
                    loadQueuedLabels(list.items)
                },
                onFailure = { error -> applyFailure(error) },
            )
        }
    }

    /**
     * Reloads only the counts, so the tab badge stays current while another
     * tab is on screen. A failure keeps the last badge: the visible tab
     * already reports an unreachable desktop.
     */
    fun refreshSummary() {
        viewModelScope.launch {
            val result = runCatching {
                boundedLoad(ioDispatcher) {
                    redlineJson.decodeFromString(FollowupSummary.serializer(), source.followupSummaryJson())
                }
            }
            result.exceptionOrNull()?.let { if (it is CancellationException) throw it }
            result.getOrNull()?.let { summary -> _state.update { it.copy(summary = summary, summaryLoaded = true) } }
        }
    }

    fun selectFilter(filter: InboxFilter) {
        if (filter == _state.value.filter) return
        _state.update { it.copy(filter = filter, list = null) }
        refresh()
    }

    /** Clears one item from the badge without acting on it. */
    fun markRead(id: String) {
        act(id, onSuccess = { raw ->
            val summary = redlineJson.decodeFromString(FollowupSummary.serializer(), raw)
            _state.update { state ->
                state.copy(
                    summary = summary,
                    summaryLoaded = true,
                    list = state.list?.copy(items = state.list.items.map { if (it.id == id) it.copy(read = true) else it }),
                    message = InboxMessage("Marked as read"),
                )
            }
        }) { source.markFollowupReadJson(id) }
    }

    /** Clears the badge for everything open. Nothing is queued or dismissed. */
    fun markAllRead() {
        act("all", onSuccess = { raw ->
            val summary = redlineJson.decodeFromString(FollowupSummary.serializer(), raw)
            _state.update { state ->
                state.copy(
                    summary = summary,
                    summaryLoaded = true,
                    list = state.list?.copy(items = state.list.items.map { it.copy(read = true) }),
                )
            }
            refresh()
        }) { source.markAllFollowupsReadJson() }
    }

    /**
     * One-tap Queue from a card or the account sheet, on [profileId] or the
     * desktop's default when blank. With "Require review" on, it opens the
     * review instead, keeping the chosen account.
     */
    fun queue(id: String, profileId: String = "") {
        if (_state.value.requireReview) {
            _state.update { it.copy(sheetFor = null) }
            openReview(id, profileId)
            return
        }
        send(id, profileId, prompt = "", note = "", reviewed = false)
    }

    private fun send(id: String, profileId: String, prompt: String, note: String, reviewed: Boolean) {
        act(id, onFailure = { message ->
            // "Require review" was switched on after the settings loaded: go
            // to the review rather than showing the refusal.
            if (!reviewed && message.startsWith("review required")) {
                _state.update { it.copy(requireReview = true, sheetFor = null) }
                openReview(id, profileId)
                true
            } else false
        }, onSuccess = { raw ->
            val result = redlineJson.decodeFromString(FollowupQueueResult.serializer(), raw)
            val profile = result.task.executionProfileId.ifBlank { profileId }
            val known = _state.value.targets.values.any { list -> list.targets.any { it.profileId == profile } }
            val text = queuedText(if (known) _state.value.accountLabel(profile) else "", result.dispatchError)
            applyItem(result.followup)
            _state.update {
                it.copy(
                    message = InboxMessage(text, undoId = id),
                    sheetFor = null,
                    review = if (it.review?.id == id) null else it.review,
                )
            }
            // A one-tap queue has no account list yet; name the account once it arrives.
            if (!known && profile.isNotBlank()) {
                loadTargets(id, quiet = true) { targets ->
                    val label = targets.targets.find { it.profileId == profile }?.label ?: return@loadTargets
                    _state.update { state ->
                        if (state.message?.undoId == id && state.message.text == text) {
                            state.copy(message = InboxMessage(queuedText(label, result.dispatchError), undoId = id))
                        } else state
                    }
                }
            }
            refresh()
        }) { source.queueFollowupJson(id, profileId, prompt, note, reviewed) }
    }

    private fun queuedText(label: String, dispatchError: String): String =
        (if (label.isBlank()) "Queued" else "Queued on $label") + if (dispatchError.isNotBlank()) " · couldn't start now" else ""

    fun undo(id: String) {
        val restores = _state.value.message?.let { it.undoId == id && it.undoRestores } ?: false
        _state.update { it.copy(message = null) }
        if (restores) return restore(id)
        act(id, onSuccess = { raw ->
            applyItem(redlineJson.decodeFromString(Followup.serializer(), raw))
            _state.update { it.copy(message = InboxMessage("Back in the inbox")) }
            refresh()
        }) { source.undoFollowupJson(id) }
    }

    /** Brings a dismissed or expired follow-up back to the open inbox. */
    fun restore(id: String) {
        act(id, onSuccess = { raw ->
            applyItem(redlineJson.decodeFromString(Followup.serializer(), raw))
            _state.update { it.copy(message = InboxMessage("Back in the inbox")) }
            refresh()
        }) { source.restoreFollowupJson(id) }
    }

    fun dismiss(id: String) {
        act(id, onSuccess = { raw ->
            applyItem(redlineJson.decodeFromString(Followup.serializer(), raw))
            _state.update {
                it.copy(message = InboxMessage("Dismissed", undoId = id, undoRestores = true), review = if (it.review?.id == id) null else it.review)
            }
            refresh()
        }) { source.dismissFollowupJson(id) }
    }

    fun snooze(id: String, duration: String) {
        val label = followupSnoozeChoices.find { it.first == duration }?.second ?: duration
        act(id, onSuccess = { raw ->
            applyItem(redlineJson.decodeFromString(Followup.serializer(), raw))
            _state.update {
                it.copy(message = InboxMessage("Snoozed for $label"), review = if (it.review?.id == id) null else it.review)
            }
            refresh()
        }) { source.snoozeFollowupJson(id, duration) }
    }

    /** Opens the account picker and loads the accounts this follow-up can run on. */
    fun openAccounts(id: String) {
        _state.update { it.copy(sheetFor = id) }
        loadTargets(id)
    }

    fun closeAccounts() = _state.update { it.copy(sheetFor = null) }

    fun dismissMessage() = _state.update { it.copy(message = null) }

    fun openReview(id: String, profileId: String = "") {
        val item = _state.value.list?.items?.find { it.id == id } ?: return
        _state.update {
            it.copy(review = InboxReview(id = id, draft = item.prompt.ifBlank { item.proposedPrompt }, profileId = profileId))
        }
        loadTargets(id)
    }

    /**
     * Leaves the review. A draft that differs from the saved prompt is saved
     * first (or reset, when it is back to the proposal), so Back never loses
     * an edit.
     */
    fun closeReview() {
        val review = _state.value.review ?: return
        val item = _state.value.reviewItem
        autosaveJob?.cancel()
        _state.update { it.copy(review = null) }
        val call = item?.let { draftCall(it, review.draft) }
        when {
            call != null -> act(review.id, onFailure = { reason ->
                // Offline or refused: reopen the review with the edit intact
                // rather than dropping it.
                _state.update {
                    it.copy(review = it.review ?: review, message = InboxMessage("Couldn't save draft: $reason"))
                }
                true
            }, onSuccess = { raw ->
                applyItem(redlineJson.decodeFromString(Followup.serializer(), raw))
                _state.update { it.copy(message = InboxMessage("Draft saved")) }
            }, call = call)
            review.autosaved -> _state.update { it.copy(message = InboxMessage("Draft saved")) }
        }
    }

    fun selectReviewTab(tab: ReviewTab) = updateReview { it.copy(tab = tab) }

    /** Edits the draft and saves it once typing pauses for [AUTOSAVE_DELAY_MILLIS]. */
    fun editPrompt(text: String) {
        updateReview { it.copy(draft = text) }
        val id = _state.value.review?.id ?: return
        autosaveJob?.cancel()
        autosaveJob = viewModelScope.launch {
            delay(AUTOSAVE_DELAY_MILLIS)
            val review = _state.value.review?.takeIf { it.id == id } ?: return@launch
            val item = _state.value.reviewItem ?: return@launch
            val call = draftCall(item, review.draft) ?: return@launch
            // Quiet: a failed background save is retried when the review closes.
            val saved = runCatching { boundedLoad(ioDispatcher) { call() } }
            saved.exceptionOrNull()?.let { if (it is CancellationException) throw it }
            saved.getOrNull()?.let { raw ->
                applyItem(redlineJson.decodeFromString(Followup.serializer(), raw))
                updateReview { if (it.id == id) it.copy(autosaved = true) else it }
            }
        }
    }

    fun editNote(text: String) = updateReview { it.copy(note = text) }
    fun chooseReviewAccount(profileId: String) = updateReview { it.copy(profileId = profileId) }

    /** Saves the edited prompt as the follow-up's draft, without queueing. */
    fun savePrompt() {
        val review = _state.value.review ?: return
        autosaveJob?.cancel()
        act(review.id, onSuccess = { raw ->
            applyItem(redlineJson.decodeFromString(Followup.serializer(), raw))
            _state.update { it.copy(message = InboxMessage("Draft saved")) }
        }) { source.saveFollowupPromptJson(review.id, review.draft) }
    }

    /** Drops the edit and goes back to the prompt the run proposed. */
    fun resetPrompt() {
        val review = _state.value.review ?: return
        autosaveJob?.cancel()
        act(review.id, onSuccess = { raw ->
            val item = redlineJson.decodeFromString(Followup.serializer(), raw)
            applyItem(item)
            updateReview { it.copy(draft = item.prompt.ifBlank { item.proposedPrompt }) }
        }) { source.resetFollowupPromptJson(review.id) }
    }

    /** Queues from the review screen with the prompt, note and account as shown. */
    fun queueReviewed() {
        val review = _state.value.review ?: return
        val item = _state.value.reviewItem ?: return
        autosaveJob?.cancel()
        val prompt = if (review.draft != item.prompt) review.draft else ""
        send(review.id, review.profileId, prompt, review.note.trim(), reviewed = true)
    }

    /** The desktop call that stores [draft] for [item], or null when it is already stored. */
    private fun draftCall(item: Followup, draft: String): (() -> String)? = when {
        !item.isOpen || draft == item.prompt -> null
        draft == item.proposedPrompt -> { { source.resetFollowupPromptJson(item.id) } }
        else -> { { source.saveFollowupPromptJson(item.id, draft) } }
    }

    /** "Require review" is read with each refresh; an older desktop without settings keeps one-tap Queue. */
    private fun loadSettings() {
        viewModelScope.launch {
            val result = runCatching {
                boundedLoad(ioDispatcher) {
                    redlineJson.decodeFromString(FollowupSettings.serializer(), source.followupSettingsJson())
                }
            }
            result.exceptionOrNull()?.let { if (it is CancellationException) throw it }
            result.getOrNull()?.let { settings -> _state.update { it.copy(requireReview = settings.requireReview) } }
        }
    }

    /** Done cards name the account each item was queued on; one account list covers them all. */
    private fun loadQueuedLabels(items: List<Followup>) {
        val known = _state.value.targets.values.flatMap { list -> list.targets.map { it.profileId } }.toSet()
        val missing = items.filter { it.queuedProfileId.isNotBlank() && it.queuedProfileId !in known && it.queuedProfileId !in labelLookups }
        val first = missing.firstOrNull() ?: return
        labelLookups += missing.map { it.queuedProfileId }
        loadTargets(first.id, quiet = true)
    }

    private fun updateReview(change: (InboxReview) -> InboxReview) =
        _state.update { state -> state.review?.let { state.copy(review = change(it)) } ?: state }

    private fun loadTargets(id: String, quiet: Boolean = false, then: (FollowupTargets) -> Unit = {}) {
        viewModelScope.launch {
            val result = runCatching {
                boundedLoad(ioDispatcher) {
                    redlineJson.decodeFromString(FollowupTargets.serializer(), source.followupTargetsJson(id))
                }
            }
            result.exceptionOrNull()?.let { error ->
                if (error is CancellationException) throw error
                if (!quiet) _state.update { it.copy(message = InboxMessage(source.errorMessage(error))) }
            }
            result.getOrNull()?.let { targets ->
                _state.update { it.copy(targets = it.targets + (id to targets)) }
                then(targets)
            }
        }
    }

    /**
     * Shows the follow-up's new state at once rather than after the reload:
     * an item that has left the current list (queued, snoozed, dismissed)
     * disappears, anything else is replaced in place.
     */
    private fun applyItem(item: Followup) {
        val states = _state.value.filter.states.split(",")
        _state.update { state ->
            val list = state.list ?: return@update state
            val items = if (item.state in states) {
                list.items.map { if (it.id == item.id) item else it }
            } else {
                list.items.filterNot { it.id == item.id }
            }
            state.copy(list = list.copy(items = items))
        }
    }

    /**
     * Runs one action on [key]. A refused action is a snackbar, not a
     * full-screen failure: the list on screen is still right.
     */
    private fun act(
        key: String,
        onFailure: (String) -> Boolean = { false },
        onSuccess: (String) -> Unit,
        call: () -> String,
    ) {
        if (key in _state.value.working) return
        _state.update { it.copy(working = it.working + key) }
        viewModelScope.launch {
            val result = runCatching { boundedLoad(ioDispatcher) { call() } }
            coroutineContext.ensureActive()
            _state.update { it.copy(working = it.working - key) }
            result.fold(
                onSuccess = { raw -> onSuccess(raw) },
                onFailure = { error ->
                    if (error is CancellationException) throw error
                    val message = source.errorMessage(error)
                    if (!onFailure(message)) _state.update { it.copy(message = InboxMessage(message)) }
                },
            )
        }
    }

    private fun applyFailure(error: Throwable) {
        if (error is CancellationException) throw error
        val failure = when {
            source.isUnauthorized(error) -> UsageUiState.Failure.UNAUTHORIZED
            source.isEntitlementRefused(error) -> UsageUiState.Failure.ENTITLEMENT_REFUSED
            source.isHostOffline(error) -> UsageUiState.Failure.HOST_OFFLINE
            source.isTooManyPhones(error) -> UsageUiState.Failure.TOO_MANY_PHONES
            else -> UsageUiState.Failure.UNREACHABLE
        }
        // The last list survives a failed refresh, as on the other tabs.
        _state.update { it.copy(loading = false, failure = failure) }
    }
}
