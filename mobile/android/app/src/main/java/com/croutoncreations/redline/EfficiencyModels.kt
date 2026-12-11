package com.croutoncreations.redline

import java.time.Instant
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.TextStyle
import java.util.Locale
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/*
 * The allowance-efficiency report from GET /v1/metrics/efficiency.
 *
 * Fractions are 0..1 of one window's allowance. Sums (lost, redline) are in
 * windows, so 0.49 lost reads as "0.49 wk". A null redline means the desktop
 * could not tell (uncalibrated), which must show as "—" and never as zero.
 */

@Serializable
data class EfficiencyCurvePoint(
    val at: String,
    val used: Double,
    val redline: Double = 0.0,
)

@Serializable
data class EfficiencyWindow(
    @SerialName("started_at") val startedAt: String,
    @SerialName("ended_at") val endedAt: String,
    val kind: String = "scheduled",
    val used: Double,
    val lost: Double,
    val redline: Double? = null,
    @SerialName("redline_runs") val redlineRuns: Int = 0,
    val curve: List<EfficiencyCurvePoint> = emptyList(),
) {
    val isEarly: Boolean get() = kind == "early"
}

@Serializable
data class EfficiencyAccount(
    @SerialName("provider_account_id") val providerAccountId: String,
    val label: String,
    val provider: String,
    val windows: Int,
    @SerialName("early_windows") val earlyWindows: Int = 0,
    val used: Double,
    val lost: Double,
    val redline: Double? = null,
    val history: List<EfficiencyWindow> = emptyList(),
    @SerialName("last_window") val lastWindow: EfficiencyWindow? = null,
)

@Serializable
data class EfficiencyTotals(
    val windows: Int,
    @SerialName("early_windows") val earlyWindows: Int = 0,
    val used: Double,
    val lost: Double,
    val redline: Double? = null,
)

@Serializable
data class EfficiencyGroup(
    val period: String,
    val unit: String,
    val totals: EfficiencyTotals,
    val accounts: List<EfficiencyAccount> = emptyList(),
)

@Serializable
data class EfficiencyReport(
    val range: String = "last",
    /** The report left early windows out; only reports that agree are compared. */
    @SerialName("exclude_early") val excludeEarly: Boolean = false,
    val groups: List<EfficiencyGroup> = emptyList(),
) {
    val weekly: EfficiencyGroup? get() = groups.firstOrNull { it.period == "weekly" && it.accounts.isNotEmpty() }

    /** Monthly quotas (Cursor) are never mixed into the weekly totals. */
    val monthly: EfficiencyGroup? get() = groups.firstOrNull { it.period == "monthly" && it.accounts.isNotEmpty() }

    /** No completed windows yet: the desktop has nothing to measure. */
    val isEmpty: Boolean get() = weekly == null && monthly == null
}

internal fun parseEfficiencyReport(raw: String): EfficiencyReport =
    redlineJson.decodeFromString(EfficiencyReport.serializer(), raw)

/**
 * The range picker, in the order the segmented control shows it. The numbered
 * ranges count each account's own windows: weeks for a weekly account, months
 * for a monthly quota (Cursor).
 */
enum class EfficiencyRange(val wire: String, val short: String, private val count: Int) {
    LAST("last", "Last", 0),
    FOUR("4", "4 wk", 4),
    TWELVE("12", "12 wk", 12),
    ALL("all", "All", 0),
    ;

    /** The range's name for accounts reported in [unit] ("wk" or "mo"). */
    fun titleFor(unit: String): String = when (this) {
        LAST -> "Last window"
        ALL -> "All time"
        else -> "Last $count ${if (unit == "mo") "months" else "weeks"}"
    }

    /** The range's name on the weekly page. */
    val title: String get() = titleFor("wk")

    /** Spoken name of the range button. */
    val description: String
        get() = if (count == 0) title else "$title ($count months for monthly quotas)"
}

/** What the body of the screen draws, by range and number of accounts. */
enum class EfficiencyLayout { FILL_CHARTS, RANKED_LIST, HISTORY_BARS, LEADERBOARD }

internal fun efficiencyLayout(range: EfficiencyRange, accounts: Int): EfficiencyLayout = when {
    range == EfficiencyRange.LAST && accounts <= 2 -> EfficiencyLayout.FILL_CHARTS
    range == EfficiencyRange.LAST -> EfficiencyLayout.RANKED_LIST
    accounts <= 2 -> EfficiencyLayout.HISTORY_BARS
    else -> EfficiencyLayout.LEADERBOARD
}

/** Matches the web mockup's good/mid/bad classes. */
enum class UsedTone { GOOD, MID, BAD }

/** Judged on the rounded percent so the colour agrees with the number shown. */
internal fun usedTone(used: Double): UsedTone {
    val percent = percentOf(used)
    return when {
        percent >= 80 -> UsedTone.GOOD
        percent >= 60 -> UsedTone.MID
        else -> UsedTone.BAD
    }
}

private fun percentOf(fraction: Double): Int = (fraction * 100).roundToInt()

internal fun percentText(fraction: Double): String = "${percentOf(fraction)}%"

private fun fixed(value: Double, decimals: Int): String = String.format(Locale.US, "%.${decimals}f", value)

/** Hero amounts: hundredths for one window, tenths across many. */
internal fun amountText(value: Double, unit: String, lastWindow: Boolean): String =
    "${fixed(value, if (lastWindow) 2 else 1)} $unit"

/**
 * A line under the hero explaining Redline's figure when some accounts have no
 * calibrated allowance (their share is unknown): what it covers, and that "—"
 * means not measured. Null when every account is measured.
 */
internal fun redlineNote(accounts: List<EfficiencyAccount>): String? {
    val measured = accounts.count { it.redline != null }
    return when {
        measured == accounts.size -> null
        measured == 0 -> "— Redline use isn't measured until an account has a calibrated allowance"
        else -> "Redline use measured on $measured of ${accounts.size} accounts; — means not measured yet"
    }
}

/** Redline's share, or "—" when the desktop could not measure it. */
internal fun redlineText(value: Double?, unit: String, lastWindow: Boolean): String =
    if (value == null) "—" else "+${amountText(value, unit, lastWindow)}"

/** Row amounts: as many digits as the size of the number warrants. */
internal fun compactAmountText(value: Double, unit: String): String = when {
    value < 1 -> "${fixed(value, 2)} $unit"
    value < 10 -> "${fixed(value, 1)} $unit"
    else -> "${value.roundToInt()} $unit"
}

/** One bar's three segments, as fractions of the bar that sum to 1. */
data class EfficiencySplit(val you: Double, val redline: Double, val lost: Double)

private fun splitOf(used: Double, redline: Double): EfficiencySplit {
    val u = used.coerceIn(0.0, 1.0)
    val rl = redline.coerceIn(0.0, u)
    return EfficiencySplit(you = u - rl, redline = rl, lost = 1 - u)
}

/** The account's average window: Redline's share is its total over the windows. */
internal fun EfficiencyAccount.split(): EfficiencySplit =
    splitOf(used, if (windows > 0) (redline ?: 0.0) / windows else 0.0)

/** One window's split; an unknown Redline share is 0 here and drawn as unsplit usage. */
internal fun EfficiencyWindow.split(): EfficiencySplit = splitOf(used, redline ?: 0.0)

/** "0.50 wk lost · +0.2 Redline"; Redline is named only when it did something. */
internal fun leaderboardDetail(account: EfficiencyAccount, unit: String): String {
    val lost = "${compactAmountText(account.lost, unit)} lost"
    val redline = account.redline ?: 0.0
    return if (redline >= 0.05) "$lost · +${fixed(redline, 1)} Redline" else lost
}

/** The text alternative for an account's chart or bar. */
internal fun efficiencyDescription(account: EfficiencyAccount): String {
    val split = account.split()
    val redline = if (account.redline == null) "Redline use unknown"
    else "Redline jobs used ${percentText(split.redline)}"
    return "${account.label}: ${percentText(account.used)} used, ${percentText(split.lost)} lost at reset, $redline"
}

/** What one account's detail view shows, in the range on screen. */
data class EfficiencyDetail(
    val account: EfficiencyAccount,
    val period: String,
    val unit: String,
    val range: EfficiencyRange,
    /** One bar per window, oldest first. */
    val history: List<EfficiencyWindow>,
    /** The timeline came from the all-time report (the range is the last window). */
    val historyIsAllTime: Boolean,
    /** The account's all-time average used, to compare the range with; null on "all" or until known. */
    val allTimeUsed: Double?,
)

private fun EfficiencyReport.findAccount(id: String): Pair<EfficiencyGroup, EfficiencyAccount>? =
    groups.firstNotNullOfOrNull { group ->
        group.accounts.firstOrNull { it.providerAccountId == id }?.let { group to it }
    }

/**
 * The detail for account [id], or null when it has no window in [report]'s
 * range. On the last window the timeline is the account's all-time history,
 * since one bar says little; other ranges chart their own windows.
 */
internal fun efficiencyDetail(report: EfficiencyReport, id: String, allTime: EfficiencyReport?): EfficiencyDetail? {
    val (group, account) = report.findAccount(id) ?: return null
    val range = EfficiencyRange.entries.firstOrNull { it.wire == report.range } ?: EfficiencyRange.LAST
    // An all-time report built with the other early-window choice (one left
    // over after a failed refresh) would compare different sets of windows.
    val comparable = allTime?.takeIf { it.excludeEarly == report.excludeEarly }
    val lifetime = if (range == EfficiencyRange.ALL) null else comparable?.findAccount(id)?.second
    val allTimeHistory = lifetime?.history?.takeIf { range == EfficiencyRange.LAST && it.isNotEmpty() }
    return EfficiencyDetail(
        account = account,
        period = group.period,
        unit = group.unit,
        range = range,
        history = allTimeHistory ?: account.history,
        historyIsAllTime = allTimeHistory != null,
        allTimeUsed = lifetime?.used,
    )
}

/** "▲ 5 pts": the range's used against the account's all-time average, in whole points. */
internal fun allTimeDeltaText(used: Double, allTimeUsed: Double): String {
    val delta = ((used - allTimeUsed) * 100).roundToInt()
    return "${if (delta >= 0) "▲" else "▼"} ${kotlin.math.abs(delta)} pts"
}

/** The click label read out for a row that opens an account's detail. */
internal fun openDetailLabel(account: EfficiencyAccount): String = "Open details for ${account.label}"

internal fun instantOf(timestamp: String): Instant = OffsetDateTime.parse(timestamp).toInstant()

/** A point of the fill-up chart: [t] across the window, [you] stacked under [used]. */
data class FillPoint(val t: Double, val used: Double, val you: Double)

/**
 * The last window's cumulative usage, split into you and Redline.
 *
 * Usage never shrinks; Redline is its own running total capped at usage, and
 * the rest is you. A run that finishes after the reading that already counted
 * its tokens moves usage from you to Redline, like the web chart.
 */
internal fun fillSeries(window: EfficiencyWindow): List<FillPoint> {
    if (window.curve.isEmpty()) return emptyList()
    val start = instantOf(window.startedAt).toEpochMilli().toDouble()
    val end = instantOf(window.endedAt).toEpochMilli().toDouble()
    val span = max(1.0, end - start)
    var prevUsed = 0.0
    var prevRl = 0.0
    return window.curve.map { point ->
        val t = ((instantOf(point.at).toEpochMilli() - start) / span).coerceIn(0.0, 1.0)
        val used = max(prevUsed, point.used.coerceIn(0.0, 1.0))
        val rl = min(used, max(prevRl, point.redline))
        prevUsed = used
        prevRl = rl
        FillPoint(t, used, used - rl)
    }
}

/** One window in the history chart, placed on a real time axis (0..1). */
data class HistoryBar(
    val start: Double,
    val end: Double,
    val you: Double,
    val redline: Double,
    val lost: Double,
    val early: Boolean,
    /** False when the window's Redline share is unknown: [you] is total usage, not split. */
    val measured: Boolean = true,
)

internal fun historyBars(history: List<EfficiencyWindow>): List<HistoryBar> {
    if (history.isEmpty()) return emptyList()
    val t0 = instantOf(history.first().startedAt).toEpochMilli().toDouble()
    val t1 = instantOf(history.last().endedAt).toEpochMilli().toDouble()
    val span = max(1.0, t1 - t0)
    return history.map { window ->
        val split = splitOf(window.used, window.redline ?: 0.0)
        HistoryBar(
            start = (instantOf(window.startedAt).toEpochMilli() - t0) / span,
            end = (instantOf(window.endedAt).toEpochMilli() - t0) / span,
            you = split.you,
            redline = split.redline,
            lost = split.lost,
            early = window.isEarly,
            measured = window.redline != null,
        )
    }
}

/** The fill chart's side margins in px, and whether the final-split column fits. */
data class FillMargins(val left: Float, val right: Float, val showSide: Boolean)

/**
 * Margins grow with the font scale so labels aren't cut off. When that
 * would leave the plot under 120dp, the final-split column is dropped (the
 * card's figures already give the split) and the left margin shrinks to keep
 * 120dp where the width allows.
 */
internal fun fillMargins(width: Float, density: Float, textScale: Float): FillMargins {
    val scale = maxOf(1f, textScale)
    val left = 34f * density * scale
    val right = 104f * density * scale
    if (width - left - right >= 120f * density) return FillMargins(left, right, showSide = true)
    val compactRight = minOf(8f * density, width * 0.05f)
    val compactLeft = minOf(left, maxOf(width * 0.12f, width - compactRight - 120f * density))
    return FillMargins(compactLeft, compactRight, showSide = false)
}

enum class FillPart { YOU, REDLINE, TOTAL, LOST }

/** One band of the fill chart's final column, from [v0] to [v1] of the allowance. */
data class FillSegment(val v0: Double, val v1: Double, val label: String, val part: FillPart)

/**
 * The final column's bands, bottom up. Without a measured Redline share the
 * split is unknown, so usage is one "used in total" band, never "used by you".
 */
internal fun fillSegments(window: EfficiencyWindow, finalUsed: Double, finalYou: Double): List<FillSegment> =
    if (window.redline == null) listOf(
        FillSegment(0.0, finalUsed, "used in total", FillPart.TOTAL),
        FillSegment(finalUsed, 1.0, "expired at reset", FillPart.LOST),
    ) else listOf(
        FillSegment(0.0, finalYou, "used by you", FillPart.YOU),
        FillSegment(finalYou, finalUsed, "Redline jobs", FillPart.REDLINE),
        FillSegment(finalUsed, 1.0, "expired at reset", FillPart.LOST),
    )

/** Whether some, or all, of what a legend describes has an unknown Redline share. */
data class LegendMeasure(val unmeasured: Boolean, val noneMeasured: Boolean)

/** A legend for charts drawing these windows; an account's total is unknown if any window is. */
internal fun legendMeasure(windows: List<EfficiencyWindow>): LegendMeasure =
    LegendMeasure(unmeasured = windows.any { it.redline == null }, noneMeasured = windows.all { it.redline == null })

/**
 * The list screen's legend: weekly history charts draw each window, while
 * weekly bars and every monthly row draw account totals.
 */
internal fun listLegendMeasure(weekly: List<EfficiencyAccount>, monthly: List<EfficiencyAccount>, weeklyHistory: Boolean): LegendMeasure {
    val known = (if (weeklyHistory) weekly.flatMap { it.history }.map { it.redline != null } else weekly.map { it.redline != null }) +
        monthly.map { it.redline != null }
    return LegendMeasure(unmeasured = known.any { !it }, noneMeasured = known.none { it })
}

/** Legend keys: the you/Redline split only where some account was measured. */
internal fun legendKeys(early: Boolean, unmeasured: Boolean, noneMeasured: Boolean): List<String> = buildList {
    if (!noneMeasured) { add("Used by you"); add("Used by Redline jobs") }
    if (unmeasured) add("Used (not split)")
    add("Lost at reset")
    if (early) add("Reset came early")
}

/** A month label at fraction [at] along a time axis. */
data class AxisTick(val at: Double, val label: String)

internal fun monthTicks(start: Instant, end: Instant, zone: ZoneId = ZoneId.systemDefault()): List<AxisTick> {
    val span = (end.toEpochMilli() - start.toEpochMilli()).toDouble()
    if (span <= 0) return emptyList()
    val ticks = mutableListOf<AxisTick>()
    var month = start.atZone(zone).toLocalDate().withDayOfMonth(1).plusMonths(1)
    while (true) {
        val at = month.atStartOfDay(zone).toInstant()
        if (!at.isBefore(end)) break
        ticks += AxisTick(
            (at.toEpochMilli() - start.toEpochMilli()) / span,
            month.month.getDisplayName(TextStyle.SHORT, Locale.US),
        )
        month = month.plusMonths(1)
    }
    return ticks
}

/** "Nov 27" for card subtitles. */
internal fun shortDate(timestamp: String, zone: ZoneId = ZoneId.systemDefault()): String {
    val date = instantOf(timestamp).atZone(zone).toLocalDate()
    return "${date.month.getDisplayName(TextStyle.SHORT, Locale.US)} ${date.dayOfMonth}"
}

/**
 * How many day ticks apart the fill-up chart's labels sit: every day for a
 * week, every other on a narrow chart, and about four dates across a month.
 */
internal fun fillLabelEvery(ticks: Int, spanDays: Double, narrow: Boolean): Int = when {
    spanDays > 10 -> max(1, kotlin.math.ceil(ticks / 4.0).toInt())
    narrow && spanDays > 3 -> 2
    else -> 1
}

/**
 * Bottom-axis labels for the fill-up chart, in the phone's time zone: weekday
 * names for a week or longer, and "Dec 2, 5 AM" for a short (early-reset)
 * window so two ticks on one day stay distinct. The last tick is "reset".
 */
internal fun fillAxisLabels(start: Instant, end: Instant, ticks: Int, zone: ZoneId = ZoneId.systemDefault()): List<String> {
    val spanMillis = end.toEpochMilli() - start.toEpochMilli()
    val spanDays = spanMillis / 86_400_000.0
    return (0..ticks).map { i ->
        if (i == ticks) return@map "reset"
        val at = start.plusMillis((spanMillis * i.toDouble() / ticks).toLong()).atZone(zone)
        if (spanDays > 10) "${at.month.getDisplayName(TextStyle.SHORT, Locale.US)} ${at.dayOfMonth}"
        else if (spanDays > 3) at.dayOfWeek.getDisplayName(TextStyle.SHORT, Locale.US)
        else {
            val hour = at.hour % 12
            "${at.month.getDisplayName(TextStyle.SHORT, Locale.US)} ${at.dayOfMonth}, ${if (hour == 0) 12 else hour} ${if (at.hour < 12) "AM" else "PM"}"
        }
    }
}
