package com.croutoncreations.redline

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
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
 * Where run and task data comes from.
 *
 * An interface rather than the binding directly, so the view model is testable
 * on the JVM: the gomobile library needs a device to load its native code.
 */
interface RunsSource {
    fun fetchRunsJson(): String
    fun fetchTasksJson(): String
    fun fetchRunLogs(runId: String, stream: String): String
    fun dispatchTask(taskId: String): String
    fun isUnauthorized(error: Throwable): Boolean

    /** A run's timeline. Defaults keep tests that ignore it terse. */
    fun fetchRunEvents(runId: String): String = """{"events":[]}"""

    /** Enables or disables a task. */
    fun controlTask(taskId: String, control: String) = Unit

    /** Clears every unread run marker. */
    fun markAllRunsRead() = Unit

    /**
     * Reports whether the relay declined for lack of a current subscription.
     *
     * Default false so existing sources and tests are unaffected; only the
     * core-backed source can actually tell (matches [UsageSource]).
     */
    fun isEntitlementRefused(error: Throwable): Boolean = false

    /**
     * Reports whether the relay refused because no entitled host (this
     * desktop) is currently attached to the session.
     *
     * Default false, matching [isEntitlementRefused].
     */
    fun isHostOffline(error: Throwable): Boolean = false

    /**
     * Reports whether the relay refused because the session was already at
     * its signed client cap.
     *
     * Default false, matching [isEntitlementRefused].
     */
    fun isTooManyPhones(error: Throwable): Boolean = false
}

data class RunsUiState(
    val loading: Boolean = false,
    val runs: RunListView? = null,
    val tasks: TaskListView? = null,
    val logs: String? = null,
    val logsLoading: Boolean = false,
    /** Which log stream is on screen: the service offers stdout and stderr. */
    val logStream: String = "stdout",
    val events: RunEventsView? = null,
    val dispatching: Boolean = false,
    val lastDispatch: DispatchView? = null,
    val failure: UsageUiState.Failure? = null,
) {
    val hasData: Boolean get() = runs != null

    /**
     * Records a failure and stops every spinner, so a failed dispatch or log
     * fetch cannot leave the screen looking busy forever.
     *
     * Reuses the usage screen's failure vocabulary because the distinction is
     * the same one: unreachable is fixed by waking the desktop, unauthorized by
     * pairing again.
     */
    fun fail(reason: UsageUiState.Failure): RunsUiState =
        copy(loading = false, logsLoading = false, dispatching = false, failure = reason)
}

class RunsViewModel(
    private val source: RunsSource,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
) : ViewModel() {

    private val _state = MutableStateFlow(RunsUiState())
    val state: StateFlow<RunsUiState> = _state.asStateFlow()

    private var refreshJob: Job? = null
    private var logsJob: Job? = null
    private var dispatchJob: Job? = null

    /**
     * Reloads runs and tasks.
     *
     * Runs on every resume, so a new refresh supersedes the one in flight
     * rather than racing it.
     */
    fun refresh() = refresh(keepDispatchResult = false)

    /**
     * @param keepDispatchResult retains the dispatch banner across the reload.
     *   A dispatch triggers its own refresh so the new run appears immediately,
     *   and that refresh must not wipe the message explaining what just
     *   happened. A refresh the user asked for does clear it, because by then
     *   they have seen it.
     */
    private fun refresh(keepDispatchResult: Boolean) {
        refreshJob?.cancel()
        refreshJob = viewModelScope.launch {
            _state.update {
                it.copy(
                    loading = true,
                    lastDispatch = if (keepDispatchResult) it.lastDispatch else null,
                )
            }

            // Bounded per call: each pays its own direct attempt before any
            // relay fallback, so one shared budget could cut off a slow but
            // working second call.
            val result = runCatching {
                val runs = boundedLoad(ioDispatcher) {
                    redlineJson.decodeFromString(RunListView.serializer(), source.fetchRunsJson())
                }
                val tasks = boundedLoad(ioDispatcher) {
                    redlineJson.decodeFromString(TaskListView.serializer(), source.fetchTasksJson())
                }
                runs to tasks
            }
            coroutineContext.ensureActive()

            result.fold(
                onSuccess = { (runs, tasks) ->
                    // Copied rather than rebuilt. A fresh instance would reset
                    // every field this path does not name, including the open
                    // run's logs, timeline, and selected stream -- and refresh
                    // runs on resume, which is exactly when someone is reading
                    // them. A good load also clears any earlier failure.
                    _state.update {
                        it.copy(
                            loading = false,
                            runs = runs,
                            tasks = tasks,
                            failure = null,
                            lastDispatch = if (keepDispatchResult) it.lastDispatch else null,
                        )
                    }
                },
                onFailure = { error -> applyFailure(error) },
            )
        }
    }

    /**
     * Loads one log stream for a run, plus its timeline.
     *
     * Opening one run and then another supersedes the first request, so a slow
     * response cannot arrive after the user has moved on and show the wrong
     * run's output.
     */
    fun loadLogs(runId: String, stream: String = "stdout") {
        logsJob?.cancel()
        logsJob = viewModelScope.launch {
            _state.update {
                it.copy(logsLoading = true, logs = null, logStream = stream, events = null)
            }
            // Bounded per call, like the list: two core calls must not share
            // one budget.
            val result = runCatching {
                val logs = boundedLoad(ioDispatcher) { source.fetchRunLogs(runId, stream) }
                // The timeline is a nicety beside the logs, so a failure -- or
                // a timeout -- loading it must not cost the logs themselves.
                val events = runCatching {
                    boundedLoad(ioDispatcher) {
                        redlineJson.decodeFromString(
                            RunEventsView.serializer(),
                            source.fetchRunEvents(runId),
                        )
                    }
                }.onFailure { if (it is CancellationException) throw it }.getOrNull()
                logs to events
            }
            coroutineContext.ensureActive()
            result.fold(
                onSuccess = { (text, events) ->
                    // Reaching the service proves it is reachable, so an
                    // earlier failure must not keep claiming otherwise.
                    _state.update {
                        it.copy(
                            logsLoading = false,
                            logs = text,
                            events = events,
                            failure = null,
                        )
                    }
                },
                onFailure = { error -> applyFailure(error) },
            )
        }
    }

    /** Enables or disables a task, then reloads so the list reflects it. */
    fun controlTask(taskId: String, control: String) {
        viewModelScope.launch {
            val result = runCatching {
                boundedLoad(ioDispatcher) { source.controlTask(taskId, control) }
            }
            coroutineContext.ensureActive()
            result.fold(
                onSuccess = { refresh(keepDispatchResult = false) },
                onFailure = { error -> applyFailure(error) },
            )
        }
    }

    /**
     * Clears every unread run marker.
     *
     * Marking read is what makes the badge meaningful: a count that only the
     * web dashboard can reset would be permanently wrong on the phone.
     */
    fun markAllRead() {
        viewModelScope.launch {
            val result = runCatching {
                boundedLoad(ioDispatcher) { source.markAllRunsRead() }
            }
            coroutineContext.ensureActive()
            result.fold(
                onSuccess = { refresh(keepDispatchResult = false) },
                onFailure = { error -> applyFailure(error) },
            )
        }
    }

    fun clearLogs() {
        _state.update { it.copy(logs = null, logsLoading = false, events = null) }
    }

    /**
     * Asks the service to run a task now.
     *
     * The result is kept rather than assumed: the scheduler can decline, and
     * saying "started" when nothing did would be a lie the user acts on.
     *
     * A second dispatch supersedes the first so two rapid taps cannot leave the
     * banner reporting the earlier of two answers.
     */
    fun dispatch(taskId: String) {
        dispatchJob?.cancel()
        dispatchJob = viewModelScope.launch {
            _state.update { it.copy(dispatching = true, lastDispatch = null) }
            val result = runCatching {
                boundedLoad(ioDispatcher) {
                    redlineJson.decodeFromString(
                        DispatchView.serializer(),
                        source.dispatchTask(taskId),
                    )
                }
            }
            coroutineContext.ensureActive()
            result.fold(
                onSuccess = { view ->
                    _state.update {
                        it.copy(dispatching = false, lastDispatch = view, failure = null)
                    }
                    // A started run should appear in the list without the user
                    // having to pull to refresh, but the banner explaining the
                    // outcome has to survive that reload.
                    if (view.started || !_state.value.hasData) refresh(keepDispatchResult = true)
                },
                onFailure = { error -> applyFailure(error) },
            )
        }
    }

    fun clearDispatchResult() {
        _state.update { it.copy(lastDispatch = null) }
    }

    private fun applyFailure(error: Throwable) {
        // Cancellation is control flow, not a transport failure.
        if (error is CancellationException) throw error
        val failure = when {
            source.isUnauthorized(error) -> UsageUiState.Failure.UNAUTHORIZED
            source.isEntitlementRefused(error) -> UsageUiState.Failure.ENTITLEMENT_REFUSED
            source.isHostOffline(error) -> UsageUiState.Failure.HOST_OFFLINE
            source.isTooManyPhones(error) -> UsageUiState.Failure.TOO_MANY_PHONES
            else -> UsageUiState.Failure.UNREACHABLE
        }
        _state.update { it.fail(failure) }
    }
}
