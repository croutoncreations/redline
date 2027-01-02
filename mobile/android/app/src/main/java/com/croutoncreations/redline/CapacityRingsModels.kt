package com.croutoncreations.redline

/**
 * Pure rules behind the ring-tile capacity layout (design "D").
 *
 * Kept free of Compose so the wording, ordering and pace arithmetic are unit
 * tested once, and the drawn arcs, the tile footers and the TalkBack sentences
 * all come from the same values.
 */

/**
 * Where a window's remaining allowance sits against an even spend.
 *
 * The pace point is what would be left if the window were spent evenly
 * (100 - elapsed). Above it by more than the tolerance is [Spare]: capacity
 * that can be spent before the reset without falling behind. Below it is
 * [Behind]. [Unknown] is said, never guessed: stale numbers, a window that has
 * not started, or an older desktop that sends no elapsed fraction.
 */
sealed interface PaceGap {
    data class Spare(val points: Int) : PaceGap
    data class Behind(val points: Int) : PaceGap
    data object OnPace : PaceGap
    data object Unknown : PaceGap
}

/**
 * Spare is called only past this many points ahead. Early in a window nearly
 * everything is ahead of an even spend, and tinting every ring teal buried
 * the one account that was actually behind.
 */
const val SPARE_THRESHOLD = 15

fun paceGapOf(remainingPercent: Int, elapsedPercent: Int, known: Boolean = true): PaceGap {
    if (!known || elapsedPercent <= 0) return PaceGap.Unknown
    val gap = remainingPercent - paceMarkPercent(elapsedPercent)
    // Behind shares paceOf's tolerance and its end-of-window rule, so the
    // classic layout's pace sentence and this one never disagree.
    return when {
        paceOf(remainingPercent, elapsedPercent) == Pace.BEHIND -> PaceGap.Behind(-gap)
        gap >= SPARE_THRESHOLD && elapsedPercent < 100 -> PaceGap.Spare(gap)
        else -> PaceGap.OnPace
    }
}

/**
 * The dollar figure for a credits ring's centre: "$86.99", "$500" past a
 * thousand-ish to fit, or "—" when signed out. Taken from the core's worded
 * headline, never re-computed.
 */
fun creditsAmount(credits: CreditsView): String {
    if (credits.signedOut) return "—"
    val amount = Regex("""\$[0-9][0-9,]*(\.[0-9]+)?""").find(credits.headline)?.value ?: return "$"
    // Cents are noise at a glance once the balance is in the hundreds.
    val whole = amount.substringBefore(".")
    return if (whole.length >= 4) whole else amount
}

/** The pace of a credit grant's promotional balance across its life. */
fun creditsWindow(credits: CreditsView, outOfDate: Boolean): RingWindow? {
    if (credits.signedOut || credits.noPromo) return null
    val stale = outOfDate || credits.stale
    return RingWindow(
        remainingPercent = credits.remainingPercent.coerceIn(0, 100),
        elapsedPercent = credits.elapsedPercent,
        gap = paceGapOf(credits.remainingPercent, credits.elapsedPercent, known = !stale),
        resetsInSeconds = 0,
        outOfDate = stale,
        notStarted = false,
    )
}

/** A Cursor meter with a limit, as a ring window. Spend with no limit has no ring. */
fun cursorWindow(meter: CursorMeter, stale: Boolean): RingWindow? = if (!meter.hasLimit) null else RingWindow(
    remainingPercent = meter.remainingPercent.coerceIn(0, 100),
    elapsedPercent = meter.elapsedPercent,
    gap = paceGapOf(meter.remainingPercent, meter.elapsedPercent, known = !stale),
    resetsInSeconds = meter.resetsInSeconds,
    outOfDate = stale,
    notStarted = false,
)

/**
 * The short label for an account's long window: "Wk", or "Mo" for a monthly
 * allowance (Cursor). Taken from the core's own label, never guessed from the
 * provider.
 */
fun longWindowShort(account: ProviderUsage): String =
    if (account.weeklyLabel.startsWith("Monthly", ignoreCase = true)) "Mo" else "Wk"

fun longWindowName(account: ProviderUsage): String =
    account.weeklyLabel.ifEmpty { "Weekly" }.removeSuffix(" allowance")

/** The gap in words, for the detail screen and TalkBack. */
fun paceGapWords(gap: PaceGap): String = when (gap) {
    is PaceGap.Spare -> "${gap.points} pts ahead · ~${gap.points}% spare before reset"
    is PaceGap.Behind -> "${gap.points} pts behind pace"
    PaceGap.OnPace -> "on pace"
    PaceGap.Unknown -> "pace unknown"
}

/** The gap on a compact tile footer: "+5", "−12", "on" or "?". */
fun paceGapShort(gap: PaceGap): String = when (gap) {
    is PaceGap.Spare -> "+${gap.points}"
    is PaceGap.Behind -> "\u2212${gap.points}"
    PaceGap.OnPace -> "on"
    PaceGap.Unknown -> "?"
}

/** One window as a ring or bar draws it. */
data class RingWindow(
    val remainingPercent: Int,
    val elapsedPercent: Int,
    val gap: PaceGap,
    val resetsInSeconds: Long,
    val outOfDate: Boolean,
    val notStarted: Boolean,
)

fun ringWindow(window: Window?, outOfDate: Boolean): RingWindow? = window?.let {
    RingWindow(
        remainingPercent = it.remainingPercent.coerceIn(0, 100),
        elapsedPercent = it.elapsedPercent,
        gap = paceGapOf(it.remainingPercent, it.elapsedPercent, known = !outOfDate && !it.notStarted),
        resetsInSeconds = it.resetsInSeconds,
        outOfDate = outOfDate,
        notStarted = it.notStarted,
    )
}

fun ringWindow(pool: Pool, outOfDate: Boolean): RingWindow = RingWindow(
    remainingPercent = pool.remainingPercent.coerceIn(0, 100),
    elapsedPercent = pool.elapsedPercent,
    gap = paceGapOf(pool.remainingPercent, pool.elapsedPercent, known = !outOfDate),
    resetsInSeconds = pool.resetsInSeconds,
    outOfDate = outOfDate,
    notStarted = false,
)

enum class StatusTone { GOOD, WARN, DANGER, MUTED }

/** The badge in a tile's corner: dispatch state in one or two words. */
data class TileStatus(val label: String, val tone: StatusTone)

/**
 * The scheduling sentence for the ring layout. A paused account never says
 * "Eligible", whatever decision the core last copied, so the text agrees
 * with the tile's "Paused" badge.
 */
fun ringSchedulingLine(account: ProviderUsage, scheduling: Scheduling): String = when {
    scheduling.decision.isEmpty() -> ""
    account.paused -> "Paused · no new jobs start until you resume"
    else -> schedulingLine(scheduling)
}

fun tileStatus(account: ProviderUsage): TileStatus = when {
    account.accountStatus == "signed_out" || account.credits?.signedOut == true -> TileStatus("Sign in", StatusTone.WARN)
    account.paused -> TileStatus("Paused", StatusTone.MUTED)
    account.isOutOfDate -> TileStatus("Out of date", StatusTone.WARN)
    account.accountStatus == "error" -> TileStatus("No data", StatusTone.DANGER)
    account.dispatching -> TileStatus("Eligible", StatusTone.GOOD)
    account.exhausted || account.session?.remainingPercent == 0 -> TileStatus("Held · used up", StatusTone.DANGER)
    account.accountStatus == "no_data" || (account.weekly == null && account.session == null && account.credits == null) ->
        TileStatus("No usage yet", StatusTone.MUTED)
    else -> TileStatus("Waiting", StatusTone.WARN)
}

/** The lowest live number an account shows, or null when it shows none. */
fun tightestRemaining(account: ProviderUsage): Int? {
    if (account.isOutOfDate) return null
    val credits = account.credits
    if (credits != null) return if (credits.signedOut || credits.noPromo || credits.stale) null else credits.remainingPercent
    return listOfNotNull(account.session?.remainingPercent, account.weekly?.remainingPercent).minOrNull()
}

/** Below this much left, a tile's edge turns amber. Low usage alone is not "needs attention". */
const val ATTENTION_REMAINING = 35

/**
 * Only accounts whose session is actually broken: signed out, a key that no
 * longer works, or the source failing. Waiting, paused, low or used up are
 * normal states the rings already show, and listing them here made "Needs
 * attention" the biggest section on a healthy fleet.
 */
fun needsAttention(account: ProviderUsage): Boolean =
    account.accountStatus == "signed_out" ||
        account.accountStatus == "error" ||
        account.credits?.signedOut == true ||
        account.error.isNotEmpty() ||
        (account.isOutOfDate && account.staleReason.isNotEmpty())

/** Broken accounts first, then everything else; within each, the desktop's order. */
fun capacitySections(accounts: List<ProviderUsage>): Pair<List<ProviderUsage>, List<ProviderUsage>> =
    accounts.partition(::needsAttention)

/** The numbers behind the summary strip. A count and a minimum: never a sum or an average. */
data class CapacitySummary(
    val dispatching: Int,
    val total: Int,
    val heldLine: String,
    val lowest: LowestRunning?,
)

data class LowestRunning(val accountName: String, val window: String, val remainingPercent: Int, val resetsInSeconds: Long)

fun capacitySummary(accounts: List<ProviderUsage>): CapacitySummary {
    val running = accounts.filter { tileStatus(it).tone == StatusTone.GOOD }
    val held = accounts.filter { tileStatus(it).tone != StatusTone.GOOD }
    val heldLine = if (held.isEmpty()) {
        "Nothing held"
    } else {
        "${held.size} held: " + held.map { tileStatus(it).label.removePrefix("Held · ").lowercase() }.distinct().joinToString(", ")
    }
    val lowest = running.flatMap { account ->
        listOfNotNull(
            account.session?.let { LowestRunning(account.accountName, "5-hour", it.remainingPercent, it.resetsInSeconds) },
            account.weekly?.let { LowestRunning(account.accountName, "weekly", it.remainingPercent, it.resetsInSeconds) },
        )
    }.minByOrNull { it.remainingPercent }
    return CapacitySummary(running.size, accounts.size, heldLine, lowest)
}

/** Columns in the tile grid: big tiles while they fit, three across for a fleet, one at large font. */
fun tileColumns(count: Int, fontScale: Float): Int = when {
    fontScale >= 1.3f -> 1
    count <= 1 -> 1
    count <= 6 -> 2
    else -> 3
}

/** The provider filter chip an account belongs to. Both API credit providers share one chip. */
fun providerFilterKey(account: ProviderUsage): String =
    if (isAPICreditsProvider(account.provider)) "credits" else account.provider.lowercase()

fun providerFilterLabel(key: String): String = if (key == "credits") "Credits" else ringProviderName(key)

/**
 * The provider's name on the ring layout. Cursor is shown as Grok, the name it
 * is moving to (cursor.com: "Cursor is now Grok Build"), with Grok's mark. The
 * provider id is unchanged, and the classic layout keeps providerDisplayName.
 */
fun ringProviderName(provider: String): String =
    if (provider.equals("cursor", ignoreCase = true)) "Grok" else providerDisplayName(provider)

/** Filter chips earn their space only for a fleet that mixes providers. */
fun showProviderFilters(accounts: List<ProviderUsage>): Boolean =
    accounts.size >= 7 && accounts.map(::providerFilterKey).distinct().size > 1

/**
 * Cursor's usage card split into tiles: the limited model pools ("Monthly")
 * and the Grok Bot allowance ("Weekly"), each its own tile. On-demand spend
 * and credits have no limit and stay as text on the pools tile.
 */
data class CursorTile(val key: String, val title: String, val group: CursorGroup)

fun cursorTiles(cursor: CursorUsage): List<CursorTile> {
    val limited = cursor.groups.filter { group -> group.meters.any { it.hasLimit } }
    return limited.map { group ->
        val title = when {
            group.key == "monthly" -> "Grok models"
            group.meters.size == 1 -> group.meters.first().label
            else -> group.heading
        }
        CursorTile(group.key, title, group)
    }
}

/** "50% arms in 1d 22h · 20% arms in 3d 22h", or "50% armed". Empty without floors. */
fun weeklyFloorsLine(scheduling: Scheduling): String =
    scheduling.weeklyFloors.joinToString(" · ") { floor ->
        if (floor.armed) "${floor.percent}% armed" else "${floor.percent}% arms in ${formatCountdown(floor.armsInSeconds)}"
    }

/**
 * One kind's deadlines on a single line: "expires Wed, Dec 9" or
 * "expires Dec 6 ×2 · Dec 14". "Expires", never "resets": a credit's deadline
 * is not the window's reset. At most three dates, then "+N more".
 */
fun kindExpiryLine(group: ResetKindGroup, formatDate: (String) -> String = { creditDateLabel(it) }): String {
    val byDate = group.expiries.map(formatDate).filter { it.isNotEmpty() }.groupingBy { it }.eachCount().toList()
    if (byDate.isEmpty()) return ""
    val shown = byDate.take(3).joinToString(" · ") { (date, n) -> if (n > 1) "$date ×$n" else date }
    val hidden = byDate.drop(3).sumOf { it.second }
    return "expires $shown" + if (hidden > 0) " · +$hidden more" else ""
}

/** Within this long of expiry, a banked reset is called out on its tile. */
const val RESET_EXPIRY_SOON_SECONDS = 24L * 3600

/**
 * The banked-reset chip on a tile: how many the account holds and, when the
 * soonest lapses within a day, how long it has. Null when none are reported
 * or none are held -- an empty chip would only add noise.
 */
data class ResetChip(val count: Int, val soonSeconds: Long?) {
    /** "2" normally; "2 · 18h" when one lapses within a day. Short so it fits a compact tile's header. */
    val label: String get() = if (soonSeconds == null) "$count" else "$count · ${shortCountdown(soonSeconds)}"
}

/** "18h" or "40m": hours rounded up, so a chip never says less time than is left. */
fun shortCountdown(seconds: Long): String = when {
    // Past 59m the rounded-up minutes would read "60m".
    seconds > 59 * 60 -> "${(seconds + 3599) / 3600}h"
    seconds >= 60 -> "${(seconds + 59) / 60}m"
    else -> "<1m"
}

fun resetChip(account: ProviderUsage, now: java.time.Instant = java.time.Instant.now()): ResetChip? {
    val count = account.resetCredits?.available ?: account.bankedResets ?: return null
    if (count <= 0) return null
    // Out of date, the deadlines are the last read; never claim urgency from them.
    if (account.isOutOfDate) return ResetChip(count, null)
    // Measured now rather than from the core's frozen countdown, so a screen
    // left open does not keep warning about a reset that has already lapsed.
    val next = account.resetCredits?.expiries.orEmpty()
        .mapNotNull { runCatching { java.time.Instant.parse(it) }.getOrNull() }
        .filter { it.isAfter(now) }
        .minOrNull()
    val seconds = next?.let { java.time.Duration.between(now, it).seconds }
    return ResetChip(count, seconds?.takeIf { it <= RESET_EXPIRY_SOON_SECONDS })
}

/** What TalkBack says for the chip. Expiry is "expires", never "resets". */
fun resetChipSentence(chip: ResetChip): String = buildString {
    append(if (chip.count == 1) "1 banked reset" else "${chip.count} banked resets")
    chip.soonSeconds?.let { append(", one expires in ${shortCountdown(it)}") }
}

val ProviderUsage.isMuse: Boolean get() = provider.equals("muse", ignoreCase = true)

/** Provider monogram on a tile. API credits get a dollar sign. */
fun providerGlyph(provider: String): String = when {
    provider.equals("muse", ignoreCase = true) -> "M"
    isAPICreditsProvider(provider) -> "$"
    provider.equals("claude", ignoreCase = true) -> "Cl"
    provider.equals("codex", ignoreCase = true) -> "Cx"
    provider.equals("cursor", ignoreCase = true) -> "G"
    provider.equals("antigravity", ignoreCase = true) -> "Ag"
    else -> provider.take(2).replaceFirstChar { it.uppercase() }
}

/** What TalkBack reads for one window on a tile. */
fun windowSentence(label: String, window: RingWindow): String = buildString {
    if (window.outOfDate) append("$label was ${window.remainingPercent} percent left, out of date")
    else append("$label ${window.remainingPercent} percent left")
    if (!window.outOfDate && !window.notStarted && window.resetsInSeconds > 0) {
        append(", resets in ${formatCountdown(window.resetsInSeconds)}")
    }
    if (window.gap != PaceGap.Unknown) append(", ${paceGapWords(window.gap)}")
}
