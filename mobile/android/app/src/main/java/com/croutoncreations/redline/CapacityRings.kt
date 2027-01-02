package com.croutoncreations.redline

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.disabled
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlin.math.cos
import kotlin.math.sin

/*
 * The ring-tile capacity layout (design "D"), shown when the display
 * preference is on. Every account is a tile whose outer ring is the weekly
 * allowance and inner ring the 5-hour window; the big number is always weekly.
 * A white notch marks where an even spend would be, and the gap to it is
 * hatched red when behind pace and teal when there is spare capacity.
 *
 * It reads the same UsageView as the classic layout and only lays it out
 * differently, so switching back loses nothing.
 */

private fun toneColor(tone: StatusTone): Color = when (tone) {
    StatusTone.GOOD -> Good
    StatusTone.WARN -> Warn
    StatusTone.DANGER -> Danger
    StatusTone.MUTED -> TextMuted
}

private val SpareText = Spare

private fun gapColor(gap: PaceGap): Color = when (gap) {
    is PaceGap.Spare -> SpareText
    is PaceGap.Behind -> Danger
    else -> TextMuted
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun CapacityRings(
    state: UsageUiState,
    onRefresh: () -> Unit,
    onControlProvider: (String, String) -> Unit,
    onViewQueue: (String) -> Unit,
    /** Bumped when the Usage tab is tapped again; closes any open detail. */
    closeDetails: Int = 0,
) {
    val accounts = state.view?.providers.orEmpty()
    var detailId by rememberSaveable { mutableStateOf<String?>(null) }
    // Track the last request handled, saved with the screen, so a rotation
    // does not replay it and close a detail the user just opened.
    var closedAt by rememberSaveable { mutableIntStateOf(closeDetails) }
    val detail = detailId?.let { id -> accounts.firstOrNull { it.id == id } }
    // An account that drops out of the view closes its detail for good, so it
    // does not pop back open by itself if the account reappears later.
    if (detailId != null && detail == null && state.view != null) detailId = null
    // Grok (Cursor) tiles open their own detail, keyed by tile.
    var grokDetail by rememberSaveable { mutableStateOf<String?>(null) }
    // Held above the detail screens, which replace the grid: Back returns to
    // the same filter and scroll position rather than "All" at the top.
    var filter by rememberSaveable { mutableStateOf("all") }
    val listState = rememberLazyListState()
    if (closeDetails != closedAt) {
        closedAt = closeDetails
        detailId = null
        grokDetail = null
    }
    val cursor = state.view?.cursor
    val grokTiles = cursor?.let(::cursorTiles).orEmpty()
    val grokTile = grokDetail?.let { key -> grokTiles.firstOrNull { it.key == key } }
    if (grokDetail != null && grokTile == null && state.view != null) grokDetail = null
    if (cursor != null && grokTile != null) {
        BackHandler { grokDetail = null }
        GrokDetail(
            cursor = cursor,
            tile = grokTile,
            tiles = grokTiles,
            onBack = { grokDetail = null },
            onSelect = { grokDetail = it },
        )
        return
    }
    if (detail != null) {
        BackHandler { detailId = null }
        val siblings = accounts.filter { it.provider.equals(detail.provider, ignoreCase = true) }
        AccountDetail(
            account = detail,
            siblings = siblings,
            onBack = { detailId = null },
            onSelect = { detailId = it },
            onControlProvider = onControlProvider,
            onViewQueue = onViewQueue,
        )
        return
    }

    val showFilters = showProviderFilters(accounts)
    // A saved filter for a provider no longer in the fleet would show nothing.
    if (filter != "all" && (!showFilters || accounts.none { providerFilterKey(it) == filter })) filter = "all"
    val shown = if (showFilters && filter != "all") accounts.filter { providerFilterKey(it) == filter } else accounts
    val columns = tileColumns(shown.size, LocalDensity.current.fontScale)
    val (attention, plenty) = capacitySections(shown)

    val inset = Modifier.padding(horizontal = 12.dp)
    PullToRefreshBox(isRefreshing = state.loading, onRefresh = onRefresh, modifier = Modifier.fillMaxSize()) {
        LazyColumn(
            state = listState,
            contentPadding = PaddingValues(vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
            modifier = Modifier.fillMaxSize(),
        ) {
            if (accounts.isNotEmpty()) item(key = "summary") { Box(inset) { SummaryStrip(capacitySummary(accounts)) } }
            if (showFilters) {
                item(key = "filters") {
                    Box(inset) { FilterChips(accounts, filter) { filter = it } }
                }
            }
            if (accounts.isEmpty() && state.view?.cursor == null) {
                item(key = "empty") {
                    Text("No accounts reported yet.", color = TextMuted, fontSize = 13.sp, modifier = Modifier.padding(20.dp))
                }
            }
            val sectioned = attention.isNotEmpty() && plenty.isNotEmpty() && shown.size > 2
            if (sectioned) item(key = "h-attention") { Box(inset) { SectionHeader("Needs attention", attention.size, "session broken") } }
            val firstGroup = if (sectioned) attention else attention + plenty
            tileRows(firstGroup, columns).forEachIndexed { index, row ->
                item(key = "a-$index-${row.joinToString { it.id }}") {
                    Box(inset) { TileRow(row, columns) { detailId = it } }
                }
            }
            if (sectioned) {
                item(key = "h-plenty") { Box(inset) { SectionHeader("Accounts", plenty.size, null) } }
                tileRows(plenty, columns).forEachIndexed { index, row ->
                    item(key = "p-$index-${row.joinToString { it.id }}") {
                        Box(inset) { TileRow(row, columns) { detailId = it } }
                    }
                }
            }
            // Cursor's usage card, split into ring tiles: the monthly model
            // pools on one, Grok Bot's weekly allowance on the other.
            state.view?.cursor?.takeIf { !showFilters || filter == "all" || filter == "cursor" }?.let { cursor ->
                val tiles = cursorTiles(cursor)
                if (tiles.isEmpty()) {
                    item(key = "cursor-usage") { CursorUsageCard(cursor) }
                } else {
                    item(key = "cursor-tiles") {
                        Box(inset) { CursorTilesRow(cursor, tiles, LocalDensity.current.fontScale >= 1.3f) { grokDetail = it } }
                    }
                }
            }
            if (accounts.isNotEmpty()) item(key = "legend") { Box(inset) { RingLegend() } }
        }
    }
}

/** A lone account fills the width; otherwise rows of [columns]. */
private fun tileRows(accounts: List<ProviderUsage>, columns: Int): List<List<ProviderUsage>> = accounts.chunked(columns)

@Composable
private fun TileRow(row: List<ProviderUsage>, columns: Int, onOpen: (String) -> Unit) {
    // A lone tile at the end of a two-column grid goes full width rather than
    // leaving a hole beside it. Three across keeps the grid: the hole is small.
    if (columns == 1 || (columns == 2 && row.size == 1)) {
        WideTile(row.first(), onOpen = { onOpen(row.first().id) })
        return
    }
    Row(
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        modifier = Modifier.fillMaxWidth().height(IntrinsicSize.Min),
    ) {
        row.forEach { account ->
            Box(Modifier.weight(1f).fillMaxHeight()) {
                GridTile(account, compact = columns >= 3, onOpen = { onOpen(account.id) })
            }
        }
        repeat(columns - row.size) { Spacer(Modifier.weight(1f)) }
    }
}

@Composable
private fun SummaryStrip(summary: CapacitySummary) {
    Row(
        Modifier
            .fillMaxWidth()
            .height(IntrinsicSize.Min)
            .clip(RoundedCornerShape(16.dp))
            .background(Panel)
            .border(1.dp, Line, RoundedCornerShape(16.dp))
            .semantics(mergeDescendants = true) {},
    ) {
        Column(Modifier.weight(1f).padding(14.dp)) {
            Eyebrow("Eligible")
            Spacer(Modifier.height(4.dp))
            Row(verticalAlignment = Alignment.Bottom) {
                Text("${summary.dispatching}", color = TextPrimary, fontSize = 26.sp, fontWeight = FontWeight.Bold)
                Text(" of ${summary.total}", color = TextMuted, fontSize = 14.sp, modifier = Modifier.padding(bottom = 3.dp))
            }
            Text(summary.heldLine, color = TextMuted, fontSize = 12.sp)
        }
        Box(Modifier.width(1.dp).fillMaxHeight().background(Line))
        Column(Modifier.weight(1.3f).padding(14.dp)) {
            Eyebrow("Lowest eligible balance")
            Spacer(Modifier.height(4.dp))
            val lowest = summary.lowest
            if (lowest == null) {
                Text("—", color = TextMuted, fontSize = 26.sp, fontWeight = FontWeight.Bold)
                // Credits accounts can be dispatching with no 5-hour or weekly meter.
                Text(if (summary.dispatching == 0) "No eligible accounts" else "No usage meter to compare", color = TextMuted, fontSize = 12.sp)
            } else {
                Row(verticalAlignment = Alignment.Bottom) {
                    Text("${lowest.remainingPercent}%", color = toneFor(lowest.remainingPercent), fontSize = 26.sp, fontWeight = FontWeight.Bold)
                    Text(" ${lowest.window} left", color = TextMuted, fontSize = 13.sp, modifier = Modifier.padding(bottom = 3.dp))
                }
                val resets = if (lowest.resetsInSeconds > 0) " · resets in ${formatCountdown(lowest.resetsInSeconds)}" else ""
                Text(lowest.accountName + resets, color = TextMuted, fontSize = 12.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

@Composable
private fun Eyebrow(text: String) {
    Text(text.uppercase(), color = TextMuted, fontSize = 10.sp, letterSpacing = 1.4.sp, fontWeight = FontWeight.SemiBold)
}

@Composable
private fun FilterChips(accounts: List<ProviderUsage>, selected: String, onSelect: (String) -> Unit) {
    val keys = accounts.map(::providerFilterKey).distinct()
    Row(
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).selectableGroup(),
    ) {
        Chip("All", accounts.size, selected == "all") { onSelect("all") }
        keys.forEach { key ->
            Chip(providerFilterLabel(key), accounts.count { providerFilterKey(it) == key }, selected == key) { onSelect(key) }
        }
    }
}

@Composable
private fun Chip(label: String, count: Int, selected: Boolean, onClick: () -> Unit) {
    Row(
        verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier
            .clip(RoundedCornerShape(50))
            .background(if (selected) AccentSoft else Color.Transparent)
            .border(1.dp, if (selected) Accent else Line, RoundedCornerShape(50))
            .selectable(selected = selected, role = Role.Tab, onClick = onClick)
            .minimumInteractiveComponentSize()
            .padding(horizontal = 12.dp),
    ) {
        Text(label, color = TextPrimary, fontSize = 13.sp, fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal)
        Text("  $count", color = if (selected) Accent else TextMuted, fontSize = 12.sp)
    }
}

@Composable
private fun SectionHeader(title: String, count: Int, trailing: String?) {
    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(top = 4.dp, start = 2.dp, end = 2.dp)) {
        Text(title, color = TextPrimary, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
        Text("  $count", color = TextMuted, fontSize = 13.sp)
        Spacer(Modifier.weight(1f))
        if (trailing != null) Text(trailing, color = TextMuted, fontSize = 12.sp)
    }
}

/**
 * The tile's frame: red for a broken session or one nearly out, amber for
 * low. Waiting and paused are normal states with their own badge; an amber
 * frame on every waiting account made the healthy fleet look on fire.
 */
private fun tileBorder(account: ProviderUsage): Color {
    val lowest = tightestRemaining(account)
    return when {
        needsAttention(account) -> Danger.copy(alpha = 0.55f)
        tileStatus(account).tone == StatusTone.DANGER -> Danger.copy(alpha = 0.55f)
        lowest != null && lowest < 15 -> Danger.copy(alpha = 0.55f)
        lowest != null && lowest < ATTENTION_REMAINING -> Warn.copy(alpha = 0.35f)
        else -> Line
    }
}

private fun tileBackground(account: ProviderUsage): Color =
    if (tileBorder(account) == Line) Panel else Color(0xFF1A1718)

@Composable
private fun TileFrame(account: ProviderUsage, onOpen: () -> Unit, modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    val shape = RoundedCornerShape(18.dp)
    val dashed = account.isOutOfDate || account.accountStatus == "signed_out"
    Box(
        modifier
            .clip(shape)
            .background(tileBackground(account))
            .then(if (dashed) Modifier.dashedBorder(TextMuted.copy(alpha = 0.5f), 18.dp) else Modifier.border(1.dp, tileBorder(account), shape))
            .clickable(role = Role.Button, onClickLabel = "Open details for ${account.accountName}", onClick = onOpen),
    ) { content() }
}

/** Out-of-date and signed-out tiles get a dashed edge: the shape says "not live" before any word does. */
private fun Modifier.dashedBorder(color: Color, radius: Dp): Modifier = drawBehind {
    drawRoundRect(
        color = color,
        cornerRadius = androidx.compose.ui.geometry.CornerRadius(radius.toPx()),
        style = Stroke(width = 1.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(5.dp.toPx(), 4.dp.toPx()))),
    )
}

@Composable
private fun TileHeader(account: ProviderUsage) {
    // The chip's "18h" is judged against the clock; nothing else recomposes a
    // tile while the app sits offline, so tick it.
    if (!account.isOutOfDate && account.resetCredits?.expiries.orEmpty().isNotEmpty()) MinuteTick().value
    val status = tileStatus(account)
    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
        ProviderMark(account.provider)
        resetChip(account)?.let { chip ->
            Spacer(Modifier.width(5.dp))
            ResetChipView(chip)
        }
        Spacer(Modifier.width(4.dp))
        // The badge yields space (ellipsis) before the reset chip is cut.
        Box(Modifier.weight(1f), contentAlignment = Alignment.CenterEnd) { StatusBadge(status) }
    }
}

/**
 * The provider's mark on a tile, each from its owner's own published file
 * (see the source note in each drawable), unaltered: Claude (also on Claude
 * API credits), OpenAI's Blossom (Codex and OpenAI API credits) and Grok (also
 * Cursor, shown as Grok). A monogram covers any provider without one. Decorative:
 * the tile's sentence names the provider.
 */
@Composable
private fun ProviderMark(provider: String) {
    val box = Modifier
        .size(24.dp)
        .clip(RoundedCornerShape(7.dp))
        .background(Line)
        .clearAndSetSemantics {}
    when (val art = providerArtwork(provider)) {
        null -> Box(box, contentAlignment = Alignment.Center) {
            Text(providerGlyph(provider), color = TextPrimary, fontSize = 11.sp, fontWeight = FontWeight.Bold, fontFamily = FontFamily.Monospace)
        }
        else -> Box(box, contentAlignment = Alignment.Center) {
            androidx.compose.foundation.Image(
                painter = androidx.compose.ui.res.painterResource(art),
                contentDescription = null,
                // OpenAI's file carries its required clear space inside the
                // artboard, so it is drawn larger to match the others' visual
                // size; the file itself is unchanged.
                modifier = Modifier.size(if (art == R.drawable.ic_provider_openai) 24.dp else 15.dp),
            )
        }
    }
}

private fun providerArtwork(provider: String): Int? = when (provider.lowercase()) {
    "claude", "anthropic-api-credits" -> R.drawable.ic_provider_claude
    // OpenAI publishes no separate Codex mark; Codex wears OpenAI's Blossom.
    "codex", "openai-api-credits" -> R.drawable.ic_provider_openai
    // Cursor is shown as Grok, its new name, with Grok's mark.
    "cursor", "grok" -> R.drawable.ic_provider_grok
    else -> null
}

/**
 * Banked resets at a glance: "↺ 2". Amber and filled when one lapses within a
 * day -- spend it or lose it -- with how long it has left.
 */
@Composable
private fun ResetChipView(chip: ResetChip) {
    val soon = chip.soonSeconds != null
    Row(
        verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier
            .clip(RoundedCornerShape(6.dp))
            .background(if (soon) Warn.copy(alpha = 0.18f) else Line)
            .then(if (soon) Modifier.border(1.dp, Warn.copy(alpha = 0.7f), RoundedCornerShape(6.dp)) else Modifier)
            .padding(horizontal = 5.dp, vertical = 2.dp)
            // The tile's sentence already reads the chip; saying it here too
            // made TalkBack read it twice.
            .clearAndSetSemantics {},
    ) {
        Text("↺", color = if (soon) Warn else TextMuted, fontSize = 11.sp, fontWeight = FontWeight.Bold, maxLines = 1)
        Spacer(Modifier.width(3.dp))
        Text(chip.label, color = if (soon) Warn else TextPrimary, fontSize = 11.sp, fontWeight = FontWeight.SemiBold, maxLines = 1)
    }
}

@Composable
private fun StatusBadge(status: TileStatus, fontSize: TextUnit = 11.sp) {
    val color = toneColor(status.tone)
    Row(verticalAlignment = Alignment.CenterVertically) {
        when (status.label) {
            "Paused" -> Text("❚❚ ", color = color, fontSize = 8.sp)
            "Sign in", "Out of date" -> Text("⚠ ", color = color, fontSize = fontSize)
            else -> Box(
                Modifier
                    .size(7.dp)
                    .clip(CircleShape)
                    .then(if (status.tone == StatusTone.GOOD) Modifier.background(color) else Modifier.border(1.5.dp, color, CircleShape)),
            )
        }
        Spacer(Modifier.width(5.dp))
        Text(status.label, color = color, fontSize = fontSize, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

/** A tile in a 2- or 3-column grid. */
@Composable
private fun GridTile(account: ProviderUsage, compact: Boolean, onOpen: () -> Unit) {
    val old = account.isOutOfDate
    val weekly = ringWindow(account.weekly, old)
    val session = ringWindow(account.session, old)
    TileFrame(account, onOpen, Modifier.fillMaxSize().semantics(mergeDescendants = true) {
        contentDescription = tileSentence(account, weekly, session)
    }) {
        Column(Modifier.padding(if (compact) 9.dp else 12.dp)) {
            TileHeader(account)
            Spacer(Modifier.height(8.dp))
            val ringSize = if (compact) 84.dp else 112.dp
            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                AccountRing(account, weekly, session, ringSize)
            }
            Spacer(Modifier.height(8.dp))
            Text(
                account.accountName,
                color = TextPrimary,
                fontSize = if (compact) 13.sp else 15.sp,
                fontWeight = FontWeight.SemiBold,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                textAlign = if (compact) TextAlign.Center else TextAlign.Start,
                modifier = Modifier.fillMaxWidth(),
            )
            Text(
                listOf(ringProviderName(account.provider), account.plan).filter { it.isNotBlank() }.joinToString(" · "),
                color = TextMuted,
                fontSize = 11.sp,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                textAlign = if (compact) TextAlign.Center else TextAlign.Start,
                modifier = Modifier.fillMaxWidth(),
            )
            Spacer(Modifier.weight(1f))
            Spacer(Modifier.height(8.dp))
            TileFooter(account, weekly, session, compact)
        }
    }
}

@Composable
private fun TileFooter(account: ProviderUsage, weekly: RingWindow?, session: RingWindow?, compact: Boolean) {
    val size = if (compact) 11.sp else 12.sp
    val credits = account.credits
    if (credits != null) {
        // The ring already says the balance; the footer says how long it has
        // and how it is pacing against the grant's life.
        val window = creditsWindow(credits, account.isOutOfDate)
        // No ↻ here: a grant expiring is not a window resetting.
        // Out of date, the old countdown would pass for current: say how old instead.
        val stale = account.isOutOfDate || credits.stale
        val expires = if (credits.expiresInSeconds > 0 && !stale) formatCountdown(credits.expiresInSeconds) else credits.detail
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
            Text("Exp", color = TextMuted, fontSize = size, fontWeight = FontWeight.SemiBold, modifier = Modifier.width(30.dp))
            Text(expires, color = TextMuted, fontSize = size, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            if (window != null && !window.outOfDate) {
                Text(paceGapShort(window.gap), color = gapColor(window.gap), fontSize = size, fontWeight = FontWeight.SemiBold, fontFamily = FontFamily.Monospace)
            }
        }
        val promo = if (credits.signedOut || credits.noPromo) credits.detail else credits.promoLabel.removeSuffix(" left")
        Text(promo, color = TextMuted, fontSize = 10.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
        return
    }
    FooterLine(longWindowShort(account), weekly, when {
        account.weeklyNotReported -> "not reported"
        weekly == null -> "no data"
        else -> null
    }, size)
    if (account.isMuse) return
    FooterLine("5h", session, when {
        session == null && account.sessionUnknown -> "unreadable"
        // A broken or stale account's missing 5-hour window is unknown, not absent.
        session == null && (account.isOutOfDate || needsAttention(account)) -> "unknown"
        session == null -> "no limit"
        session.notStarted -> "not started"
        else -> null
    }, size)
}

@Composable
private fun FooterLine(label: String, window: RingWindow?, missing: String?, size: TextUnit) {
    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
        Text(label, color = TextMuted, fontSize = size, fontWeight = FontWeight.SemiBold, modifier = Modifier.width(24.dp))
        when {
            missing != null -> Text(missing, color = TextMuted, fontSize = size, maxLines = 1)
            window == null -> Unit
            window.outOfDate -> Text("last known", color = TextMuted, fontSize = size, maxLines = 1)
            else -> Text(
                if (window.resetsInSeconds > 0) "↻ ${formatCountdown(window.resetsInSeconds)}" else "",
                color = TextMuted, fontSize = size, maxLines = 1,
            )
        }
        Spacer(Modifier.weight(1f))
        if (window != null && missing == null && !window.outOfDate) {
            Text(paceGapShort(window.gap), color = gapColor(window.gap), fontSize = size, fontWeight = FontWeight.SemiBold, fontFamily = FontFamily.Monospace)
        }
    }
}

private fun tileSentence(account: ProviderUsage, weekly: RingWindow?, session: RingWindow?): String = buildString {
    append("${account.accountName}, ${ringProviderName(account.provider)}")
    if (account.plan.isNotBlank()) append(" ${account.plan}")
    append(". ${tileStatus(account).label}. ")
    resetChip(account)?.let { append(resetChipSentence(it)).append(". ") }
    account.credits?.let { credits ->
        append(credits.headline).append(". ")
        creditsWindow(credits, account.isOutOfDate)?.let { append(windowSentence("Promotional credit", it)).append(". ") }
    }
    weekly?.let { append(windowSentence(longWindowName(account), it)).append(". ") }
    if (weekly == null && account.weeklyNotReported) append("Weekly not reported. ")
    session?.let { append(windowSentence("5-hour", it)).append(". ") }
}

/** One account full width: ring on the left, each window spelled out on the right. */
@Composable
private fun WideTile(account: ProviderUsage, onOpen: () -> Unit) {
    val old = account.isOutOfDate
    val weekly = ringWindow(account.weekly, old)
    val session = ringWindow(account.session, old)
    TileFrame(account, onOpen, Modifier.fillMaxWidth().semantics(mergeDescendants = true) {
        contentDescription = tileSentence(account, weekly, session)
    }) {
        Column(Modifier.padding(14.dp)) {
            TileHeader(account)
            Spacer(Modifier.height(6.dp))
            Text(account.accountName, color = TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
            Text(listOf(ringProviderName(account.provider), account.plan).filter { it.isNotBlank() }.joinToString(" · "), color = TextMuted, fontSize = 12.sp)
            Spacer(Modifier.height(12.dp))
            Row(verticalAlignment = Alignment.CenterVertically) {
                AccountRing(account, weekly, session, 128.dp)
                Spacer(Modifier.width(16.dp))
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    val credits = account.credits
                    if (credits != null) {
                        Text(credits.headline, color = TextPrimary, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
                        Text(creditsExpiryLine(credits), color = TextMuted, fontSize = 12.sp)
                    } else {
                        WideReadout(longWindowName(account), weekly, if (account.weeklyNotReported) "not reported" else null, outer = true)
                        if (!account.isMuse) WideReadout(
                            "5-hour", session,
                            when {
                                session != null -> null
                                account.sessionUnknown -> "unreadable"
                                account.isOutOfDate || needsAttention(account) -> "unknown"
                                else -> "no limit"
                            },
                            outer = false,
                        )
                    }
                }
            }
            // A decision with no reason would end in a dangling " ·".
            account.scheduling?.let { ringSchedulingLine(account, it).removeSuffix(" · ") }?.takeIf { it.isNotEmpty() && !old }?.let { line ->
                Spacer(Modifier.height(12.dp))
                Box(Modifier.fillMaxWidth().height(1.dp).background(Line))
                Spacer(Modifier.height(10.dp))
                Text(line, color = TextMuted, fontSize = 12.sp)
            }
        }
    }
}

@Composable
private fun WideReadout(label: String, window: RingWindow?, missing: String?, outer: Boolean) {
    Column {
        Row(verticalAlignment = Alignment.CenterVertically) {
            WindowGlyph(outer)
            Spacer(Modifier.width(6.dp))
            Text(label, color = TextPrimary, fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            Spacer(Modifier.width(6.dp))
            when {
                missing != null -> Text(missing, color = TextMuted, fontSize = 13.sp)
                window != null -> Text(
                    (if (window.outOfDate) "was " else "") + "${window.remainingPercent}% left",
                    color = if (window.outOfDate) TextMuted else toneFor(window.remainingPercent),
                    fontSize = 15.sp, fontWeight = FontWeight.SemiBold,
                )
            }
        }
        if (window != null && missing == null) {
            val reset = when {
                window.outOfDate -> "last known"
                window.notStarted -> "starts on first use"
                window.resetsInSeconds > 0 -> "↻ ${formatCountdown(window.resetsInSeconds)}"
                else -> ""
            }
            Text(reset, color = TextMuted, fontSize = 12.sp, modifier = Modifier.padding(start = 20.dp))
            if (window.gap != PaceGap.Unknown) {
                Text(paceGapWords(window.gap).substringBefore(" · "), color = gapColor(window.gap), fontSize = 12.sp, modifier = Modifier.padding(start = 20.dp))
            }
        }
    }
}

// ---------------------------------------------------------------------------
// Cursor
// ---------------------------------------------------------------------------

@Composable
private fun CursorTilesRow(cursor: CursorUsage, tiles: List<CursorTile>, stacked: Boolean, onOpen: (String) -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (stacked) {
            tiles.forEach { CursorRingTile(cursor, it) { onOpen(it.key) } }
        } else {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth().height(IntrinsicSize.Min)) {
                tiles.forEach { tile ->
                    Box(Modifier.weight(1f).fillMaxHeight()) { CursorRingTile(cursor, tile) { onOpen(tile.key) } }
                }
                if (tiles.size == 1) Spacer(Modifier.weight(1f))
            }
        }
    }
}

/**
 * One Cursor group as a tile. The ring nests the group's limited meters
 * (outer first), each with its own notch; the centre is the first meter's
 * number, and every meter is named with its % in the footer.
 */
@Composable
private fun CursorRingTile(cursor: CursorUsage, tile: CursorTile, onClick: () -> Unit) {
    val meters = tile.group.meters.filter { it.hasLimit }
    val windows = meters.map { cursorWindow(it, cursor.stale)!! }
    val shape = RoundedCornerShape(18.dp)
    val low = windows.minOfOrNull { it.remainingPercent } ?: 100
    val border = when {
        cursor.errors.isNotEmpty() -> Danger.copy(alpha = 0.55f)
        low < 15 -> Danger.copy(alpha = 0.55f)
        low < ATTENTION_REMAINING -> Warn.copy(alpha = 0.35f)
        else -> Line
    }
    Box(
        Modifier
            .fillMaxSize()
            .clip(shape)
            .background(Panel)
            .then(if (cursor.stale) Modifier.dashedBorder(TextMuted.copy(alpha = 0.5f), 18.dp) else Modifier.border(1.dp, border, shape))
            .clickable(role = Role.Button, onClickLabel = "Show Grok details", onClick = onClick)
            .semantics(mergeDescendants = true) {
                contentDescription = "Grok, ${tile.title}. ${cursor.state}. " + meters.zip(windows).joinToString(". ") { (m, w) -> windowSentence(m.label, w) }
            },
    ) {
        Column(Modifier.padding(12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
                ProviderMark("grok")
                Spacer(Modifier.weight(1f))
                Text(
                    cursor.state, fontSize = 11.sp, maxLines = 1,
                    color = when (cursor.tone) { "healthy" -> Good; "near" -> Warn; else -> TextMuted },
                )
            }
            Spacer(Modifier.height(8.dp))
            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                GrokRing(tile, windows, if (windows.size > 2) 120.dp else 104.dp)
            }
            Spacer(Modifier.height(8.dp))
            Text(tile.title, color = TextPrimary, fontSize = 15.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(listOf("Grok", cursor.plan).filter { it.isNotBlank() }.joinToString(" · "), color = TextMuted, fontSize = 11.sp)
            Spacer(Modifier.weight(1f))
            Spacer(Modifier.height(8.dp))
            meters.zip(windows).forEach { (meter, window) ->
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
                    Text(
                        when {
                            meters.size > 1 -> meter.label.removeSuffix(" Models").removeSuffix(" usage")
                            // No reported reset: say so, never a 0m countdown.
                            meter.resetsAt.isEmpty() -> "Reset not reported"
                            // Out of date, a countdown would read as current ("↻ now").
                            cursor.stale -> "Last known"
                            else -> "↻ ${formatCountdown(meter.resetsInSeconds)}"
                        },
                        color = TextMuted, fontSize = 12.sp, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
                    )
                    if (meters.size > 1) Text("${window.remainingPercent}%  ", color = TextMuted, fontSize = 12.sp)
                    Text(paceGapShort(window.gap), color = gapColor(window.gap), fontSize = 12.sp, fontWeight = FontWeight.SemiBold, fontFamily = FontFamily.Monospace)
                }
            }
            if (meters.size > 1 && cursor.stale) {
                Text("Last known", color = TextMuted, fontSize = 12.sp)
            } else if (meters.size > 1 && meters.first().resetsAt.isNotEmpty() && meters.first().resetsInSeconds > 0) {
                Text("↻ ${formatCountdown(meters.first().resetsInSeconds)}", color = TextMuted, fontSize = 12.sp)
            }
        }
    }
}

/** A Grok tile's nested rings with the outer meter's number in the middle. */
@Composable
private fun GrokRing(tile: CursorTile, windows: List<RingWindow>, size: Dp) {
    // Same 1.1x cap as the account rings: the canvas does not grow with the font.
    val fontScale = LocalDensity.current.fontScale
    val cap = fontScale.coerceAtMost(1.1f) / fontScale
    Box(contentAlignment = Alignment.Center) {
        NestedRing(windows, size)
        val first = windows.first()
        Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.clearAndSetSemantics {}) {
            Row(verticalAlignment = Alignment.Bottom) {
                Text(
                    "${first.remainingPercent}",
                    color = if (first.outOfDate) TextMuted else if (first.remainingPercent < 35) toneFor(first.remainingPercent) else TextPrimary,
                    fontSize = (size.value * 0.19f * cap).sp, fontWeight = FontWeight.Bold, maxLines = 1, softWrap = false,
                )
                Text("%", color = TextMuted, fontSize = (size.value * 0.095f * cap).sp, modifier = Modifier.padding(bottom = (size.value * 0.025f).dp))
            }
            Text(tile.group.heading.lowercase(), color = TextMuted, fontSize = (size.value * 0.095f * cap).coerceAtLeast(9f).sp, maxLines = 1)
        }
    }
}

/** Up to three concentric rings, outermost first. */
@Composable
private fun NestedRing(windows: List<RingWindow>, size: Dp) {
    Canvas(Modifier.size(size).clearAndSetSemantics {}) {
        val stroke = if (windows.size > 2) size.toPx() * 0.045f else if (windows.size > 1) size.toPx() * 0.06f else size.toPx() * 0.085f
        val gap = size.toPx() * 0.025f
        var radius = this.size.minDimension / 2 - stroke / 2 - 3.dp.toPx()
        windows.take(3).forEach { window ->
            drawWindowRing(window, radius, stroke)
            radius -= stroke + gap
        }
    }
}

/** ◎ for the outer (weekly) ring, ⊙ for the inner (5-hour) one. */
@Composable
private fun WindowGlyph(outer: Boolean, size: Dp = 14.dp) {
    Canvas(Modifier.size(size).clearAndSetSemantics {}) {
        val r = this.size.minDimension / 2
        if (outer) {
            drawCircle(TextPrimary, radius = r - 1.5.dp.toPx(), style = Stroke(2.5.dp.toPx()))
        } else {
            drawCircle(TextMuted, radius = r - 1.dp.toPx(), style = Stroke(1.dp.toPx()))
            drawCircle(TextPrimary, radius = r * 0.42f)
        }
    }
}

// ---------------------------------------------------------------------------
// The ring
// ---------------------------------------------------------------------------

@Composable
private fun AccountRing(account: ProviderUsage, weekly: RingWindow?, session: RingWindow?, size: Dp) {
    val credits = account.credits
    Box(Modifier.size(size), contentAlignment = Alignment.Center) {
        Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
            val outerStroke = size.toPx() * 0.085f
            val innerStroke = size.toPx() * 0.065f
            val gapBetween = size.toPx() * 0.035f
            val outerRadius = this.size.minDimension / 2 - outerStroke / 2 - 3.dp.toPx()
            val innerRadius = outerRadius - outerStroke / 2 - gapBetween - innerStroke / 2
            when {
                credits != null -> {
                    // One ring: promotional credit left, paced over the grant's life.
                    val window = creditsWindow(credits, account.isOutOfDate)
                    if (window != null) drawWindowRing(window, outerRadius, outerStroke) else drawTrack(outerRadius, outerStroke)
                }
                weekly != null -> drawWindowRing(weekly, outerRadius, outerStroke)
                account.weeklyNotReported -> drawDottedRing(outerRadius)
                else -> drawTrack(outerRadius, outerStroke)
            }
            if (session != null && credits == null) drawWindowRing(session, innerRadius, innerStroke)
        }
        RingCentre(account, weekly, session, size)
    }
}

@Composable
private fun RingCentre(account: ProviderUsage, weekly: RingWindow?, session: RingWindow?, size: Dp) {
    // The ring is a fixed canvas, so its numbers cannot follow the user's font
    // scale all the way: they grow to 1.1x and no further, or they would
    // spill over the rings. Every number is also in the tile's footer and its
    // spoken sentence, which do scale.
    val fontScale = LocalDensity.current.fontScale
    val cap = fontScale.coerceAtMost(1.1f) / fontScale
    val big = (size.value * 0.21f * cap).sp
    val small = (size.value * 0.105f * cap).coerceAtLeast(9f).sp
    Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.clearAndSetSemantics {}) {
        val credits = account.credits
        when {
            credits != null -> {
                // The balance is the number that matters: dollars, big. The
                // ring around it is the share of the grant left.
                val amount = creditsAmount(credits)
                Text(
                    amount,
                    color = if (credits.signedOut || credits.stale || account.isOutOfDate) TextMuted else TextPrimary,
                    fontSize = (size.value * (if (amount.length > 5) 0.16f else 0.19f) * cap).sp,
                    softWrap = false,
                    fontWeight = FontWeight.Bold,
                    maxLines = 1,
                )
                Text(
                    when {
                        credits.signedOut -> "sign in"
                        credits.stale || account.isOutOfDate -> "last known"
                        credits.noPromo -> "no promo"
                        else -> "${credits.remainingPercent}% left"
                    },
                    color = TextMuted, fontSize = small,
                )
                return@Column
            }
            weekly != null -> {
                if (weekly.outOfDate) Text("was", color = TextMuted, fontSize = small)
                Row(verticalAlignment = Alignment.Bottom) {
                    Text(
                        "${weekly.remainingPercent}",
                        color = when {
                            weekly.outOfDate -> TextMuted
                            weekly.remainingPercent < 35 -> toneFor(weekly.remainingPercent)
                            else -> TextPrimary
                        },
                        fontSize = big, fontWeight = FontWeight.Bold,
                    )
                    Text("%", color = TextMuted, fontSize = small, modifier = Modifier.padding(bottom = 3.dp))
                }
            }
            account.weeklyNotReported -> Text("${longWindowShort(account)} —", color = TextMuted, fontSize = (size.value * 0.15f * cap).sp, fontWeight = FontWeight.SemiBold, maxLines = 1)
            else -> Text("—", color = TextMuted, fontSize = big)
        }
        val second = when {
            account.isMuse -> "Weekly"
            session == null && account.sessionUnknown -> "5h ?"
            session == null && (account.isOutOfDate || needsAttention(account)) -> "5h —"
            session == null -> "no 5h"
            session.notStarted -> "5h 100%"
            else -> "5h ${session.remainingPercent}%"
        }
        Text(
            second,
            color = if (session != null && !session.outOfDate && session.remainingPercent < 35) toneFor(session.remainingPercent) else TextMuted,
            fontSize = small,
            maxLines = 1,
            softWrap = false,
        )
    }
}

private const val START_ANGLE = -90f

private fun DrawScope.ringRect(radius: Float): Pair<Offset, Size> =
    Offset(center.x - radius, center.y - radius) to Size(radius * 2, radius * 2)

private fun DrawScope.drawTrack(radius: Float, stroke: Float) {
    drawCircle(Track, radius = radius, style = Stroke(stroke))
}

private fun DrawScope.drawArcPercent(radius: Float, stroke: Float, fromPercent: Float, toPercent: Float, color: Color, effect: PathEffect? = null) {
    if (toPercent <= fromPercent) return
    val (topLeft, size) = ringRect(radius)
    drawArc(
        color = color,
        startAngle = START_ANGLE + fromPercent * 3.6f,
        sweepAngle = (toPercent - fromPercent) * 3.6f,
        useCenter = false,
        topLeft = topLeft,
        size = size,
        style = Stroke(width = stroke, cap = StrokeCap.Butt, pathEffect = effect),
    )
}

private fun DrawScope.hatch(): PathEffect = PathEffect.dashPathEffect(floatArrayOf(2.dp.toPx(), 2.dp.toPx()))

private fun DrawScope.drawDottedRing(radius: Float) {
    drawCircle(
        TextMuted.copy(alpha = 0.55f), radius = radius,
        style = Stroke(width = 2.dp.toPx(), cap = StrokeCap.Round, pathEffect = PathEffect.dashPathEffect(floatArrayOf(0.1f, 6.dp.toPx()))),
    )
}

/**
 * One window as an arc of what is left, clockwise from the top, plus the
 * pace gap and the notch. Behind pace: the stretch from the fill's end up to
 * the notch is hatched red. Spare: the fill stops at the notch and the rest is
 * hatched teal.
 */
private fun DrawScope.drawWindowRing(window: RingWindow, radius: Float, stroke: Float) {
    drawTrack(radius, stroke)
    val left = window.remainingPercent.toFloat()
    if (window.outOfDate) {
        drawArcPercent(radius, stroke, 0f, left, TextMuted.copy(alpha = 0.4f), PathEffect.dashPathEffect(floatArrayOf(3.dp.toPx(), 3.dp.toPx())))
        return
    }
    val fill = toneFor(window.remainingPercent)
    val pace = paceMarkPercent(window.elapsedPercent).toFloat()
    when (val gap = window.gap) {
        is PaceGap.Spare -> {
            drawArcPercent(radius, stroke, 0f, pace, fill)
            drawArcPercent(radius, stroke, pace, left, Spare.copy(alpha = 0.16f))
            drawArcPercent(radius, stroke, pace, left, Spare.copy(alpha = 0.85f), hatch())
        }
        is PaceGap.Behind -> {
            drawArcPercent(radius, stroke, 0f, left, fill)
            drawArcPercent(radius, stroke, left, left + gap.points, Danger.copy(alpha = 0.2f))
            drawArcPercent(radius, stroke, left, left + gap.points, Danger, hatch())
        }
        else -> drawArcPercent(radius, stroke, 0f, left, fill)
    }
    if (window.gap != PaceGap.Unknown) drawNotch(pace, radius, stroke)
}

private fun DrawScope.drawNotch(percent: Float, radius: Float, stroke: Float) {
    val angle = Math.toRadians((START_ANGLE + percent * 3.6f).toDouble())
    val reach = stroke / 2 + 2.5.dp.toPx()
    val dx = cos(angle).toFloat()
    val dy = sin(angle).toFloat()
    val start = Offset(center.x + dx * (radius - reach), center.y + dy * (radius - reach))
    val end = Offset(center.x + dx * (radius + reach), center.y + dy * (radius + reach))
    drawLine(Background, start, end, strokeWidth = 5.dp.toPx(), cap = StrokeCap.Butt)
    drawLine(TextPrimary, start, end, strokeWidth = 2.4.dp.toPx(), cap = StrokeCap.Butt)
}

@Composable
private fun RingLegend() {
    Row(
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier.fillMaxWidth().padding(vertical = 6.dp).semantics(mergeDescendants = true) {
            contentDescription = "Key: outer ring weekly, inner ring 5-hour, white notch is even pace, red hatch behind pace, teal hatch spare"
        },
    ) {
        WindowGlyph(outer = true, size = 12.dp); LegendText("Weekly")
        WindowGlyph(outer = false, size = 12.dp); LegendText("5-hour")
        Box(Modifier.width(2.dp).height(12.dp).background(TextPrimary)); LegendText("Pace")
        HatchSwatch(Danger); LegendText("Behind")
        HatchSwatch(Spare); LegendText("Spare")
    }
}

@Composable
private fun LegendText(text: String) {
    Text(" $text   ", color = TextMuted, fontSize = 11.sp)
}

@Composable
private fun HatchSwatch(color: Color) {
    Canvas(Modifier.width(16.dp).height(8.dp).clearAndSetSemantics {}) {
        drawRect(color.copy(alpha = 0.2f))
        drawLine(color, Offset(0f, size.height / 2), Offset(size.width, size.height / 2), strokeWidth = size.height, pathEffect = hatch())
    }
}

// ---------------------------------------------------------------------------
// Detail
// ---------------------------------------------------------------------------

@Composable
private fun AccountDetail(
    account: ProviderUsage,
    siblings: List<ProviderUsage>,
    onBack: () -> Unit,
    onSelect: (String) -> Unit,
    onControlProvider: (String, String) -> Unit,
    onViewQueue: (String) -> Unit,
) {
    val index = siblings.indexOfFirst { it.id == account.id }
    val old = account.isOutOfDate
    val weekly = ringWindow(account.weekly, old)
    val session = ringWindow(account.session, old)
    Column(Modifier.fillMaxSize()) {
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(horizontal = 6.dp, vertical = 6.dp)) {
            NavButton("←", "Back to capacity", true, quiet = true, onClick = onBack)
            Column(Modifier.weight(1f).padding(start = 4.dp)) {
                Text("Capacity", color = TextMuted, fontSize = 11.sp)
                val position = if (siblings.size > 1) " · ${index + 1} of ${siblings.size}" else ""
                Text(ringProviderName(account.provider) + position, color = TextPrimary, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
            }
            if (siblings.size > 1) {
                NavButton("‹", "Previous account", index > 0) { onSelect(siblings[index - 1].id) }
                NavButton("›", "Next account", index < siblings.lastIndex) { onSelect(siblings[index + 1].id) }
            }
        }
        Column(
            Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 14.dp).padding(bottom = 20.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Column {
                Text(account.accountName, color = TextPrimary, fontSize = 24.sp, fontWeight = FontWeight.Bold)
                Spacer(Modifier.height(6.dp))
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (account.plan.isNotBlank()) PlanChip(account.plan)
                    StatusBadge(tileStatus(account), 12.sp)
                }
                if (account.sourceLabel.isNotBlank()) {
                    Spacer(Modifier.height(4.dp))
                    Text(account.sourceLabel, color = TextMuted, fontSize = 12.sp)
                }
                val problem = providerProblem(account)
                if (problem.isNotEmpty()) {
                    Spacer(Modifier.height(6.dp))
                    Text(problem, color = Danger, fontSize = 13.sp)
                }
            }
            // Hero ring
            DetailCard(border = tileBorder(account)) {
                Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                    AccountRing(account, weekly, session, 196.dp)
                }
                Spacer(Modifier.height(10.dp))
                RingLegend()
            }
            if (account.pendingReset != null) MinuteTick().value
            account.pendingReset?.let { reset ->
                pendingResetSecondsLeft(reset)?.let { secondsLeft ->
                    // Same as the classic card: an https announcement opens.
                    val uriHandler = androidx.compose.ui.platform.LocalUriHandler.current
                    val link = reset.url.takeIf { it.startsWith("https://", ignoreCase = true) }
                    DetailCard(border = Warn.copy(alpha = 0.4f)) {
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .then(if (link != null) Modifier.clickable(onClickLabel = "View the announcement") { uriHandler.openUri(link) } else Modifier)
                                .semantics(mergeDescendants = true) {},
                        ) {
                            Text(pendingResetLine(reset, secondsLeft), color = TextPrimary, fontSize = 13.sp)
                            Text(pendingResetSourceLine(reset), color = TextMuted, fontSize = 12.sp)
                            ResetFeedLinks(reset)
                            ResetDetailsLink()
                        }
                    }
                }
            }
            account.credits?.let { credits ->
                DetailCard {
                    CreditsHeadline(credits)
                    CreditsBreakdown(credits)
                }
            }
            val meters = detailMeters(account, weekly, session, old)
            if (meters.isNotEmpty() || account.weeklyNotReported || account.sessionUnknown) {
                DetailCard {
                    Row {
                        Eyebrow("Usage meters")
                        Spacer(Modifier.weight(1f))
                        Text("same 0–100% scale", color = TextMuted, fontSize = 11.sp)
                    }
                    if (account.sessionUnknown) {
                        Spacer(Modifier.height(12.dp))
                        MissingMeter("5-hour", "not available right now")
                    }
                    meters.forEachIndexed { i, meter ->
                        Spacer(Modifier.height(if (i == 0) 12.dp else 16.dp))
                        DetailMeter(meter)
                    }
                    if (account.weeklyNotReported) {
                        Spacer(Modifier.height(16.dp))
                        MissingMeter("Weekly", "not reported for this account")
                    }
                }
            }
            account.scheduling?.takeIf { account.credits == null }?.let { scheduling ->
                DetailCard {
                    Eyebrow("Scheduling")
                    Spacer(Modifier.height(8.dp))
                    if (old) {
                        Text(OUT_OF_DATE_DISPATCH_LINE, color = TextMuted, fontSize = 13.sp)
                    } else {
                        val line = ringSchedulingLine(account, scheduling)
                        if (line.isNotEmpty()) {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Box(Modifier.size(7.dp).clip(CircleShape).background(if (scheduling.admits && !account.paused) Good else Warn))
                                Spacer(Modifier.width(8.dp))
                                Text(line, color = TextPrimary, fontSize = 13.sp)
                            }
                        }
                        if (!account.isMuse && scheduling.reservePercent > 0) KeyValue("5-hour reserve", "${scheduling.reservePercent}%")
                        val floors = weeklyFloorsLine(scheduling)
                        if (floors.isNotEmpty()) KeyValue("Weekly floors", floors)
                        Spacer(Modifier.height(6.dp))
                        Text("Red marks under the bars are the reserve and floors (faint until armed).", color = TextMuted, fontSize = 11.sp)
                    }
                }
            }
            BankedResetsCard(account)
            AccountFiresaleStatus(account.id)
            DetailActions(account, onControlProvider, onViewQueue)
        }
    }
}

/**
 * A Grok (Cursor) tile's detail: the tile's rings large, each of its meters
 * as a bar on the shared scale, then what the tiles leave out (on-demand
 * spend, credits, what is not reported). Usage only: Cursor has no actions.
 */
@Composable
private fun GrokDetail(
    cursor: CursorUsage,
    tile: CursorTile,
    tiles: List<CursorTile>,
    onBack: () -> Unit,
    onSelect: (String) -> Unit,
) {
    val index = tiles.indexOfFirst { it.key == tile.key }
    val limited = tile.group.meters.filter { it.hasLimit }
    val windows = limited.map { cursorWindow(it, cursor.stale)!! }
    Column(Modifier.fillMaxSize()) {
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(horizontal = 6.dp, vertical = 6.dp)) {
            NavButton("←", "Back to capacity", true, quiet = true, onClick = onBack)
            Column(Modifier.weight(1f).padding(start = 4.dp)) {
                Text("Capacity", color = TextMuted, fontSize = 11.sp)
                val position = if (tiles.size > 1) " · ${index + 1} of ${tiles.size}" else ""
                Text("Grok$position", color = TextPrimary, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
            }
            if (tiles.size > 1) {
                NavButton("‹", "Previous: ${tiles.getOrNull(index - 1)?.title ?: "Grok tile"}", index > 0) { onSelect(tiles[index - 1].key) }
                NavButton("›", "Next: ${tiles.getOrNull(index + 1)?.title ?: "Grok tile"}", index < tiles.lastIndex) { onSelect(tiles[index + 1].key) }
            }
        }
        Column(
            Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 14.dp).padding(bottom = 20.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Column {
                Text(tile.title, color = TextPrimary, fontSize = 24.sp, fontWeight = FontWeight.Bold)
                Spacer(Modifier.height(6.dp))
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (cursor.plan.isNotBlank()) PlanChip(cursor.plan)
                    Text(
                        cursor.state, fontSize = 12.sp,
                        color = when (cursor.tone) { "healthy" -> Good; "near" -> Warn; else -> TextMuted },
                    )
                }
                if (cursor.updatedLabel.isNotBlank()) {
                    Spacer(Modifier.height(4.dp))
                    Text(cursor.updatedLabel, color = TextMuted, fontSize = 12.sp)
                }
                cursor.errors.forEach { error ->
                    Spacer(Modifier.height(6.dp))
                    Text(error, color = Danger, fontSize = 13.sp)
                }
            }
            DetailCard(border = if (cursor.errors.isNotEmpty()) Danger.copy(alpha = 0.55f) else Line) {
                Box(
                    Modifier.fillMaxWidth().semantics(mergeDescendants = true) {
                        contentDescription = "Grok, ${tile.title}. " + limited.zip(windows).joinToString(". ") { (m, w) -> windowSentence(m.label, w) }
                    },
                    contentAlignment = Alignment.Center,
                ) { GrokRing(tile, windows, 196.dp) }
                if (limited.size > 1) {
                    Spacer(Modifier.height(10.dp))
                    Text(
                        "Rings from the outside in: " + limited.take(3).joinToString(", ") { it.label },
                        color = TextMuted, fontSize = 11.sp, textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth(),
                    )
                }
            }
            DetailCard {
                Row {
                    Eyebrow(tile.group.heading.ifBlank { "Usage" })
                    Spacer(Modifier.weight(1f))
                    Text("same 0–100% scale", color = TextMuted, fontSize = 11.sp)
                }
                tile.group.meters.forEachIndexed { i, meter ->
                    Spacer(Modifier.height(if (i == 0) 12.dp else 16.dp))
                    val window = cursorWindow(meter, cursor.stale)
                    if (window != null) {
                        DetailMeter(MeterSpec(meter.label, window, emptyList(), meter.resetsAt, glyph = null), indent = false)
                    } else {
                        // No limit: the spend as reported, never a bar. One
                        // TalkBack stop, and "Last known" when out of date.
                        Column(Modifier.semantics(mergeDescendants = true) {}) {
                            KeyValue((if (cursor.stale) "Last known " else "") + meter.label, meter.valueLabel.ifBlank { "—" }, merge = false)
                            Text(cursorMeterDetail(meter), color = TextMuted, fontSize = 12.sp)
                        }
                    }
                }
            }
            // What no tile shows: groups without a limit (on-demand spend) and
            // the credit balances.
            val tileKeys = tiles.map { it.key }.toSet()
            val others = cursor.groups.filter { it.key !in tileKeys && it.meters.isNotEmpty() }
            if (others.isNotEmpty() || cursor.balances.isNotEmpty()) {
                DetailCard {
                    others.forEachIndexed { i, group ->
                        if (i > 0) Spacer(Modifier.height(12.dp))
                        Eyebrow(group.heading)
                        group.meters.forEach { meter ->
                            Column(Modifier.semantics(mergeDescendants = true) {}) {
                                KeyValue((if (cursor.stale) "Last known " else "") + meter.label, meter.valueLabel.ifBlank { "—" }, merge = false)
                                Text(cursorMeterDetail(meter), color = TextMuted, fontSize = 12.sp)
                            }
                        }
                    }
                    if (cursor.balances.isNotEmpty()) {
                        if (others.isNotEmpty()) Spacer(Modifier.height(12.dp))
                        Eyebrow("Credits")
                        cursor.balances.forEach { balance ->
                            KeyValue((if (cursor.stale) "Last known " else "") + balance.label, balance.valueLabel)
                            val expires = formatResetAt(balance.nextExpiresAt)
                            if (expires.isNotEmpty()) Text("Next expires $expires", color = TextMuted, fontSize = 12.sp)
                        }
                    }
                }
            }
            if (cursor.note.isNotBlank() || cursor.notReported.isNotEmpty()) {
                DetailCard {
                    Eyebrow("About this card")
                    if (cursor.note.isNotBlank()) {
                        Spacer(Modifier.height(8.dp))
                        Text(cursor.note, color = TextMuted, fontSize = 13.sp)
                    }
                    if (cursor.notReported.isNotEmpty()) {
                        Spacer(Modifier.height(8.dp))
                        Text("Not reported: ${cursor.notReported.joinToString(", ")}", color = TextMuted, fontSize = 12.sp)
                    }
                }
            }
        }
    }
}

@Composable
private fun NavButton(glyph: String, label: String, enabled: Boolean, quiet: Boolean = false, onClick: () -> Unit) {
    Box(
        contentAlignment = Alignment.Center,
        modifier = Modifier
            .padding(2.dp)
            .size(48.dp)
            .clip(CircleShape)
            .background(if (quiet) Color.Transparent else Panel)
            .clickable(enabled = enabled, role = Role.Button, onClickLabel = label, onClick = onClick)
            // The label alone: the glyph is drawing, not words to read out.
            .clearAndSetSemantics {
                contentDescription = label
                role = Role.Button
                if (!enabled) disabled()
            },
    ) {
        Text(glyph, color = if (enabled) TextPrimary else TextMuted.copy(alpha = 0.35f), fontSize = if (quiet) 22.sp else 26.sp)
    }
}

@Composable
private fun DetailCard(border: Color = Line, content: @Composable () -> Unit) {
    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(18.dp))
            .background(Panel)
            .border(1.dp, border, RoundedCornerShape(18.dp))
            .padding(16.dp),
    ) { content() }
}

@Composable
private fun KeyValue(key: String, value: String, merge: Boolean = true) {
    // merge = false inside a parent that already merges, so the pair and the
    // line under it are one TalkBack stop, not two.
    Row(Modifier.fillMaxWidth().padding(top = 8.dp).then(if (merge) Modifier.semantics(mergeDescendants = true) {} else Modifier)) {
        Text(key, color = TextMuted, fontSize = 13.sp)
        Spacer(Modifier.width(12.dp))
        Spacer(Modifier.weight(1f))
        Text(value, color = TextPrimary, fontSize = 13.sp, textAlign = TextAlign.End)
    }
}

@Composable
private fun MissingMeter(label: String, note: String) {
    Column(Modifier.semantics(mergeDescendants = true) {}) {
        Row {
            Text(label, color = TextPrimary, fontSize = 15.sp)
            Spacer(Modifier.weight(1f))
            Text("—", color = TextMuted, fontSize = 15.sp)
        }
        Spacer(Modifier.height(8.dp))
        Canvas(Modifier.fillMaxWidth().height(8.dp)) {
            drawLine(
                TextMuted.copy(alpha = 0.5f), Offset(0f, size.height / 2), Offset(size.width, size.height / 2),
                strokeWidth = 2.dp.toPx(), cap = StrokeCap.Round,
                pathEffect = PathEffect.dashPathEffect(floatArrayOf(0.1f, 6.dp.toPx())),
            )
        }
        Spacer(Modifier.height(4.dp))
        Text(note, color = TextMuted, fontSize = 12.sp)
    }
}

/** One bar in the detail's meter stack. [glyph] is null for model pools, which are on neither ring. */
private data class MeterSpec(
    val label: String,
    val window: RingWindow,
    /** Scheduler lines: percent and whether armed. */
    val marks: List<Pair<Int, Boolean>>,
    val resetsAt: String,
    val glyph: Boolean?,
)

private fun detailMeters(account: ProviderUsage, weekly: RingWindow?, session: RingWindow?, old: Boolean): List<MeterSpec> = buildList {
    // Out of date, the scheduler's lines come from the same old read; not drawn.
    val scheduling = account.scheduling?.takeIf { !old }
    session?.let {
        val reserve = scheduling?.reservePercent?.takeIf { r -> r > 0 }
        add(MeterSpec("5-hour", it, listOfNotNull(reserve?.let { r -> r to true }), account.session?.resetsAt.orEmpty(), glyph = false))
    }
    weekly?.let {
        add(MeterSpec(
            account.weeklyLabel.ifEmpty { "Weekly" }.removeSuffix(" allowance"), it,
            scheduling?.weeklyFloors?.map { f -> f.percent to f.armed }.orEmpty(),
            account.weekly?.resetsAt.orEmpty(), glyph = true,
        ))
    }
    account.pools.forEach { pool ->
        val kind = if (pool.role == "short") "model short" else "model weekly"
        val reserve = pool.reservePercent.takeIf { it > 0 && !old }
        add(MeterSpec("${pool.label} · $kind", ringWindow(pool, old), listOfNotNull(reserve?.let { it to true }), pool.resetsAt, glyph = null))
    }
}

/** A full-width bar on the shared 0–100 scale, with notch, gap and scheduler marks. */
@Composable
private fun DetailMeter(spec: MeterSpec, indent: Boolean = true) {
    val (label, window, marks, resetsAt, glyph) = spec
    val absolute = if (window.outOfDate || window.notStarted) "" else formatResetAt(resetsAt)
    val reset = when {
        window.outOfDate -> "Last known · out of date"
        window.notStarted -> "Starts on first use · resets 5h after"
        window.resetsInSeconds > 0 -> "Resets in ${formatCountdown(window.resetsInSeconds)}" + if (absolute.isNotEmpty()) " · $absolute" else ""
        else -> "No reset time reported"
    }
    val gapWords = when {
        window.gap != PaceGap.Unknown -> paceGapWords(window.gap)
        window.outOfDate -> ""
        else -> "pace unknown"
    }
    Column(Modifier.semantics(mergeDescendants = true) {
        contentDescription = windowSentence(label, window) + ". $reset"
    }) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            if (glyph != null) {
                WindowGlyph(glyph)
                Spacer(Modifier.width(8.dp))
            } else if (indent) {
                Spacer(Modifier.width(22.dp))
            }
            Text(label, color = TextPrimary, fontSize = 15.sp, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(
                (if (window.outOfDate) "was " else "") + "${window.remainingPercent}%",
                color = if (window.outOfDate) TextMuted else toneFor(window.remainingPercent),
                fontSize = 18.sp, fontWeight = FontWeight.Bold,
            )
            Text(" left", color = TextMuted, fontSize = 12.sp)
        }
        Spacer(Modifier.height(8.dp))
        Canvas(Modifier.fillMaxWidth().height(20.dp)) {
            val barH = 9.dp.toPx()
            val top = 3.dp.toPx()
            fun x(p: Float) = size.width * p / 100f
            drawRoundRect(Track, Offset(0f, top), Size(size.width, barH), androidx.compose.ui.geometry.CornerRadius(2.dp.toPx()))
            listOf(25f, 50f, 75f).forEach { q ->
                drawLine(Background.copy(alpha = 0.6f), Offset(x(q), top), Offset(x(q), top + barH), strokeWidth = 1.dp.toPx())
            }
            val left = window.remainingPercent.toFloat()
            val midY = top + barH / 2
            fun seg(from: Float, to: Float, color: Color, effect: PathEffect? = null) {
                if (to <= from) return
                if (effect == null) drawRect(color, Offset(x(from), top), Size(x(to) - x(from), barH))
                else drawLine(color, Offset(x(from), midY), Offset(x(to), midY), strokeWidth = barH, pathEffect = effect)
            }
            if (window.outOfDate) {
                seg(0f, left, TextMuted.copy(alpha = 0.4f))
            } else {
                val pace = paceMarkPercent(window.elapsedPercent).toFloat()
                val fill = toneFor(window.remainingPercent)
                when (val gap = window.gap) {
                    is PaceGap.Spare -> { seg(0f, pace, fill); seg(pace, left, Spare.copy(alpha = 0.16f)); seg(pace, left, Spare.copy(alpha = 0.85f), hatch()) }
                    is PaceGap.Behind -> { seg(0f, left, fill); seg(left, left + gap.points, Danger.copy(alpha = 0.2f)); seg(left, left + gap.points, Danger, hatch()) }
                    else -> seg(0f, left, fill)
                }
                marks.forEach { (p, armed) ->
                    drawLine(Danger.copy(alpha = if (armed) 1f else 0.4f), Offset(x(p.toFloat()), top + barH), Offset(x(p.toFloat()), size.height), strokeWidth = 2.dp.toPx())
                }
                if (window.gap != PaceGap.Unknown) {
                    val px = x(pace).coerceIn(2.dp.toPx(), size.width - 2.dp.toPx())
                    drawLine(Background, Offset(px, 0f), Offset(px, top + barH + 3.dp.toPx()), strokeWidth = 5.dp.toPx())
                    drawLine(TextPrimary, Offset(px, 0f), Offset(px, top + barH + 3.dp.toPx()), strokeWidth = 2.5.dp.toPx())
                }
            }
        }
        Spacer(Modifier.height(4.dp))
        Text("${100 - window.remainingPercent}% used", color = TextMuted, fontSize = 11.sp)
        Row {
            Text(reset, color = TextMuted, fontSize = 12.sp, modifier = Modifier.weight(1f))
            if (gapWords.isNotEmpty()) {
                Text(gapWords.substringBefore(" · "), color = gapColor(window.gap), fontSize = 12.sp, fontWeight = FontWeight.Medium)
            }
        }
        if (window.gap is PaceGap.Spare) {
            Text(paceGapWords(window.gap).substringAfter(" · "), color = SpareText.copy(alpha = 0.8f), fontSize = 11.sp, modifier = Modifier.align(Alignment.End))
        }
    }
}

@Composable
private fun BankedResetsCard(account: ProviderUsage) {
    val credits = account.resetCredits
    val count = credits?.available ?: account.bankedResets ?: return
    DetailCard {
        Eyebrow("Banked quota resets")
        val kinds = credits?.kinds.orEmpty().filter { it.available > 0 || it.held > 0 }
        if (kinds.isNotEmpty() && !account.isOutOfDate) {
            kinds.forEach { group ->
                val name = "${group.label} · ${group.available}" + if (group.held > 0) " (+${group.held} held)" else ""
                KeyValue(name, kindExpiryLine(group).ifEmpty { "no expiry reported" })
                group.notes.forEach { Text(it, color = TextMuted, fontSize = 11.sp, modifier = Modifier.padding(top = 2.dp)) }
            }
        } else {
            val available = if (count == 1) "1 available" else "$count available"
            if (account.isOutOfDate) {
                // An old snapshot's "next expires" may have passed: count only, marked.
                KeyValue("Last known · $available", "")
            } else {
                KeyValue(available, resetCreditsLine(account, reportedOnly = false).substringAfter(" · ", ""))
            }
        }
        Spacer(Modifier.height(10.dp))
        Text("A banked reset refills a used-up window when you spend it. Its expiry is not the window’s reset.", color = TextMuted, fontSize = 12.sp)
    }
}

@Composable
@OptIn(ExperimentalLayoutApi::class)
private fun DetailActions(account: ProviderUsage, onControlProvider: (String, String) -> Unit, onViewQueue: (String) -> Unit) {
    // Wraps rather than clips at large font sizes or on narrow phones.
    FlowRow(
        verticalArrangement = Arrangement.spacedBy(8.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        modifier = Modifier.fillMaxWidth(),
    ) {
        PillAction("View queue") { onViewQueue(account.id) }
        if (firesaleAvailable(account.id)) {
            val controls = LocalFiresale.current
            PillAction("Firesale") { controls?.onOpen?.invoke(account.id) }
        }
        PillAction(if (account.paused) "Resume" else "Pause", emphasised = true) {
            onControlProvider(account.id, if (account.paused) "resume" else "pause")
        }
        Box(Modifier.heightIn(min = 48.dp), contentAlignment = Alignment.Center) {
            Text(
                "Refresh", color = TextMuted, fontSize = 14.sp,
                modifier = Modifier
                    .clip(RoundedCornerShape(8.dp))
                    .clickable(role = Role.Button) { onControlProvider(account.id, "refresh") }
                    .heightIn(min = 48.dp)
                    .wrapContentHeight()
                    .padding(horizontal = 12.dp),
            )
        }
    }
}

@Composable
private fun PillAction(label: String, emphasised: Boolean = false, onClick: () -> Unit) {
    Text(
        label,
        color = if (emphasised) Accent else TextPrimary,
        fontSize = 14.sp,
        fontWeight = FontWeight.SemiBold,
        modifier = Modifier
            .clip(RoundedCornerShape(50))
            .background(if (emphasised) AccentSoft else Color.Transparent)
            .border(1.dp, if (emphasised) Accent.copy(alpha = 0.6f) else Line, RoundedCornerShape(50))
            .clickable(role = Role.Button, onClick = onClick)
            .heightIn(min = 48.dp)
            .wrapContentHeight()
            .padding(horizontal = 18.dp),
    )
}
