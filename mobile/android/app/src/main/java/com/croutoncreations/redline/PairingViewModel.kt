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
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.flow.asStateFlow

/**
 * Turns a scanned QR code into a stored credential.
 *
 * An interface so the pairing flow is testable on the JVM without a camera or
 * the native library.
 */
interface PairingSource {
    /** Parses a scanned code, returning the pairing details as JSON. */
    fun parsePairingUrl(raw: String): String

    /**
     * Exchanges the one-time token for the durable credential.
     *
     * Given the whole request rather than a base URL and a token, because the
     * route is chosen from what the code carried: a code with a direct
     * endpoint redeems there and falls back to the relay; a relay-only code
     * has nowhere else to go. Pairing was the one request that could not fall
     * back, since it ran before any client with a fallback existed.
     */
    fun redeem(request: PairingRequest): String
}

data class PairingUiState(
    val working: Boolean = false,
    val error: String? = null,
    val pairedTo: String? = null,
) {
    val isPaired: Boolean get() = pairedTo != null
}

class PairingViewModel(
    private val source: PairingSource,
    private val settings: PairingStore,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
) : ViewModel() {

    private val _state = MutableStateFlow(PairingUiState())
    val state: StateFlow<PairingUiState> = _state.asStateFlow()

    // Retain only across rotations. A new process or a new visit starts clean.
    private val offline = MutableStateFlow<DemoSession?>(null)
    internal val demo = offline.asStateFlow()
    private val hostedSession = MutableStateFlow<HostedDemo?>(null)
    internal val hosted = hostedSession.asStateFlow()

    private fun busy() = pairingJob?.isActive == true || _state.value.isPaired ||
        offline.value != null || hostedSession.value != null

    internal fun explore() {
        if (busy()) return
        clearError()
        offline.value = DemoSession()
    }

    internal fun connectHosted(broker: DemoBroker = ReviewBroker) {
        if (busy()) return
        pairingJob = viewModelScope.launch {
            _state.value = PairingUiState(working = true)
            var acquired: HostedDemo? = null
            try {
                withTimeoutOrNull(60000L) {
                    withContext(ioDispatcher) { acquired = HostedDemo.connect(source, broker) }
                    true
                } ?: error("Demo timed out")
                hostedSession.value = checkNotNull(acquired)
                acquired = null
                _state.value = PairingUiState()
            } catch (error: Exception) {
                if (error is CancellationException) throw error
                if (error is DemoUnavailable) {
                    offline.value = DemoSession(hostUnavailable = true)
                    _state.value = PairingUiState()
                    return@launch
                }
                _state.value = PairingUiState(error = "Hosted demo busy or unavailable. Choose Explore demo to continue offline.")
            } finally {
                acquired?.close()
            }
        }
    }

    internal fun leaveDemo(expired: Boolean = false) {
        offline.value?.controls?.cancelTestAlert?.invoke()
        offline.value?.alerts?.close()
        offline.value = null
        hostedSession.value?.close()
        hostedSession.value = null
        if (expired) _state.value = PairingUiState(error = "Hosted demo ended. Connect again or explore offline.")
    }

    override fun onCleared() {
        leaveDemo()
        super.onCleared()
    }

    private var pairingJob: Job? = null

    /**
     * Returns to the unpaired state after the credential has been cleared.
     *
     * The model holds its own success from the last pairing, so without this
     * the app would forget the credential and still believe it was paired,
     * leaving a dashboard on screen that can no longer fetch anything. Any
     * in-flight scan is cancelled too: its result would write a credential back
     * moments after the user asked to remove one.
     */
    fun forget() {
        pairingJob?.cancel()
        pairingJob = null
        _state.value = PairingUiState()
    }

    /**
     * Pairs using a scanned code.
     *
     * The camera delivers a stream of frames and will report the same code many
     * times a second, so a scan in flight suppresses the ones behind it. Without
     * that, a single QR would be redeemed repeatedly and every attempt after the
     * first would fail: the token is deliberately single-use.
     */
    fun pair(scanned: String) {
        if (busy()) return

        pairingJob = viewModelScope.launch {
            _state.update { it.copy(working = true, error = null) }

            // Redeeming may dial the relay and then make a relayed request, so
            // it is one core call with the same worst case as any screen load.
            val result = runCatching {
                boundedLoad(ioDispatcher) {
                    val request = redlineJson.decodeFromString(
                        PairingRequest.serializer(),
                        source.parsePairingUrl(scanned),
                    )
                    val token = source.redeem(request)
                    Triple(request.baseUrl, token, request)
                }
            }
            coroutineContext.ensureActive()

            result.fold(
                onSuccess = { (baseUrl, token, request) ->
                    // Credential and every route are one durable pairing. An
                    // interruption must not combine a new token with an old
                    // desktop's relay identity.
                    settings.updatePairing(
                        PairingConfiguration(
                            baseUrl = baseUrl,
                            token = token,
                            relayUrl = request.relayUrl,
                            desktopKey = request.desktopKey,
                            relaySession = request.relaySession,
                        ),
                    )
                    _state.value = PairingUiState(working = false, pairedTo = baseUrl)
                },
                onFailure = { error ->
                    if (error is CancellationException) throw error
                    // The core's messages are written for a person to read, so
                    // they are shown as-is rather than replaced with a generic
                    // failure that hides which of several things went wrong.
                    _state.update {
                        it.copy(
                            working = false,
                            error = error.message ?: "Pairing failed.",
                        )
                    }
                },
            )
        }
    }

    fun clearError() {
        _state.update { it.copy(error = null) }
    }
}
