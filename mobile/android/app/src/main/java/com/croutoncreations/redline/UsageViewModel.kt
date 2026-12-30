package com.croutoncreations.redline

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.time.Instant
import kotlin.coroutines.coroutineContext
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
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
 * What the capacity screen is currently showing.
 *
 * [lastLoaded] survives a failure on purpose: when the desktop is asleep the
 * useful thing is yesterday's numbers marked stale, not an empty screen.
 */
/** How the live connection is behaving, mirroring the core's stream states. */
/**
 * RELAYED means the screen is updating by polling because the desktop is only
 * reachable through the relay, which cannot carry a live stream. Distinct from
 * OFFLINE (nothing is arriving) and from RECONNECTING (a live connection is
 * still expected), because over a relay it never is.
 */
enum class LiveState { OFFLINE, CONNECTING, LIVE, RECONNECTING, RELAYED }

data class UsageUiState(
    val loading: Boolean = false,
    val view: UsageView? = null,
    val schedulingUnconfirmed: Boolean = false,
    val failure: Failure? = null,
    val live: LiveState = LiveState.OFFLINE,
    /**
     * How the desktop is being reached.
     *
     * Surfaced because a relayed session is slower, metered, and crosses a
     * third party; someone who expected to be on their own network deserves
     * to see that they are not.
     */
    val transport: Transport = Transport.Direct,
) {
    /**
     * Each relay refusal beyond UNREACHABLE has its own remedy, so each is its
     * own case rather than folding into one generic "relay problem":
     *
     * - ENTITLEMENT_REFUSED: the desktop may be healthy and the network fine;
     *   the subscription needs renewing (connect-time 402, or a mid-session
     *   1008 close once a Durable Object alarm fires -- both share this
     *   remedy, so both read as this one case here).
     * - HOST_OFFLINE: the phone, relay, and subscription may all be fine; the
     *   Mac just is not dialled into the relay right now (423 `no_host`).
     * - TOO_MANY_PHONES: the desktop is online and current; another phone's
     *   session needs to be closed first (409 `too_many_clients`).
     */
    enum class Failure { UPDATE_REQUIRED, UNAUTHORIZED, UNREACHABLE, ENTITLEMENT_REFUSED, HOST_OFFLINE, TOO_MANY_PHONES }

    val hasData: Boolean get() = view != null

    // Polls and live frames can finish in the opposite order from generation.
    fun newestView(incoming: UsageView): UsageView {
        val current = view ?: return incoming
        if (incoming.generatedAt.isBlank() || current.generatedAt.isBlank()) return incoming
        return try {
            if (Instant.parse(incoming.generatedAt).isBefore(Instant.parse(current.generatedAt))) current else incoming
        } catch (_: java.time.format.DateTimeParseException) {
            incoming
        }
    }

    /**
     * What the header should say, derived from everything this state knows.
     *
     * Kept here rather than in the screen so the rule is testable without
     * Compose and so no widget can consult one field and ignore the others.
     * That was the fault: the pill read [live] alone, and the stream reports
     * "relayed" the moment it finds a relay configured -- before any relayed
     * request has succeeded -- so a phone with an unusable relay showed
     * "relayed" above "Cannot reach Redline" while the relay had never carried
     * a byte. A route is only a fact once a request has travelled it, and that
     * fact lives in [transport], which is set only from a successful response.
     *
     * Precedence, most specific first:
     *  - a failure wins, because it describes the most recent attempt;
     *  - a live stream is the strongest positive claim;
     *  - a relayed route is reported only over data that arrived by it;
     *  - the stream's connecting/reconnecting states pass through;
     *  - data with no stream verdict yet is still connecting, not offline.
     */
    val connection: ConnectionStatus
        get() = when {
            failure != null && hasData -> ConnectionStatus.STALE
            failure != null -> ConnectionStatus.UNREACHABLE
            live == LiveState.LIVE -> ConnectionStatus.LIVE
            hasData && transport == Transport.Relay -> ConnectionStatus.RELAYED
            live == LiveState.RECONNECTING -> ConnectionStatus.RECONNECTING
            live == LiveState.CONNECTING -> ConnectionStatus.CONNECTING
            // RELAYED from the stream without relayed data means only that a
            // relay is configured and the direct route is down; the poll has
            // not answered yet. That is a connection in progress.
            live == LiveState.RELAYED -> ConnectionStatus.CONNECTING
            hasData -> ConnectionStatus.CONNECTING
            else -> ConnectionStatus.NONE
        }

    /**
     * Records a failure while keeping any data already on screen: when the
     * desktop goes away, the last numbers marked stale beat an empty screen.
     */
    fun fail(reason: Failure): UsageUiState = copy(loading = false, failure = reason)
}

/**
 * The one thing the header says about the connection.
 *
 * STALE is a failure over data that is still on screen: the numbers are real
 * but no longer current. UNREACHABLE is a failure with nothing to show. NONE
 * is the quiet state before the first attempt has reported.
 */
enum class ConnectionStatus { NONE, CONNECTING, LIVE, RECONNECTING, RELAYED, STALE, UNREACHABLE }

/** Maps the core's stream state strings onto [LiveState]. */
internal fun liveStateOf(raw: String): LiveState = when (raw) {
    "live" -> LiveState.LIVE
    "connecting" -> LiveState.CONNECTING
    "reconnecting" -> LiveState.RECONNECTING
    // Terminal and not a failure: polling keeps the screen current at the
    // slower relayed cadence, so the pill reports the route rather than going
    // dark or promising a reconnection that cannot happen.
    "relayed" -> LiveState.RELAYED
    // "unauthorized" and "stopped" both mean no live data is coming; the
    // failure state carries the reason, so this only says the pill is dark.
    else -> LiveState.OFFLINE
}

/**
 * Fetches usage through the shared Go core.
 *
 * [UsageSource] exists so this is testable on the JVM without the gomobile
 * binding, which needs a device or emulator to load its native library.
 */
interface UsageSource {
    /** Pauses, resumes, or refreshes a provider. Default keeps tests terse. */
    fun controlProvider(providerAccountId: String, control: String) = Unit
    fun setScheduling(enabled: Boolean) { error("Scheduling unavailable") }

    /**
     * Reports whether the relay declined for lack of a current subscription.
     *
     * Default false so existing sources and tests are unaffected; only the
     * core-backed source can actually tell.
     */
    fun isEntitlementRefused(error: Throwable): Boolean = false

    /**
     * Reports whether the relay refused because no entitled host (this
     * desktop) is currently attached to the session.
     *
     * Default false, matching [isEntitlementRefused]: only the core-backed
     * source can actually tell.
     */
    fun isHostOffline(error: Throwable): Boolean = false

    /**
     * Reports whether the relay refused because the session was already at
     * its signed client cap.
     *
     * Default false, matching [isEntitlementRefused]: only the core-backed
     * source can actually tell.
     */
    fun isTooManyPhones(error: Throwable): Boolean = false


    /**
     * Subscribes to live updates, returning a handle that stops it.
     *
     * Default is a no-op returning null, so tests that only exercise polling
     * do not have to implement streaming.
     */
    fun stream(onUsage: (String) -> Unit, onState: (String) -> Unit): AutoCloseable? = null

    /** Returns the core's usage JSON, or throws. */
    fun fetchUsageJson(): String

    /** Reports whether a throwable from [fetchUsageJson] was a rejected credential. */
    fun isAndroidUpgradeRequired(error: Throwable): Boolean = false
    fun isUnauthorized(error: Throwable): Boolean
}

class UsageViewModel(
    private val source: UsageSource,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
) : ViewModel() {

    private val _state = MutableStateFlow(UsageUiState())
    val state: StateFlow<UsageUiState> = _state.asStateFlow()

    /**
     * The in-flight refresh, so a new one supersedes it.
     *
     * refresh() runs on every ON_RESUME, so overlap is routine rather than
     * exceptional. Without this, two refreshes race on read-modify-write of the
     * state and whichever finishes last wins regardless of which fetched last,
     * so a slow stale result can overwrite a fresh one.
     */
    private var refreshJob: Job? = null
    private var subscription: AutoCloseable? = null
    private var relayedPollJob: Job? = null

    /**
     * Starts live updates, replacing any existing subscription.
     *
     * Live frames make the manual refresh redundant while connected, but
     * refresh-on-resume stays as the floor: a stream that failed to connect
     * must not leave the screen empty.
     */
    fun startLive() {
        // Idempotent: lifecycle callbacks can fire more than once for the same
        // visible screen, and tearing down a working stream to rebuild it
        // would drop frames and flicker the pill.
        if (subscription != null) return
        subscription = source.stream(
            onUsage = { raw ->
                // A malformed frame is skipped rather than fatal: one bad
                // payload is not a reason to stop rendering the ones after it.
                val view = runCatching {
                    redlineJson.decodeFromString(UsageView.serializer(), raw)
                }.getOrNull() ?: return@stream
                // A frame proves the desktop is reachable and the credential
                // good, so it clears any earlier failure.
                //
                // It also proves the route: the tunnel carries one request and
                // one response, so a stream can only exist over the tailnet.
                // Without this a relayed refresh's route lingered over direct
                // data until the next manual refresh.
                _state.update {
                    it.copy(
                        loading = false,
                        view = it.newestView(view),
                        failure = null,
                        transport = Transport.Direct,
                    )
                }
            },
            onState = { raw ->
                _state.update { it.copy(live = liveStateOf(raw)) }
                // The stream stops permanently on a rejected credential, and
                // the user needs to be told to pair again rather than left
                // watching a screen that quietly stopped updating.
                if (raw == "unauthorized") {
                    _state.update { it.fail(UsageUiState.Failure.UNAUTHORIZED) }
                }
                // "relayed" is terminal in the core: the stream cannot run over
                // a tunnel that carries one request and one response, so the
                // goroutine returns. Releasing the handle lets the next resume
                // start a fresh stream once the tailnet is back -- otherwise
                // the stale handle makes startLive() return early and the pill
                // wedges on "relayed" until the screen is recreated.
                if (raw == "relayed") {
                    subscription = null
                    startRelayedPolling()
                }
            },
        )
    }

    /**
     * Keeps the screen current when the stream cannot run.
     *
     * Over a relay the stream is terminal by design: the tunnel carries one
     * request and one response, so there is nothing to hold open. Without this
     * the screen depended entirely on a manual pull, and the first attempt
     * after the tailnet drops normally fails while the desktop reconnects --
     * so a "Cannot reach Redline" body sat under a "relayed" header until
     * someone thought to swipe.
     *
     * Slower than the direct cadence because every poll is a metered round
     * trip through a third party, and the numbers themselves only change every
     * few minutes.
     */
    private fun startRelayedPolling() = startRecoveryPolling()

    /**
     * Retries in the background until the screen is healthy again.
     *
     * One loop serves both cases that need it: a stream that cannot run over
     * the relay, and a refresh that failed outright. From the user's side they
     * are the same situation -- a screen that will not update itself unless
     * something retries.
     *
     * Stops once a refresh succeeds and the stream is live again, so a
     * recovered screen costs nothing. A relayed screen has no live stream by
     * definition, so its loop continues, which is what keeps the numbers
     * moving over the relay.
     */
    private fun startRecoveryPolling() {
        if (relayedPollJob?.isActive == true) return
        relayedPollJob = viewModelScope.launch {
            var attempts = 0
            while (isActive) {
                delay(RELAYED_POLL_MILLIS)
                refresh(armRecovery = false)

                val state = _state.value
                // A relayed screen has no live stream by definition -- the
                // tunnel carries one request and one response -- so this poll
                // is the only thing keeping it current. It must not expire, or
                // the numbers freeze and one later blip strands "Offline" over
                // them with nothing left to clear it.
                if (state.live == LiveState.RELAYED) {
                    attempts = 0
                    continue
                }
                // Otherwise this is recovery from a failure: stop once the
                // screen is healthy, or after a bounded number of tries, so a
                // genuinely unreachable desktop is not polled forever.
                if (state.failure == null) {
                    break
                }
                attempts += 1
                if (attempts >= RECOVERY_ATTEMPTS) {
                    break
                }
            }
        }
    }

    /**
     * Sets the live state directly, for tests that need to simulate a stream
     * without one.
     */
    internal fun applyLiveStateForTest(state: LiveState) {
        _state.update { it.copy(live = state) }
    }

    /** Stops live updates. Called when the screen goes away. */
    fun stopLive() {
        runCatching { subscription?.close() }
        subscription = null
        // The poll exists only while the stream cannot run; a stopped screen
        // must not keep paying for relayed round trips in the background.
        relayedPollJob?.cancel()
        relayedPollJob = null
        _state.update { it.copy(live = LiveState.OFFLINE) }
    }

    override fun onCleared() {
        super.onCleared()
        // A stream that outlived its view model would keep reconnecting in the
        // background for a screen nobody is looking at.
        stopLive()
    }

    /**
     * Pauses, resumes, or refreshes a provider, then reloads.
     *
     * The numbers on screen describe the state before the control was applied,
     * so leaving them would show a paused provider as running.
     */
    fun controlProvider(providerAccountId: String, control: String) =
        applyControl { source.controlProvider(providerAccountId, control) }

    fun setScheduling(enabled: Boolean) {
        viewModelScope.launch {
            val result = runCatching { boundedLoad(ioDispatcher) { source.setScheduling(enabled) } }
            coroutineContext.ensureActive()
            // A rejected config edit is not a connection outage. Reload to
            // check the actual state, including after a lost response.
            _state.update { it.copy(schedulingUnconfirmed = result.isFailure) }
            refresh(armRecovery = true)
        }
    }

    private fun applyControl(change: () -> Unit) {
        viewModelScope.launch {
            val result = runCatching {
                boundedLoad(ioDispatcher) { change() }
            }
            coroutineContext.ensureActive()
            result.fold(
                onSuccess = { refresh() },
                onFailure = { error ->
                    if (error is CancellationException) throw error
                    val failure = classifyFailure(error)
                    _state.update { it.fail(failure) }
                    // Keep trying. A screen that cannot reach the desktop is
                    // exactly the screen that must retry on its own: the usual
                    // cause is transient -- the tailnet dropping while the
                    // desktop reconnects to the relay -- and it clears within
                    // seconds. Hanging the retry off the stream's terminal
                    // state was not enough, because a refresh that fails by
                    // itself never starts a stream, so the error sat there with
                    // a working relay one attempt away.
                    //
                    // Not for auth or entitlement: neither is fixed by waiting,
                    // and retrying would hammer the desktop while telling the
                    // user nothing new.
                    if (failure.recoversByWaiting()) {
                        startRecoveryPolling()
                    }
                },
            )
        }
    }

    /**
     * Classifies a request failure into the specific [UsageUiState.Failure]
     * case the user should see, most-specific check first.
     *
     * Shared by [controlProvider] and [refresh] rather than duplicated: both
     * hit the same core client through the same [source] and must never
     * drift out of sync on precedence or on which cases exist.
     */
    private fun classifyFailure(error: Throwable): UsageUiState.Failure = when {
        source.isAndroidUpgradeRequired(error) -> UsageUiState.Failure.UPDATE_REQUIRED
        source.isUnauthorized(error) -> UsageUiState.Failure.UNAUTHORIZED
        source.isEntitlementRefused(error) -> UsageUiState.Failure.ENTITLEMENT_REFUSED
        source.isHostOffline(error) -> UsageUiState.Failure.HOST_OFFLINE
        source.isTooManyPhones(error) -> UsageUiState.Failure.TOO_MANY_PHONES
        else -> UsageUiState.Failure.UNREACHABLE
    }

    /**
     * Failures that commonly clear on their own: the desktop unreachable, or
     * not (yet) attached to the relay -- usually because it is between
     * reconnects, which now takes seconds. Auth, entitlement, and the phone
     * cap are not fixed by waiting, so retrying would only hammer the desktop.
     */
    private fun UsageUiState.Failure.recoversByWaiting(): Boolean =
        this == UsageUiState.Failure.UNREACHABLE || this == UsageUiState.Failure.HOST_OFFLINE

    fun refresh() {
        _state.update { it.copy(schedulingUnconfirmed = false) }
        refresh(armRecovery = true)
    }

    /**
     * Refreshes, optionally arming the background retry on failure.
     *
     * The retry loop calls this with armRecovery = false. Without that, a
     * failing retry would arm another retry from inside the loop that is
     * already running -- the guard checks whether a job is active, and the job
     * asking is that job -- so the bound would never be reached.
     */
    private fun refresh(armRecovery: Boolean) {
        refreshJob?.cancel()
        refreshJob = viewModelScope.launch {
            _state.update { it.copy(loading = true) }

            val result = runCatching { boundedLoad(ioDispatcher) { source.fetchUsageJson() } }

            // A cancelled refresh was superseded, so it must leave the state to
            // its replacement rather than reporting a failure.
            coroutineContext.ensureActive()

            result.fold(
                onSuccess = { raw ->
                    runCatching { redlineJson.decodeFromString(UsageView.serializer(), raw) }.fold(
                        // A good load clears any earlier failure, or the header
                        // keeps saying "Offline" over live data.
                        // Copied from the current state rather than built
                        // fresh: a new instance would reset fields this path
                        // knows nothing about, and silently drop the live
                        // connection status the stream is maintaining.
                        onSuccess = { view ->
                            // The route comes from the payload this fetch
                            // returned, not from the client. Three view models
                            // share one client, so a flag on it is
                            // last-write-wins: a Runs refresh going direct
                            // would clear what this one set, and the pill would
                            // claim the tailnet over relayed data.
                            val route =
                                if (view.relayed) Transport.Relay else Transport.Direct
                            _state.update {
                                it.copy(
                                    loading = false,
                                    view = it.newestView(view),
                                    failure = null,
                                    transport = route,
                                )
                            }
                        },
                        // Malformed JSON from a reachable server is not an auth
                        // problem; treating it as one would tell the user to
                        // re-pair, which would not help.
                        onFailure = { _state.update { it.fail(UsageUiState.Failure.UNREACHABLE) } },
                    )
                },
                onFailure = { error ->
                    // Cancellation is control flow, not a transport failure.
                    if (error is CancellationException) throw error
                    val failure = classifyFailure(error)
                    _state.update { it.fail(failure) }
                    // Keep trying. A screen that cannot reach the desktop is
                    // exactly the screen that must retry on its own: the usual
                    // cause is transient -- the tailnet dropping while the
                    // desktop reconnects to the relay -- and it clears within
                    // seconds. Hanging the retry off the stream's terminal
                    // state was not enough, because a refresh that fails by
                    // itself never starts a stream, so the error sat there with
                    // a working relay one attempt away.
                    //
                    // Not for auth or entitlement: neither is fixed by waiting,
                    // and retrying would hammer the desktop while telling the
                    // user nothing new.
                    if (armRecovery && failure.recoversByWaiting()) {
                        startRecoveryPolling()
                    }
                },
            )
        }
    }

    private companion object {
        /**
         * How often to poll while only the relay is reachable.
         *
         * Thirty seconds, not the five the stream uses: each poll is a metered
         * round trip through a third party, and the provider numbers behind it
         * only change every few minutes.
         */
        const val RELAYED_POLL_MILLIS = 30_000L

        /**
         * How many times to retry before leaving it to the user.
         *
         * Bounded rather than endless. The case this exists for is transient --
         * the desktop reconnecting to the relay after the tailnet drops --
         * and five minutes of cover is generous for that. A screen still
         * broken after ten tries is not going to be fixed by an eleventh, and
         * an unbounded poll would keep paying for metered relayed requests on
         * a screen nobody is watching.
         *
         * Terminating also keeps the view model honest under test: a coroutine
         * that never ends makes advanceUntilIdle hang, and a hang in a shared
         * JVM reports nothing rather than failing.
         */
        const val RECOVERY_ATTEMPTS = 10
    }

}
