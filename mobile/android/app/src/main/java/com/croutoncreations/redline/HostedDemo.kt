package com.croutoncreations.redline

import java.net.URL
import java.time.Instant
import java.time.Duration
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.serialization.Transient
import javax.net.ssl.HttpsURLConnection
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

// Fixed origin and no redirects: a release credential must only go to the broker.
private const val BROKER = "https://redline-android-demo.croutonhq.com/v1/mobile/demo/session"

@Serializable
internal class DemoLease(
    @SerialName("pairing_url") val pairingUrl: String,
    @SerialName("release_token") val releaseToken: String,
    @SerialName("expires_at") val expiresAt: String,
    @Transient var serverTime: Instant? = null,
)

internal interface DemoBroker {
    fun acquire(): DemoLease
    fun release(token: String)
}

internal class DemoUnavailable : Exception()

internal object ReviewBroker : DemoBroker {
    private fun connection(method: String) = (URL(BROKER).openConnection() as HttpsURLConnection).apply {
        requestMethod = method
        instanceFollowRedirects = false
        useCaches = false
        connectTimeout = 10000
        readTimeout = if (method == "POST") 30000 else 10000
        setRequestProperty("Accept", "application/json")
    }

    override fun acquire(): DemoLease {
        val request = connection("POST")
        try {
            request.doOutput = true
            request.setFixedLengthStreamingMode(0)
            request.outputStream.close()
            when (request.responseCode) {
                201 -> Unit
                429, 503 -> throw DemoUnavailable()
                else -> error("Demo request failed")
            }
            val buffer = ByteArray(16385)
            var size = 0
            request.inputStream.use { input ->
                while (size < buffer.size) {
                    val count = input.read(buffer, size, buffer.size - size)
                    if (count < 0) break
                    size += count
                }
            }
            check(size < buffer.size)
            return redlineJson.decodeFromString<DemoLease>(String(buffer, 0, size, Charsets.UTF_8)).also {
                if (request.date > 0) it.serverTime = Instant.ofEpochMilli(request.date)
            }
        } finally {
            request.disconnect()
        }
    }

    override fun release(token: String) {
        val request = connection("DELETE")
        try {
            request.setRequestProperty("Authorization", "Bearer $token")
            request.responseCode
        } finally {
            request.disconnect()
        }
    }
}

/** Never goes through the persistent pairing store or shared notification client. */
internal class HostedDemo private constructor(
    val holder: CoreClientHolder,
    val expires: Instant,
    private val release: () -> Unit,
) {
    val controls = DemoControls(hosted = true)

    private val closed = AtomicBoolean()

    fun close() {
        if (!closed.compareAndSet(false, true)) return
        controls.cancelTestAlert?.invoke()
        // Also runs after the activity has finished. The broker expires abandoned leases.
        CoroutineScope(Dispatchers.IO).launch {
            holder.dropRelay()
            runCatching { release() }
        }
    }

    companion object {
        fun connect(source: PairingSource, broker: DemoBroker = ReviewBroker): HostedDemo {
            val lease = broker.acquire()
            require(lease.releaseToken.matches(Regex("[A-Za-z0-9_-]{43}")))
            val release = { broker.release(lease.releaseToken) }
            try {
                val now = Instant.now()
                val remaining = Duration.between(lease.serverTime ?: now, Instant.parse(lease.expiresAt))
                require(remaining > Duration.ZERO && remaining <= Duration.ofSeconds(605))
                val expiry = now.plus(remaining.coerceAtMost(Duration.ofMinutes(10)))
                val request = redlineJson.decodeFromString<PairingRequest>(source.parsePairingUrl(lease.pairingUrl))
                require(request.baseUrl.isEmpty() && request.hasRelay)
                require(request.relayUrl.trimEnd('/') == "https://redline-android-demo.croutonhq.com")
                val token = source.redeem(request)
                require(token.isNotBlank() && expiry > Instant.now())
                val credentials = PairingConfiguration("", token, request.relayUrl, request.desktopKey, request.relaySession)
                return HostedDemo(CoreClientHolder.forReview(credentials), expiry, release)
            } catch (failure: Exception) {
                runCatching { release() }
                throw failure
            }
        }
    }
}
