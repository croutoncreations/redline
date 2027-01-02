package com.croutoncreations.redline

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import core.Core
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** GET /v1/resets: announced and banked resets, pending and past. */
@Serializable
data class ResetsView(
    val monitoring: Boolean = false,
    @SerialName("last_checked_at") val lastCheckedAt: String? = null,
    /** No tracker answered the last check, so an empty list may be out of date. */
    @SerialName("check_failed") val checkFailed: Boolean = false,
    val announced: AnnouncedResets = AnnouncedResets(),
    val banked: BankedResetsView = BankedResetsView(),
    val notices: List<ResetNotice> = emptyList(),
)

@Serializable
data class AnnouncedResets(val pending: List<AnnouncedReset> = emptyList(), val recent: List<AnnouncedReset> = emptyList())

@Serializable
data class BankedResetsView(val available: List<BankedAccount> = emptyList(), val recent: List<PastBankedReset> = emptyList(), val limited: Boolean = false)

/** Whether a reset changes scheduling now, in the desktop's words. */
@Serializable
data class ResetEffect(@SerialName("affects_schedule") val affectsSchedule: Boolean = false, val detail: String = "", val at: String? = null, @SerialName("at_label") val atLabel: String = "")

@Serializable
data class AnnouncedReset(
    val key: String,
    val product: String = "",
    val status: String = "",
    val quote: String = "",
    @SerialName("quote_original") val quoteOriginal: Boolean = false,
    @SerialName("quote_feed") val quoteFeed: String = "",
    val author: String = "",
    val url: String = "",
    val feeds: List<String> = emptyList(),
    @SerialName("source_urls") val sourceUrls: List<String> = emptyList(),
    @SerialName("published_at") val publishedAt: String? = null,
    @SerialName("expected_by") val expectedBy: String? = null,
    @SerialName("first_seen_at") val firstSeenAt: String = "",
    @SerialName("resolved_at") val resolvedAt: String? = null,
    val effect: ResetEffect = ResetEffect(),
    @SerialName("can_start_firesale") val canStartFiresale: Boolean = false,
)

@Serializable
data class BankedEntry(val count: Int = 1, val kind: String = "", @SerialName("expires_at") val expiresAt: String? = null, val note: String = "")

@Serializable
data class BankedAccount(
    val account: String,
    val label: String = "",
    val provider: String = "",
    val title: String = "",
    val count: Int = 0,
    val stale: Boolean = false,
    val resets: List<BankedEntry> = emptyList(),
    val effect: ResetEffect = ResetEffect(),
)

@Serializable
data class PastBankedReset(
    val id: String, val account: String, val label: String = "", val provider: String = "",
    val status: String = "", val at: String = "", val detail: String = "",
)

/** Something worth a banner. Its ID changes when the deadline does. */
@Serializable
data class ResetNotice(val id: String, val section: String = "announced", val text: String, val at: String? = null)

/** Notices not dismissed and not already past. */
fun visibleNotices(notices: List<ResetNotice>, dismissed: Set<String>, now: Instant = Instant.now()): List<ResetNotice> =
    notices.filter { notice ->
        notice.id !in dismissed && (notice.at == null || runCatching { Instant.parse(notice.at).isAfter(now) }.getOrDefault(true))
    }

/** Keeps earlier dismissals, since a notice can drop out of one reading. */
fun dismissNotices(dismissed: Set<String>, notices: List<ResetNotice>): Set<String> {
    val current = notices.map { it.id }.toSet()
    return (dismissed + current).takeIf { it.size <= 200 } ?: current
}

fun resetBannerText(notices: List<ResetNotice>, time: (String) -> String = { resetTime(it) }): String {
    val first = notices.firstOrNull() ?: return ""
    return first.text + (first.at?.let { " ${time(it)}" } ?: "") + if (notices.size > 1) " · ${notices.size - 1} more" else ""
}

/** "Dec 28, 2:40 PM", or "" when unreadable. Works for past times too. */
fun resetTime(value: String?, zone: ZoneId = ZoneId.systemDefault()): String =
    runCatching { DateTimeFormatter.ofPattern("MMM d, h:mm a").format(Instant.parse(value).atZone(zone)) }.getOrDefault("")

fun hasPassed(value: String?, now: Instant = Instant.now()): Boolean =
    runCatching { !Instant.parse(value).isAfter(now) }.getOrDefault(false)

/** Deadlines that went by since the page was read. Each new one is worth one reread. */
fun ResetsView.outdated(now: Instant = Instant.now()): List<String> =
    (announced.pending.map { it.expectedBy } + banked.available.flatMap { account -> account.resets.map { it.expiresAt } })
        .filterNotNull().filter { hasPassed(it, now) }

/** Why nothing is pending, and how current that is: title and detail. */
fun ResetsView.emptyPending(): Pair<String, String> {
    val checked = resetTime(lastCheckedAt)
    return when {
        checkFailed -> "Could not check for announcements" to if (checked.isEmpty()) "No check has succeeded yet." else "Last successful check: $checked."
        !monitoring -> "Reset monitoring is off" to "Turn on reset_signals in the config file on your computer."
        checked.isEmpty() -> "No announced resets pending" to "Waiting for the first check."
        else -> "No announced resets pending" to "Last checked $checked."
    }
}

/** "in 3h", or "" once past. */
fun resetCountdown(value: String?, now: Instant = Instant.now()): String {
    val seconds = runCatching { Duration.between(now, Instant.parse(value)).seconds }.getOrNull() ?: return ""
    return if (seconds > 0) "in ${formatCountdown(seconds)}" else ""
}

enum class ResetsTab { ANNOUNCED, BANKED }

data class ResetsUiState(
    val view: ResetsView? = null,
    val loading: Boolean = false,
    val working: Boolean = false,
    val error: String? = null,
    /** The desktop predates this page (404). */
    val notSupported: Boolean = false,
    /** Counts answers, so the screen can tell a fresh page from the one on hand. */
    val answers: Int = 0,
)

interface ResetsSource {
    fun fetchResetsJson(): String
    fun announcementFiresale(key: String, action: String)
    fun isNotFound(error: Throwable): Boolean
}

class CoreResetsSource(private val holder: CoreClientHolder) : ResetsSource {
    override fun fetchResetsJson(): String = holder.client().fetchResets()
    override fun announcementFiresale(key: String, action: String) = holder.client().firesaleAction(key, action)
    override fun isNotFound(error: Throwable): Boolean = error is Exception && Core.isNotFound(error)
}

class ResetsViewModel(private val source: ResetsSource, private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO) : ViewModel() {
    private val mutableState = MutableStateFlow(ResetsUiState())
    val state = mutableState.asStateFlow()
    private var job: Job? = null

    fun refresh() { if (!state.value.working) load(null) }

    /** Starts or stops the firesale for an announcement, then rereads the page. */
    fun firesale(key: String, action: String) {
        if (state.value.working || action !in listOf("start", "stop")) return
        mutableState.update { it.copy(working = true) }
        load { source.announcementFiresale(key, action) }
    }

    private fun load(action: (() -> Unit)?) {
        job?.cancel()
        mutableState.update { it.copy(loading = true) }
        job = viewModelScope.launch {
            // A failed action still rereads: its result may be unknown.
            val actionError = action?.let { attempt { boundedLoad(ioDispatcher, block = it) }.exceptionOrNull() }
            val result = attempt { boundedLoad(ioDispatcher) { redlineJson.decodeFromString<ResetsView>(source.fetchResetsJson()) } }
            ensureActive()
            val missing = result.exceptionOrNull()?.let(source::isNotFound) == true
            val error = (actionError ?: result.exceptionOrNull())?.takeUnless { missing }
            mutableState.update {
                it.copy(answers = it.answers + if (result.isSuccess) 1 else 0, view = result.getOrNull() ?: it.view, loading = false, working = false, notSupported = missing,
                    error = error?.let { e -> e.message ?: "Couldn't reach your computer" })
            }
        }
    }

    private suspend fun <T> attempt(block: suspend () -> T): Result<T> = try {
        Result.success(block())
    } catch (error: Exception) {
        if (error is CancellationException) throw error
        Result.failure(error)
    }
}
