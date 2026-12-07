package com.croutoncreations.redline

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextMeasurer
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlin.math.max
import kotlin.math.roundToInt

/**
 * The Efficiency tab: how much of each account's paid allowance was used
 * before it reset, and how much of that Redline's jobs put to work.
 *
 * Matches the approved mobile mockup (docs/design/allowance-efficiency).
 */
@Composable
fun EfficiencyScreen(
    state: EfficiencyUiState,
    onSelectRange: (EfficiencyRange) -> Unit,
    onSetIncludeEarly: (Boolean) -> Unit,
    onRefresh: () -> Unit,
    onOpenAccount: (String) -> Unit = {},
    onCloseAccount: () -> Unit = {},
) {
    val selected = state.selectedAccount
    // System Back leaves the detail for the list before it leaves the tab.
    BackHandler(enabled = selected != null, onBack = onCloseAccount)
    Surface(color = Background, modifier = Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize()) {
            val report = state.report
            val openAccount = selected?.let { id -> detailAccount(state, id) }
            if (selected != null) {
                DetailHeader(openAccount, state, onSetIncludeEarly, onCloseAccount)
            } else {
                EfficiencyHeader(state, onSetIncludeEarly)
            }
            RangeControl(state.range, onSelectRange)
            when {
                state.notSupported -> EfficiencyMessage(
                    "Efficiency needs a newer Redline on your Mac. Update Redline on your Mac to see " +
                        "how much of each allowance was used.",
                    onRetry = onRefresh,
                )
                report == null && state.error != null -> EfficiencyMessage(
                    "Cannot reach Redline. Check that the desktop app is running and on the same network.",
                    onRetry = onRefresh,
                )
                report == null -> EfficiencyLoading()
                selected != null -> EfficiencyDetailBody(state, report, selected, onRefresh, onCloseAccount)
                else -> EfficiencyBody(state, report, onRefresh, onOpenAccount)
            }
        }
    }
}

@Composable
private fun EfficiencyHeader(state: EfficiencyUiState, onSetIncludeEarly: (Boolean) -> Unit) {
    Row(
        Modifier.fillMaxWidth().padding(start = 18.dp, end = 10.dp, top = 12.dp),
        verticalAlignment = Alignment.Bottom,
    ) {
        Column(Modifier.weight(1f)) {
            Eyebrow("Efficiency", Accent)
            Text(
                state.reportRange.title,
                color = TextPrimary,
                fontSize = 22.sp,
                fontWeight = FontWeight.Bold,
                modifier = Modifier.semantics { heading() },
            )
        }
        EarlyToggle(state.includeEarly, onSetIncludeEarly)
    }
}

/** A compact switch; the whole row is the touch target. */
@Composable
private fun EarlyToggle(on: Boolean, onChange: (Boolean) -> Unit) {
    Row(
        Modifier
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(8.dp))
            .toggleable(value = on, role = Role.Switch, onValueChange = onChange)
            .semantics { contentDescription = "Include early resets" }
            .padding(horizontal = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            Modifier
                .size(width = 28.dp, height = 16.dp)
                .clip(RoundedCornerShape(9.dp))
                .background(if (on) AccentSoft else Track),
        ) {
            Box(
                Modifier
                    .padding(2.dp)
                    .size(12.dp)
                    .align(if (on) Alignment.CenterEnd else Alignment.CenterStart)
                    .clip(CircleShape)
                    .background(if (on) Accent else TextMuted),
            )
        }
        Spacer(Modifier.width(7.dp))
        Text("Early resets", color = Color(0xFFB2B7BA), fontSize = 12.sp)
    }
}

@Composable
private fun RangeControl(selected: EfficiencyRange, onSelect: (EfficiencyRange) -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = 14.dp, vertical = 4.dp)
            .clip(RoundedCornerShape(8.dp))
            .background(Color(0xFF111519))
            .border(1.dp, Line, RoundedCornerShape(8.dp))
            .padding(2.dp)
            .selectableGroup(),
    ) {
        EfficiencyRange.entries.forEach { range ->
            val on = range == selected
            Box(
                Modifier
                    .weight(1f)
                    .height(48.dp)
                    .clip(RoundedCornerShape(6.dp))
                    .background(if (on) Color(0xFF2A181A) else Color.Transparent)
                    .selectable(selected = on, role = Role.Tab, onClick = { onSelect(range) })
                    .semantics { contentDescription = range.description },
                contentAlignment = Alignment.Center,
            ) {
                Text(range.short, color = if (on) Color(0xFFFF8C86) else TextMuted, fontSize = 12.sp)
            }
        }
    }
}

@Composable
private fun EfficiencyLoading() {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            CircularProgressIndicator(color = Accent)
            Spacer(Modifier.height(14.dp))
            Text("Measuring every window\u2026", color = TextMuted, fontSize = 13.sp)
        }
    }
}

@Composable
private fun EfficiencyMessage(message: String, onRetry: () -> Unit) {
    Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            Text(message, color = TextMuted, fontSize = 14.sp)
            Spacer(Modifier.height(16.dp))
            Text(
                "Tap to retry",
                color = Accent,
                fontSize = 14.sp,
                modifier = Modifier
                    .clip(RoundedCornerShape(8.dp))
                    .background(Panel)
                    .clickable(role = Role.Button, onClick = onRetry)
                    .padding(horizontal = 16.dp, vertical = 10.dp)
                    .semantics { contentDescription = "Retry loading efficiency" },
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun EfficiencyBody(
    state: EfficiencyUiState,
    report: EfficiencyReport,
    onRefresh: () -> Unit,
    onOpenAccount: (String) -> Unit,
) {
    // Laid out for the range the data was built for, so a range tap never
    // draws last-window data as history while the new range loads.
    val range = state.reportRange
    val lastWindow = range == EfficiencyRange.LAST
    PullToRefreshBox(isRefreshing = state.refreshing, onRefresh = onRefresh, modifier = Modifier.fillMaxSize()) {
        LazyColumn(
            Modifier.fillMaxSize(),
            contentPadding = PaddingValues(start = 14.dp, end = 14.dp, top = 4.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            state.error?.let { error ->
                item(key = "error") {
                    Text("Couldn't refresh: $error", color = Warn, fontSize = 12.sp)
                }
            }
            if (report.isEmpty) {
                item(key = "empty") {
                    Text(
                        "No completed windows yet. Once an account's allowance resets, this shows how much " +
                            "of it was used before it expired.",
                        color = TextMuted,
                        fontSize = 14.sp,
                        modifier = Modifier.padding(vertical = 40.dp, horizontal = 10.dp),
                    )
                }
                return@LazyColumn
            }
            report.weekly?.let { weekly ->
                item(key = "hero") { Hero(weekly, lastWindow) }
                weeklyItems(weekly, range, onOpenAccount)
            }
            report.monthly?.let { monthly -> monthlyItems(monthly, state.reportRange, onOpenAccount) }
            item(key = "legend") {
                // Bars and fill charts follow each account; history charts follow their windows.
                val accounts = report.groups.flatMap { it.accounts }
                val usesHistory = report.weekly?.let { efficiencyLayout(range, it.accounts.size) == EfficiencyLayout.HISTORY_BARS } == true
                Legend(
                    early = !lastWindow && state.includeEarly,
                    measure = if (usesHistory) legendMeasure(accounts.flatMap { it.history }) else legendMeasureOfAccounts(accounts),
                )
            }
        }
    }
}

/** The open account, from the report or else the all-time one; null when neither has it. */
/** The unit ("wk" or "mo") of the group an account is reported in. */
private fun unitOf(state: EfficiencyUiState, account: EfficiencyAccount?): String =
    sequenceOf(state.report, state.allTime).filterNotNull()
        .flatMap { it.groups.asSequence() }
        .firstOrNull { group -> group.accounts.any { it.providerAccountId == account?.providerAccountId } }
        ?.unit ?: "wk"

private fun detailAccount(state: EfficiencyUiState, id: String): EfficiencyAccount? =
    sequenceOf(state.report, state.allTime).filterNotNull()
        .flatMap { report -> report.groups.asSequence().flatMap { it.accounts.asSequence() } }
        .firstOrNull { it.providerAccountId == id }

/** "‹ All accounts" over the account's name, keeping the early-reset switch. */
@Composable
private fun DetailHeader(
    account: EfficiencyAccount?,
    state: EfficiencyUiState,
    onSetIncludeEarly: (Boolean) -> Unit,
    onBack: () -> Unit,
) {
    Column(Modifier.fillMaxWidth().padding(start = 6.dp, end = 10.dp, top = 4.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Row(
                Modifier
                    .heightIn(min = 48.dp)
                    .clip(RoundedCornerShape(8.dp))
                    .clickable(role = Role.Button, onClickLabel = "Back to all accounts", onClick = onBack)
                    .padding(horizontal = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text("\u2190", color = Accent, fontSize = 16.sp, fontWeight = FontWeight.Bold)
                Spacer(Modifier.width(6.dp))
                Text("All accounts", color = Accent, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
            }
            Spacer(Modifier.weight(1f))
            EarlyToggle(state.includeEarly, onSetIncludeEarly)
        }
        Row(Modifier.padding(start = 12.dp, top = 2.dp), verticalAlignment = Alignment.CenterVertically) {
            if (account != null) {
                ProviderBadge(account.provider, 34.dp)
                Spacer(Modifier.width(10.dp))
            }
            Column {
                Eyebrow(
                    listOfNotNull(account?.let { providerDisplayName(it.provider) }, state.reportRange.titleFor(unitOf(state, account))).joinToString(" · "),
                    Accent,
                )
                Text(
                    account?.label ?: "Account",
                    color = TextPrimary,
                    fontSize = 22.sp,
                    fontWeight = FontWeight.Bold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.semantics { heading() },
                )
            }
        }
    }
}

/**
 * One account's detail: the single-account design (hero, last window's
 * fill-up chart, history timeline) for whichever row was tapped.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun EfficiencyDetailBody(
    state: EfficiencyUiState,
    report: EfficiencyReport,
    id: String,
    onRefresh: () -> Unit,
    onBack: () -> Unit,
) {
    val detail = efficiencyDetail(report, id, state.allTime)
    PullToRefreshBox(isRefreshing = state.refreshing, onRefresh = onRefresh, modifier = Modifier.fillMaxSize()) {
        LazyColumn(
            Modifier.fillMaxSize(),
            contentPadding = PaddingValues(start = 14.dp, end = 14.dp, top = 4.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            state.error?.let { error ->
                item(key = "error") { Text("Couldn't refresh: $error", color = Warn, fontSize = 12.sp) }
            }
            if (detail == null) {
                item(key = "missing") {
                    val missing = detailAccount(state, id)
                    DetailMissing(missing?.label, state.reportRange, unitOf(state, missing), onBack)
                }
                return@LazyColumn
            }
            item(key = "detail-hero") { DetailHero(detail) }
            detail.account.lastWindow?.let { window ->
                item(key = "detail-fill") { DetailFillPanel(detail, window) }
            }
            item(key = "detail-history") { DetailHistoryPanel(detail, state.allTimeLoading) }
            item(key = "legend") {
                // The detail draws the last window's fill chart and every window in its history.
                val lastWindow = listOfNotNull(detail.account.lastWindow)
                Legend(early = detail.history.any { it.isEarly }, measure = legendMeasure(lastWindow + detail.history))
            }
        }
    }
}

@Composable
private fun DetailMissing(label: String?, range: EfficiencyRange, unit: String, onBack: () -> Unit) {
    Column(
        Modifier.fillMaxWidth().padding(vertical = 40.dp, horizontal = 10.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text(
            "${label ?: "This account"} has no completed window in ${range.titleFor(unit).replaceFirstChar { it.lowercase() }}. " +
                if (range == EfficiencyRange.ALL) "Go back to every account."
                else "Pick a longer range, or go back to every account.",
            color = TextMuted,
            fontSize = 14.sp,
        )
        Spacer(Modifier.height(16.dp))
        Text(
            "\u2190 All accounts",
            color = Accent,
            fontSize = 14.sp,
            modifier = Modifier
                .heightIn(min = 48.dp)
                .clip(RoundedCornerShape(8.dp))
                .background(Panel)
                .clickable(role = Role.Button, onClick = onBack)
                .padding(horizontal = 16.dp, vertical = 14.dp),
        )
    }
}

@Composable
private fun DetailHero(detail: EfficiencyDetail) {
    val account = detail.account
    val lastWindow = detail.range == EfficiencyRange.LAST
    val unit = detail.unit
    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(13.dp))
            .background(Brush.linearGradient(listOf(Color(0xFF16241E), Color(0xFF141A17))))
            .border(1.dp, Color(0xFF2B4A3B), RoundedCornerShape(13.dp))
            .padding(16.dp)
            .semantics(mergeDescendants = true) {},
    ) {
        Eyebrow("${if (detail.period == "monthly") "Monthly" else "Weekly"} allowance used", Good)
        Row(verticalAlignment = Alignment.Bottom) {
            Text(
                percentText(account.used),
                color = toneColor(account.used),
                fontSize = 34.sp,
                fontFamily = FontFamily.Monospace,
                fontWeight = FontWeight.SemiBold,
            )
            Spacer(Modifier.width(8.dp))
            val scope = if (lastWindow) account.lastWindow?.let { "window ended ${shortDate(it.endedAt)}" }
            else "average of ${account.windows} ${if (account.windows == 1) "window" else "windows"}"
            scope?.let { Text(it, color = TextMuted, fontSize = 11.sp, modifier = Modifier.padding(bottom = 8.dp)) }
        }
        Spacer(Modifier.height(10.dp))
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            HeroStat("Lost", amountText(account.lost, unit, lastWindow), LostText)
            HeroStat("Redline used", redlineText(account.redline, unit, lastWindow), if (account.redline == null) TextMuted else Good)
            when {
                detail.range == EfficiencyRange.ALL -> HeroStat("Windows", account.windows.toString(), TextPrimary, end = true)
                detail.allTimeUsed != null -> HeroStat("Vs. all time", allTimeDeltaText(account.used, detail.allTimeUsed), TextPrimary, end = true)
                else -> HeroStat("Vs. all time", "\u2014", TextMuted, end = true)
            }
        }
        val notes = listOfNotNull(
            detail.allTimeUsed?.let { "All-time average is ${percentText(it)} used" },
            if (account.redline == null) "— Redline use isn't measured until this account has a calibrated allowance" else null,
            if (account.earlyWindows > 0) "${account.earlyWindows} ${if (account.earlyWindows == 1) "window" else "windows"} ended by an early reset" else null,
        )
        notes.forEach { note ->
            Spacer(Modifier.height(6.dp))
            Text(note, color = TextMuted, fontSize = 11.sp, lineHeight = 15.sp)
        }
    }
}

@Composable
private fun DetailFillPanel(detail: EfficiencyDetail, window: EfficiencyWindow) {
    Panel {
        Row(verticalAlignment = Alignment.Bottom) {
            SectionTitle("Last window", Modifier.weight(1f))
            Text(
                "${shortDate(window.startedAt)} – ${shortDate(window.endedAt)}${if (window.isEarly) " · early" else ""}",
                color = TextMuted,
                fontSize = 10.sp,
                fontFamily = FontFamily.Monospace,
                modifier = Modifier.padding(bottom = 4.dp),
            )
        }
        Spacer(Modifier.height(6.dp))
        FillChart(
            window,
            detail.period,
            Modifier
                .fillMaxWidth()
                .height(210.dp)
                .clearAndSetSemantics {
                    contentDescription = "Last window, ${shortDate(window.startedAt)} to ${shortDate(window.endedAt)}: " +
                        "${percentText(window.used)} used, ${percentText(window.split().lost)} lost at reset, " +
                        if (window.redline == null) "Redline use unknown" else "Redline jobs used ${percentText(window.split().redline)}"
                },
        )
    }
}

@Composable
private fun DetailHistoryPanel(detail: EfficiencyDetail, allTimeLoading: Boolean) {
    val history = detail.history
    val early = history.count { it.isEarly }
    val title = when {
        detail.historyIsAllTime -> "Every window · all time"
        detail.range == EfficiencyRange.LAST -> "Every window"
        else -> "Every window · ${detail.range.titleFor(detail.unit).replaceFirstChar { it.lowercase() }}"
    }
    Panel {
        Row(verticalAlignment = Alignment.Bottom) {
            SectionTitle(title, Modifier.weight(1f))
            Text(
                "${history.size} ${if (history.size == 1) "window" else "windows"}${if (early > 0) " · $early early" else ""}",
                color = TextMuted,
                fontSize = 10.sp,
                fontFamily = FontFamily.Monospace,
                modifier = Modifier.padding(bottom = 4.dp),
            )
        }
        if (detail.range == EfficiencyRange.LAST && !detail.historyIsAllTime) {
            Text(
                if (allTimeLoading) "Loading every window\u2026" else "Only the last window is available right now.",
                color = TextMuted,
                fontSize = 11.sp,
            )
        }
        Spacer(Modifier.height(8.dp))
        HistoryChart(
            history,
            Modifier
                .fillMaxWidth()
                .height(169.dp)
                .clearAndSetSemantics {
                    val used = if (history.isEmpty()) 0.0 else history.sumOf { it.used } / history.size
                    contentDescription = "$title: ${history.size} windows averaging ${percentText(used)} used" +
                        if (early > 0) ", $early ended by an early reset" else ""
                },
        )
    }
}

/**
 * A list row that opens the account's detail: full width, at least 48dp
 * tall, with a ripple clipped to the row.
 */
private fun Modifier.openableRow(account: EfficiencyAccount, onClick: () -> Unit): Modifier =
    fillMaxWidth()
        .heightIn(min = 48.dp)
        .clip(RoundedCornerShape(8.dp))
        .clickable(role = Role.Button, onClickLabel = openDetailLabel(account), onClick = onClick)

/** The trailing "›" that marks a row as opening something. */
@Composable
private fun Chevron() {
    Text("\u203A", color = TextMuted, fontSize = 20.sp, modifier = Modifier.padding(start = 6.dp))
}

@Composable
private fun Hero(group: EfficiencyGroup, lastWindow: Boolean) {
    val totals = group.totals
    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(13.dp))
            .background(Brush.linearGradient(listOf(Color(0xFF16241E), Color(0xFF141A17))))
            .border(1.dp, Color(0xFF2B4A3B), RoundedCornerShape(13.dp))
            .padding(16.dp)
            .semantics(mergeDescendants = true) {},
    ) {
        Eyebrow("Weekly allowance used", Good)
        Text(percentText(totals.used), color = Good, fontSize = 34.sp, fontFamily = FontFamily.Monospace, fontWeight = FontWeight.SemiBold)
        Spacer(Modifier.height(10.dp))
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            HeroStat("Lost", amountText(totals.lost, group.unit, lastWindow), LostText)
            HeroStat("Redline used", redlineText(totals.redline, group.unit, lastWindow), if (totals.redline == null) TextMuted else Good)
            HeroStat(
                if (lastWindow) "Accounts" else "Windows",
                if (lastWindow) group.accounts.size.toString() else totals.windows.toString(),
                TextPrimary,
                end = true,
            )
        }
        redlineNote(group.accounts)?.let { note ->
            Spacer(Modifier.height(8.dp))
            Text(note, color = TextMuted, fontSize = 11.sp, lineHeight = 15.sp)
        }
    }
}

@Composable
private fun HeroStat(label: String, value: String, color: Color, end: Boolean = false) {
    Column(horizontalAlignment = if (end) Alignment.End else Alignment.Start) {
        Eyebrow(label, TextMuted, size = 8.sp)
        Text(value, color = color, fontSize = 16.sp, fontFamily = FontFamily.Monospace, fontWeight = FontWeight.SemiBold)
    }
}

@Composable
private fun Eyebrow(text: String, color: Color, size: TextUnit = 10.sp) {
    Text(
        text.uppercase(),
        color = color,
        fontSize = size,
        fontFamily = FontFamily.Monospace,
        fontWeight = FontWeight.SemiBold,
        letterSpacing = 1.5.sp,
    )
}

private fun LazyListScope.weeklyItems(group: EfficiencyGroup, range: EfficiencyRange, onOpen: (String) -> Unit) {
    val accounts = group.accounts
    when (efficiencyLayout(range, accounts.size)) {
        EfficiencyLayout.FILL_CHARTS -> accounts.forEach { account ->
            item(key = "fill-${account.providerAccountId}") {
                FillCard(account, period = group.period, height = if (accounts.size == 1) 210.dp else 170.dp) { onOpen(account.providerAccountId) }
            }
        }
        EfficiencyLayout.HISTORY_BARS -> accounts.forEach { account ->
            item(key = "history-${account.providerAccountId}") {
                HistoryCard(account, group.unit, height = if (accounts.size == 1) 150.dp else 110.dp) { onOpen(account.providerAccountId) }
            }
        }
        EfficiencyLayout.RANKED_LIST -> item(key = "ranked") {
            Panel {
                SectionTitle("Ranked by allowance used")
                accounts.forEachIndexed { index, account ->
                    if (index > 0) RowDivider()
                    RankedRow(index + 1, account) { onOpen(account.providerAccountId) }
                }
            }
        }
        EfficiencyLayout.LEADERBOARD -> item(key = "leaderboard") {
            Panel {
                Row(verticalAlignment = Alignment.Bottom) {
                    SectionTitle("Leaderboard", Modifier.weight(1f))
                    Text("avg used", color = TextMuted, fontSize = 10.sp, fontFamily = FontFamily.Monospace)
                }
                accounts.forEachIndexed { index, account ->
                    if (index > 0) RowDivider()
                    LeaderRow(index + 1, account, leaderboardDetail(account, group.unit)) { onOpen(account.providerAccountId) }
                }
            }
        }
    }
}

private fun LazyListScope.monthlyItems(group: EfficiencyGroup, range: EfficiencyRange, onOpen: (String) -> Unit) {
    val lastWindow = range == EfficiencyRange.LAST
    item(key = "monthly-title") {
        Row(Modifier.fillMaxWidth().padding(top = 6.dp, start = 2.dp, end = 2.dp), verticalAlignment = Alignment.Bottom) {
            Text(
                if (lastWindow) "Monthly quotas" else "Monthly quotas · ${range.titleFor("mo").replaceFirstChar { it.lowercase() }}",
                color = TextPrimary,
                fontSize = 14.sp,
                fontWeight = FontWeight.Bold,
                modifier = Modifier.weight(1f).semantics { heading() },
            )
            Text("not in weekly totals", color = TextMuted, fontSize = 10.sp)
        }
    }
    item(key = "monthly") {
        Panel {
            group.accounts.forEachIndexed { index, account ->
                if (index > 0) RowDivider()
                val lost = "${compactAmountText(account.lost, group.unit)} lost"
                val ended = account.lastWindow?.endedAt ?: account.history.lastOrNull()?.endedAt
                val detail = when {
                    lastWindow && ended != null -> "ended ${shortDate(ended)} · $lost"
                    else -> "${account.windows} ${if (account.windows == 1) "month" else "months"} · $lost"
                }
                LeaderRow(rank = null, account = account, detail = detail) { onOpen(account.providerAccountId) }
            }
        }
    }
}

@Composable
private fun Panel(content: @Composable () -> Unit) {
    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(13.dp))
            .background(Panel)
            .border(1.dp, Line, RoundedCornerShape(13.dp))
            .padding(14.dp),
    ) { content() }
}

@Composable
private fun SectionTitle(text: String, modifier: Modifier = Modifier) {
    Text(
        text,
        color = TextPrimary,
        fontSize = 14.sp,
        fontWeight = FontWeight.Bold,
        modifier = modifier.padding(bottom = 4.dp).semantics { heading() },
    )
}

@Composable
private fun RowDivider() = HorizontalDivider(color = Line.copy(alpha = 0.6f), thickness = 1.dp)

/** A provider badge; the app ships no provider artwork, so a tinted initial. */
@Composable
private fun ProviderBadge(provider: String, size: Dp = 26.dp) {
    val (glyph, tint) = when (provider) {
        "claude" -> "\u2733" to Color(0xFFD97757)
        "codex" -> ">_" to TextPrimary
        else -> provider.take(1).uppercase() to TextPrimary
    }
    Box(
        Modifier.size(size).clip(RoundedCornerShape(8.dp)).background(Color(0xFF252A2F)),
        contentAlignment = Alignment.Center,
    ) {
        Text(glyph, color = tint, fontSize = 12.sp, fontWeight = FontWeight.Bold, fontFamily = FontFamily.Monospace)
    }
}

private fun toneColor(used: Double): Color = when (usedTone(used)) {
    UsedTone.GOOD -> Good
    UsedTone.MID -> Warn
    UsedTone.BAD -> LostText
}

@Composable
private fun UsedFigure(used: Double, size: TextUnit, caption: String? = "used") {
    Column(horizontalAlignment = Alignment.End) {
        Text(percentText(used), color = toneColor(used), fontSize = size, fontFamily = FontFamily.Monospace, fontWeight = FontWeight.SemiBold)
        caption?.let { Text(it, color = TextMuted, fontSize = 10.sp) }
    }
}

@Composable
private fun AccountHeading(account: EfficiencyAccount, subtitle: String, modifier: Modifier = Modifier) {
    Row(modifier, verticalAlignment = Alignment.CenterVertically) {
        ProviderBadge(account.provider, 30.dp)
        Spacer(Modifier.width(10.dp))
        Column {
            Text(account.label, color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(subtitle, color = TextMuted, fontSize = 10.sp, fontFamily = FontFamily.Monospace)
        }
    }
}

@Composable
private fun FillCard(account: EfficiencyAccount, period: String, height: Dp, onOpen: () -> Unit) {
    val window = account.lastWindow
    Panel {
        Row(Modifier.openableRow(account, onOpen), verticalAlignment = Alignment.CenterVertically) {
            val subtitle = window?.let {
                "${shortDate(it.startedAt)} – ${shortDate(it.endedAt)}${if (it.isEarly) " · early" else ""}"
            } ?: "${account.windows} windows"
            AccountHeading(account, subtitle, Modifier.weight(1f))
            UsedFigure(account.used, 20.sp)
            Chevron()
        }
        if (window != null) {
            Spacer(Modifier.height(8.dp))
            FillChart(
                window,
                period,
                Modifier
                    .fillMaxWidth()
                    .height(height)
                    .clearAndSetSemantics { contentDescription = efficiencyDescription(account) },
            )
        }
    }
}

@Composable
private fun HistoryCard(account: EfficiencyAccount, unit: String, height: Dp, onOpen: () -> Unit) {
    Panel {
        Row(Modifier.openableRow(account, onOpen), verticalAlignment = Alignment.CenterVertically) {
            val windows = "${account.windows} ${if (account.windows == 1) "window" else "windows"}"
            AccountHeading(account, "$windows · ${amountText(account.lost, unit, lastWindow = false)} lost", Modifier.weight(1f))
            UsedFigure(account.used, 20.sp)
            Chevron()
        }
        Spacer(Modifier.height(10.dp))
        HistoryChart(
            account.history,
            Modifier
                .fillMaxWidth()
                .height(height + 19.dp)
                .clearAndSetSemantics {
                    contentDescription = "${efficiencyDescription(account)}, over ${account.windows} windows" +
                        if (account.earlyWindows > 0) ", ${account.earlyWindows} ended by an early reset" else ""
                },
        )
    }
}

@Composable
private fun RankedRow(rank: Int, account: EfficiencyAccount, onClick: () -> Unit) {
    Row(
        Modifier
            .openableRow(account, onClick)
            .padding(vertical = 11.dp)
            .clearAndSetSemantics {
                contentDescription = "$rank. ${efficiencyDescription(account)}"
                onClick(label = openDetailLabel(account)) { onClick(); true }
            },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text("$rank", color = TextMuted, fontSize = 11.sp, fontFamily = FontFamily.Monospace, modifier = Modifier.width(18.dp))
        ProviderBadge(account.provider)
        Spacer(Modifier.width(9.dp))
        Column(Modifier.weight(1f)) {
            Text(account.label, color = TextPrimary, fontSize = 12.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Spacer(Modifier.height(6.dp))
            StackBar(account.split(), 7.dp, measured = account.redline != null)
        }
        Spacer(Modifier.width(9.dp))
        UsedFigure(account.used, 14.sp, caption = null)
        Chevron()
    }
}

@Composable
private fun LeaderRow(rank: Int?, account: EfficiencyAccount, detail: String, onClick: () -> Unit) {
    Column(
        Modifier
            .openableRow(account, onClick)
            .padding(vertical = 12.dp)
            .clearAndSetSemantics {
                contentDescription = (rank?.let { "$it. " } ?: "") + efficiencyDescription(account) + ". $detail"
                onClick(label = openDetailLabel(account)) { onClick(); true }
            },
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.width(18.dp)) {
                rank?.let { Text("$it", color = TextMuted, fontSize = 11.sp, fontFamily = FontFamily.Monospace) }
            }
            ProviderBadge(account.provider)
            Spacer(Modifier.width(9.dp))
            Column(Modifier.weight(1f)) {
                Text(account.label, color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(
                    buildAnnotatedString {
                        val split = detail.indexOf(" · +")
                        if (split < 0) append(detail) else {
                            append(detail.substring(0, split + 3))
                            withStyle(SpanStyle(color = Good)) { append(detail.substring(split + 3)) }
                        }
                    },
                    color = TextMuted,
                    fontSize = 10.sp,
                    fontFamily = FontFamily.Monospace,
                )
            }
            Spacer(Modifier.width(9.dp))
            UsedFigure(account.used, 17.sp, caption = null)
            Chevron()
        }
        Spacer(Modifier.height(9.dp))
        StackBar(account.split(), 8.dp, Modifier.padding(start = 53.dp, end = 18.dp), measured = account.redline != null)
    }
}

/** One horizontal bar: you, Redline, then hatched lost; unmeasured usage is one grey band, not split. */
@Composable
private fun StackBar(split: EfficiencySplit, height: Dp, modifier: Modifier = Modifier, measured: Boolean = true) {
    Canvas(
        modifier
            .fillMaxWidth()
            .height(height)
            .clip(RoundedCornerShape(height / 2))
            .background(Track),
    ) {
        val w = size.width
        val you = (w * split.you).toFloat()
        val rl = (w * split.redline).toFloat()
        drawRect(if (measured) UsedByYou else UsedTotal, size = Size(you, size.height))
        drawRect(Good, topLeft = Offset(you, 0f), size = Size(rl, size.height))
        drawHatch(Offset(you + rl, 0f), Size(w - you - rl, size.height), stripe = 4.dp.toPx())
    }
}

/** Diagonal red stripes: allowance that expired at the reset. */
private fun DrawScope.drawHatch(topLeft: Offset, size: Size, stripe: Float = 3.dp.toPx()) {
    if (size.width <= 0f || size.height <= 0f) return
    drawRect(LostHatchDark, topLeft, size)
    clipRect(topLeft.x, topLeft.y, topLeft.x + size.width, topLeft.y + size.height) {
        var x = topLeft.x - size.height
        while (x < topLeft.x + size.width) {
            drawLine(
                Danger,
                start = Offset(x, topLeft.y + size.height),
                end = Offset(x + size.height, topLeft.y),
                strokeWidth = stripe / 1.414f,
            )
            x += stripe * 2
        }
    }
}

private val axisStyle = TextStyle(color = TextMuted, fontSize = 9.sp, fontFamily = FontFamily.Monospace)

private fun DrawScope.text(
    measurer: TextMeasurer,
    value: String,
    x: Float,
    y: Float,
    style: TextStyle,
    align: Float = 0f,
) {
    val layout = measurer.measure(value, style)
    drawText(layout, topLeft = Offset(x - layout.size.width * align, y - layout.size.height / 2f))
}

/**
 * The fill-up chart: the window's allowance filling from 0 toward the dashed
 * 100% line, you in blue under Redline in green. The gap left at the reset is
 * labelled, and the right-hand column shows the final split.
 */
@Composable
private fun FillChart(window: EfficiencyWindow, period: String, modifier: Modifier) {
    val measurer = rememberTextMeasurer()
    val points = fillSeries(window)
    Canvas(modifier) {
        // Chart text is in sp; grow the margins with the user's font size so
        // labels like "expired at reset" are not cut off at large scales.
        val textScale = maxOf(1f, fontScale)
        val margins = fillMargins(size.width, density, textScale)
        val left = margins.left
        val right = margins.right
        val top = 14.dp.toPx()
        val bottom = 22.dp.toPx()
        val cw = size.width - left - right
        val ch = size.height - top - bottom
        if (cw <= 0f || ch <= 0f) return@Canvas
        fun x(t: Double) = left + (t * cw).toFloat()
        fun y(v: Double) = top + ((1 - v) * ch).toFloat()

        // Day grid and labels along the bottom.
        val start = instantOf(window.startedAt)
        val end = instantOf(window.endedAt)
        val spanDays = (end.toEpochMilli() - start.toEpochMilli()) / 86_400_000.0
        val ticks = if (spanDays > 3) spanDays.roundToInt() else 2
        val every = fillLabelEvery(ticks, spanDays, narrow = cw < 300.dp.toPx())
        val axisLabels = fillAxisLabels(start, end, ticks)
        for (i in 0..ticks) {
            val t = i.toDouble() / ticks
            drawLine(Color(0xFF20262B), Offset(x(t), top), Offset(x(t), top + ch), strokeWidth = 1f)
            val showLabel = i == ticks || (i % every == 0 && ticks - i >= every)
            if (!showLabel) continue
            text(measurer, axisLabels[i], x(t), size.height - 8.dp.toPx(), axisStyle, align = if (i == 0) 0f else if (i == ticks) 1f else 0.5f)
        }
        listOf(0.0, 0.5, 1.0).forEach { v ->
            text(measurer, "${(v * 100).roundToInt()}%", left - 6.dp.toPx(), y(v), axisStyle, align = 1f)
        }

        // The full allowance the window could have used.
        drawLine(
            LostText.copy(alpha = 0.7f), Offset(left, y(1.0)), Offset(left + cw, y(1.0)),
            strokeWidth = 1.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(4.dp.toPx(), 3.dp.toPx())),
        )
        text(
            measurer, "100% of ${if (period == "monthly") "monthly" else "weekly"} allowance",
            left + 4.dp.toPx(), y(1.0) - 7.dp.toPx(), axisStyle.copy(color = LostText.copy(alpha = 0.85f)),
        )

        if (points.isNotEmpty()) {
            fun area(upper: (FillPoint) -> Double, lower: (FillPoint) -> Double) = Path().apply {
                points.forEachIndexed { i, p -> if (i == 0) moveTo(x(p.t), y(upper(p))) else lineTo(x(p.t), y(upper(p))) }
                points.asReversed().forEach { p -> lineTo(x(p.t), y(lower(p))) }
                close()
            }
            if (window.redline == null) {
                drawPath(area({ it.used }, { 0.0 }), UsedTotal.copy(alpha = 0.9f))
            } else {
                drawPath(area({ it.you }, { 0.0 }), UsedByYou.copy(alpha = 0.9f))
                drawPath(area({ it.used }, { it.you }), Good)
            }
        }

        val finalUsed = points.lastOrNull()?.used ?: window.used
        val finalYou = points.lastOrNull()?.you ?: window.split().you
        val unused = 1 - finalUsed
        val gapX = x(1.0)
        drawRect(Danger, Offset(gapX - 1.dp.toPx(), y(1.0)), Size(2.dp.toPx(), y(finalUsed) - y(1.0)))
        if (unused > 0.08) {
            text(
                measurer, "${percentText(unused)} never used \u2198", gapX - 8.dp.toPx(), (y(1.0) + y(finalUsed)) / 2,
                TextStyle(color = LostText, fontSize = 11.sp, fontWeight = FontWeight.SemiBold, fontFamily = FontFamily.Monospace),
                align = 1f,
            )
        }

        // The final split, bottom up, with labels nudged apart when small.
        if (!margins.showSide) return@Canvas
        val bx = left + cw + 10.dp.toPx()
        val bw = 14.dp.toPx()
        val segments = fillSegments(window, finalUsed, finalYou)
        segments.forEach { seg ->
            val at = Offset(bx, y(seg.v1))
            val extent = Size(bw, y(seg.v0) - y(seg.v1))
            when (seg.part) {
                FillPart.YOU -> drawRect(UsedByYou, at, extent)
                FillPart.REDLINE -> drawRect(Good, at, extent)
                FillPart.TOTAL -> drawRect(UsedTotal, at, extent)
                FillPart.LOST -> drawHatch(at, extent)
            }
        }
        val gap = 24.dp.toPx() * textScale
        var floor = Float.MAX_VALUE
        segments.forEach { seg ->
            val color = when (seg.part) {
                FillPart.YOU -> UsedByYouText
                FillPart.REDLINE -> Good
                FillPart.TOTAL -> TextMuted
                FillPart.LOST -> LostText
            }
            if (seg.v1 - seg.v0 <= 0.015) return@forEach
            val mid = minOf((y(seg.v0) + y(seg.v1)) / 2, floor - gap)
            floor = mid
            val lx = bx + bw + 7.dp.toPx()
            text(measurer, percentText(seg.v1 - seg.v0), lx, mid - 5.dp.toPx() * textScale,
                TextStyle(color = color, fontSize = 11.sp, fontWeight = FontWeight.SemiBold, fontFamily = FontFamily.Monospace))
            text(measurer, seg.label, lx, mid + 7.dp.toPx() * textScale, TextStyle(color = TextMuted, fontSize = 8.5.sp))
        }
    }
}

/** One bar per window on a real time axis; early resets get an amber tick. */
@Composable
private fun HistoryChart(history: List<EfficiencyWindow>, modifier: Modifier) {
    val measurer = rememberTextMeasurer()
    val bars = historyBars(history)
    val ticks = if (history.isEmpty()) emptyList()
    else monthTicks(instantOf(history.first().startedAt), instantOf(history.last().endedAt))
    Canvas(modifier) {
        val tickRoom = 3.dp.toPx()
        val labels = 16.dp.toPx()
        val ch = size.height - tickRoom - labels
        val w = size.width
        if (ch <= 0f) return@Canvas
        bars.forEach { bar ->
            val x0 = (bar.start * w).toFloat()
            val span = ((bar.end - bar.start) * w).toFloat()
            val bw = max(1.5f, span - if (span > 8f) 2f else 0.6f)
            val youH = (ch * bar.you).toFloat()
            val rlH = (ch * bar.redline).toFloat()
            val bottom = tickRoom + ch
            drawRect(if (bar.measured) UsedByYou else UsedTotal, Offset(x0, bottom - youH), Size(bw, youH))
            drawRect(Good, Offset(x0, bottom - youH - rlH), Size(bw, rlH))
            drawHatch(Offset(x0, tickRoom), Size(bw, (ch * bar.lost).toFloat()))
            if (bar.early) drawRect(Warn, Offset(x0, 0f), Size(bw, 2.dp.toPx()))
        }
        ticks.forEach { tick ->
            text(measurer, tick.label, (tick.at * w).toFloat(), size.height - 7.dp.toPx(), axisStyle, align = 0.5f)
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Legend(early: Boolean, measure: LegendMeasure) {
    val unmeasured = measure.unmeasured
    val noneMeasured = measure.noneMeasured
    FlowRow(
        Modifier.fillMaxWidth().padding(horizontal = 2.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        legendKeys(early, unmeasured, noneMeasured).forEach { key ->
            when (key) {
                "Used by you" -> LegendItem(key) { drawRect(UsedByYou) }
                "Used by Redline jobs" -> LegendItem(key) { drawRect(Good) }
                "Used (not split)" -> LegendItem(key) { drawRect(UsedTotal) }
                "Lost at reset" -> LegendItem(key) { drawHatch(Offset.Zero, size, stripe = 2.dp.toPx()) }
                else -> LegendItem(key) {
                    drawRect(Warn, Offset(0f, size.height / 2 - 1.5.dp.toPx()), Size(size.width, 3.dp.toPx()))
                }
            }
        }
    }
}

@Composable
private fun LegendItem(label: String, swatch: DrawScope.() -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        Canvas(Modifier.size(10.dp).clip(RoundedCornerShape(3.dp)), onDraw = swatch)
        Spacer(Modifier.width(5.dp))
        Text(label, color = TextMuted, fontSize = 10.sp)
    }
}

private fun previewAccount(id: String, label: String, provider: String, used: Double, redline: Double?) =
    EfficiencyAccount(
        providerAccountId = id, label = label, provider = provider, windows = 1, used = used, lost = 1 - used,
        redline = redline,
        history = listOf(
            EfficiencyWindow("2026-10-01T00:00:00Z", "2026-10-08T00:00:00Z", "scheduled", 0.6, 0.4, 0.05),
            EfficiencyWindow("2026-10-08T00:00:00Z", "2026-10-10T00:00:00Z", "early", 0.3, 0.7, 0.0),
            EfficiencyWindow("2026-10-10T00:00:00Z", "2026-10-17T00:00:00Z", "scheduled", 0.9, 0.1, 0.2),
        ),
        lastWindow = EfficiencyWindow(
            "2026-11-27T00:00:00Z", "2026-12-04T00:00:00Z", "scheduled", used, 1 - used, redline,
            curve = (0..24).map { i ->
                val t = i / 24.0
                EfficiencyCurvePoint(
                    at = java.time.Instant.parse("2026-11-27T00:00:00Z").plusSeconds((t * 7 * 86400).toLong()).toString(),
                    used = used * t * t,
                    redline = if (t > 0.9) redline ?: 0.0 else 0.0,
                )
            },
        ),
    )

@Preview(widthDp = 400, heightDp = 860)
@Composable
private fun EfficiencyScreenPreview() {
    val accounts = listOf(previewAccount("a", "Alpha", "claude", 0.51, 0.04))
    EfficiencyScreen(
        state = EfficiencyUiState(
            report = EfficiencyReport(
                range = "last",
                groups = listOf(
                    EfficiencyGroup("weekly", "wk", EfficiencyTotals(1, 0, 0.51, 0.49, 0.04), accounts),
                    EfficiencyGroup("monthly", "mo", EfficiencyTotals(1, 0, 0.18, 0.82, null),
                        listOf(previewAccount("c", "Cursor", "cursor", 0.18, null))),
                ),
            ),
        ),
        onSelectRange = {},
        onSetIncludeEarly = {},
        onRefresh = {},
    )
}
