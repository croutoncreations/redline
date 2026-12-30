package com.croutoncreations.redline

import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import core.Core
import kotlin.coroutines.coroutineContext
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/**
 * What the Efficiency tab shows.
 *
 * [report] survives a failed refresh on purpose, as on the usage screen:
 * the last numbers with an error line beat an empty screen.
 */
data class EfficiencyUiState(
    val range: EfficiencyRange = EfficiencyRange.LAST,
    /** Early resets count as lost by default: that allowance was paid for. */
    val includeEarly: Boolean = true,
    val loading: Boolean = false,
    val report: EfficiencyReport? = null,
    val error: String? = null,
    /** The desktop predates the efficiency endpoint (404). */
    val notSupported: Boolean = false,
    /** The account whose detail is open, by provider_account_id; null shows the list. */
    val selectedAccount: String? = null,
    /**
     * The all-time report, fetched while an account is open on a shorter
     * range: the last window's timeline and every range's "vs. all time".
     */
    val allTime: EfficiencyReport? = null,
    val allTimeLoading: Boolean = false,
) {
    /** A load over data already on screen, shown as a pull spinner rather than a blank. */
    val refreshing: Boolean get() = loading && report != null

    /** The range the report on screen was built for, which lags [range] while loading. */
    val reportRange: EfficiencyRange
        get() = EfficiencyRange.entries.firstOrNull { it.wire == report?.range } ?: range
}

/** Fetches the efficiency report; an interface so the view model runs on the JVM. */
interface EfficiencySource {
    /** Returns the raw JSON of GET /v1/metrics/efficiency, or throws. */
    fun fetch(range: String, excludeEarly: Boolean): String

    /** Reports whether [error] was a 404 from a desktop without the endpoint. */
    fun isNotFound(error: Throwable): Boolean
}

class CoreEfficiencySource(private val holder: CoreClientHolder) : EfficiencySource {
    override fun fetch(range: String, excludeEarly: Boolean): String =
        holder.client().fetchEfficiency(range, excludeEarly)

    override fun isNotFound(error: Throwable): Boolean = error is Exception && Core.isNotFound(error)
}

class EfficiencyViewModel(
    private val source: EfficiencySource,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
    /** Keeps the open account, range and early choice across rotation and process death. */
    private val saved: SavedStateHandle = SavedStateHandle(),
) : ViewModel() {

    private val mutableState = MutableStateFlow(
        EfficiencyUiState(
            range = EfficiencyRange.entries.firstOrNull { it.wire == saved.get<String>(KEY_RANGE) } ?: EfficiencyRange.LAST,
            includeEarly = saved.get<Boolean>(KEY_EARLY) ?: true,
            selectedAccount = saved.get<String>(KEY_ACCOUNT),
        ),
    )
    val state: StateFlow<EfficiencyUiState> = mutableState.asStateFlow()

    /**
     * The in-flight load, so a newer one supersedes it.
     *
     * Range taps and resumes overlap routinely; without this a slow answer
     * for the previous range could land after, and over, the current one.
     */
    private var job: Job? = null
    private var allTimeJob: Job? = null

    fun selectRange(range: EfficiencyRange) {
        if (range == state.value.range && (state.value.report != null || state.value.loading)) return
        saved[KEY_RANGE] = range.wire
        mutableState.update { it.copy(range = range) }
        refresh()
    }

    fun setIncludeEarly(include: Boolean) {
        if (include == state.value.includeEarly && (state.value.report != null || state.value.loading)) return
        saved[KEY_EARLY] = include
        // The comparison must leave out early windows exactly when the range does.
        allTimeJob?.cancel()
        mutableState.update { it.copy(includeEarly = include, allTime = null, allTimeLoading = false) }
        refresh()
    }

    /** Opens [id]'s detail; the range and early choice stay as they are. */
    fun openAccount(id: String) {
        saved[KEY_ACCOUNT] = id
        mutableState.update { it.copy(selectedAccount = id) }
        if (state.value.allTime == null && !state.value.allTimeLoading) loadAllTime()
    }

    /** Back to the list of accounts. */
    fun closeAccount() {
        saved.remove<String>(KEY_ACCOUNT)
        mutableState.update { it.copy(selectedAccount = null) }
    }

    /**
     * Fetches the all-time report behind the open account's comparison. A
     * failure only costs the comparison, so it never replaces the screen's error.
     */
    private fun loadAllTime() {
        if (state.value.selectedAccount == null || state.value.range == EfficiencyRange.ALL) return
        allTimeJob?.cancel()
        val excludeEarly = !state.value.includeEarly
        mutableState.update { it.copy(allTimeLoading = true) }
        allTimeJob = viewModelScope.launch {
            val result = runCatching {
                boundedLoad(ioDispatcher) { parseEfficiencyReport(source.fetch(EfficiencyRange.ALL.wire, excludeEarly)) }
            }
            coroutineContext.ensureActive()
            result.exceptionOrNull()?.let { if (it is CancellationException) throw it }
            mutableState.update { it.copy(allTimeLoading = false, allTime = result.getOrNull() ?: it.allTime) }
        }
    }

    fun refresh() {
        job?.cancel()
        val range = state.value.range
        val excludeEarly = !state.value.includeEarly
        mutableState.update { it.copy(loading = true) }
        job = viewModelScope.launch {
            val result = runCatching {
                boundedLoad(ioDispatcher) { parseEfficiencyReport(source.fetch(range.wire, excludeEarly)) }
            }
            // A superseded load leaves the state to its replacement.
            coroutineContext.ensureActive()
            result.fold(
                onSuccess = { report ->
                    mutableState.update {
                        it.copy(loading = false, report = report, error = null, notSupported = false)
                    }
                    // Keep an open account's comparison as fresh as its range.
                    loadAllTime()
                },
                onFailure = { error ->
                    if (error is CancellationException) throw error
                    if (source.isNotFound(error)) {
                        mutableState.update { it.copy(loading = false, notSupported = true, error = null) }
                    } else {
                        mutableState.update {
                            it.copy(loading = false, notSupported = false, error = error.message ?: "Couldn't reach your computer")
                        }
                    }
                },
            )
        }
    }

    private companion object {
        const val KEY_ACCOUNT = "efficiency.account"
        const val KEY_RANGE = "efficiency.range"
        const val KEY_EARLY = "efficiency.early"
    }
}
