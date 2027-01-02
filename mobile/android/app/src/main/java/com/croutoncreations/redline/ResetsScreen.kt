package com.croutoncreations.redline

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.IconButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

/** Opens the Resets page from a card; null where there is none. */
internal val LocalOpenResets = staticCompositionLocalOf<(() -> Unit)?> { null }

/** The link an account's announced-reset note carries to the whole story. */
@Composable
internal fun ResetDetailsLink() {
    val open = LocalOpenResets.current ?: return
    Text("Reset details ›", color = UsedByYouText, fontSize = 12.sp, fontWeight = FontWeight.SemiBold,
        modifier = Modifier.clickable(role = Role.Button, onClick = open).padding(vertical = 8.dp))
}

/** The dismissible row above Usage. */
@Composable
internal fun ResetBanner(text: String, onOpen: () -> Unit, onDismiss: () -> Unit) {
    Surface(
        color = UsedByYouText.copy(alpha = 0.09f), shape = RoundedCornerShape(13.dp),
        border = BorderStroke(1.dp, UsedByYouText.copy(alpha = 0.4f)),
        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f).clickable(onClickLabel = "Open resets", onClick = onOpen).padding(start = 14.dp, top = 10.dp, bottom = 10.dp)) {
                Text("Resets", color = TextPrimary, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                Text(text, color = TextMuted, fontSize = 12.sp)
            }
            IconButton(onClick = onDismiss, modifier = Modifier.semantics { contentDescription = "Dismiss until something changes" }) {
                Text("×", color = TextMuted, fontSize = 20.sp)
            }
        }
    }
}

/**
 * Announced and banked resets, pending and past. [target] is the announcement
 * key or "banked" a notification named; it opens in view.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ResetsScreen(state: ResetsUiState, target: String, onClose: () -> Unit, onRefresh: () -> Unit, onFiresale: (String, String) -> Unit) {
    BackHandler(onBack = onClose)
    var tab by rememberSaveable(target) { mutableStateOf(if (target == "banked") ResetsTab.BANKED else ResetsTab.ANNOUNCED) }
    var open by rememberSaveable(target) { mutableStateOf(listOf(target)) }
    var confirming by remember { mutableStateOf<AnnouncedReset?>(null) }
    val toggle = { id: String -> open = if (id in open) open - id else open + id }
    val firesale = { reset: AnnouncedReset -> if (reset.effect.affectsSchedule) onFiresale(reset.key, "stop") else confirming = reset }
    val list = rememberLazyListState()
    val view = state.view
    // Countdowns move while the page stays open.
    MinuteTick().value

    var revealed by rememberSaveable(target) { mutableStateOf(false) }
    LaunchedEffect(target, view) {
        // The page on hand can predate the alert: keep looking until it is listed.
        if (view == null || revealed) return@LaunchedEffect
        val past = view.announced.recent.indexOfFirst { it.key == target }
        // The list is: "Pending", its cards (or one empty note), "Recent", rows.
        val pending = view.announced.pending.indexOfFirst { it.key == target }
        revealed = past >= 0 || pending >= 0
        if (past >= 0) list.scrollToItem(past + 2 + view.announced.pending.size.coerceAtLeast(1))
        else if (pending > 0) list.scrollToItem(pending + 1)
    }

    Surface(color = Background, modifier = Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize()) {
            Row(Modifier.fillMaxWidth().background(Panel).padding(horizontal = 8.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                TextButton(onClick = onClose) { Text("‹ Usage", color = Accent, fontSize = 14.sp) }
                Text("Resets", color = TextPrimary, fontWeight = FontWeight.Bold, fontSize = 16.sp, modifier = Modifier.semantics { heading() })
            }
            if (state.notSupported) {
                Text("Update Redline on your computer to see resets here.", color = TextMuted, modifier = Modifier.padding(24.dp))
                return@Column
            }
            Row(Modifier.fillMaxWidth().padding(12.dp).background(Panel, RoundedCornerShape(10.dp)).padding(3.dp)) {
                val held = view?.banked?.available?.sumOf { it.count } ?: 0
                TabButton("Announced", view?.announced?.pending?.size ?: 0, tab == ResetsTab.ANNOUNCED, Modifier.weight(1f)) { tab = ResetsTab.ANNOUNCED }
                TabButton("Banked", held, tab == ResetsTab.BANKED, Modifier.weight(1f)) { tab = ResetsTab.BANKED }
            }
            state.error?.let { Text(it, color = Warn, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp)) }
            PullToRefreshBox(isRefreshing = state.loading, onRefresh = onRefresh, modifier = Modifier.weight(1f).fillMaxWidth()) {
                LazyColumn(Modifier.fillMaxSize().padding(horizontal = 12.dp), state = list, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (view == null) return@LazyColumn
                    if (tab == ResetsTab.ANNOUNCED) {
                        item { Heading("Pending") }
                        if (view.announced.pending.isEmpty()) item {
                            if (view.monitoring) Empty("No announced resets pending", "Public posts about resets for everyone will appear here.")
                            else Empty("Reset monitoring is off", "Turn on reset_signals in the config file on your computer.")
                        }
                        items(view.announced.pending, key = { "pending:" + it.key }) { reset ->
                            PendingCard(reset, reset.key == target, state.working) { firesale(reset) }
                        }
                        item { Heading("Recent") }
                        if (view.announced.recent.isEmpty()) item { NoHistory() }
                        items(view.announced.recent, key = { it.key }) { reset -> PastAnnouncement(reset, reset.key in open, state.working, { firesale(reset) }) { toggle(reset.key) } }
                    } else {
                        item { Heading("Available") }
                        if (view.banked.available.isEmpty()) item { Empty("No banked resets available", "Resets granted to your accounts will appear here.") }
                        items(view.banked.available, key = { "account:" + it.account }) { BankedCard(it) }
                        item { Heading("Recent · 30 days") }
                        if (view.banked.recent.isEmpty()) item { NoHistory() }
                        items(view.banked.recent, key = { it.id }) { past ->
                            PastRow(accountName(past.provider, past.label, past.account), resetTime(past.at), past.status, past.id in open, { toggle(past.id) }) {
                                Text(past.detail, color = TextMuted, fontSize = 13.sp)
                            }
                        }
                    }
                    item { Box(Modifier.padding(8.dp)) }
                }
            }
        }
    }
    confirming?.let { reset ->
        AlertDialog(
            onDismissRequest = { confirming = null }, containerColor = PanelRaised,
            title = { Text("Start a firesale?", color = TextPrimary) },
            text = { Text("Queued jobs on the accounts this reset covers can start right away.", color = TextMuted) },
            confirmButton = { TextButton(onClick = { confirming = null; onFiresale(reset.key, "start") }) { Text("Start", color = Accent) } },
            dismissButton = { TextButton(onClick = { confirming = null }) { Text("Cancel", color = TextMuted) } },
        )
    }
}

@Composable
private fun TabButton(label: String, count: Int, selected: Boolean, modifier: Modifier, onClick: () -> Unit) {
    Box(
        modifier.background(if (selected) Line else Color.Transparent, RoundedCornerShape(8.dp))
            .selectable(selected, role = Role.Tab, onClick = onClick).heightIn(min = 48.dp),
        Alignment.Center,
    ) { Text(if (count > 0) "$label · $count" else label, color = if (selected) TextPrimary else TextMuted, fontSize = 14.sp) }
}

@Composable
private fun Heading(text: String) =
    Text(text, color = TextMuted, fontSize = 12.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.padding(top = 8.dp).semantics { heading() })

@Composable
private fun NoHistory() = Text("Nothing in the recent history.", color = TextMuted, fontSize = 13.sp)

@Composable
private fun Empty(title: String, detail: String) = ResetCard {
    Text(title, color = TextPrimary, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
    Text(detail, color = TextMuted, fontSize = 13.sp)
}

@Composable
private fun ResetCard(border: Color = Line, content: @Composable () -> Unit) {
    Surface(color = Panel, shape = RoundedCornerShape(13.dp), border = BorderStroke(1.dp, border), modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(15.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) { content() }
    }
}

@Composable
private fun StatusTag(status: String) {
    val (text, color) = when (status) {
        "promised" -> "Promised" to UsedByYouText
        "scheduled" -> "Scheduled" to UsedByYouText
        "completed" -> "Reported complete" to Good
        "superseded" -> "Later reset reported" to Good
        "redeemed" -> "Redeemed" to Good
        "unconfirmed" -> "Not confirmed" to Warn
        "expired" -> "Expired" to Warn
        "withdrawn" -> "Withdrawn" to TextMuted
        "gone" -> "No longer available" to TextMuted
        else -> status to TextMuted
    }
    Text(text, color = color, fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
}

@Composable
private fun Effect(effect: ResetEffect) {
    val at = effect.at?.let { " · ${resetTime(it)}" }.orEmpty()
    Text((if (effect.affectsSchedule) "Changing the schedule" else "Not affecting scheduling") + at, color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
    if (effect.detail.isNotEmpty()) Text(effect.detail, color = TextMuted, fontSize = 13.sp)
}

@Composable
private fun Source(reset: AnnouncedReset) {
    if (reset.quote.isNotEmpty()) Column(Modifier.fillMaxWidth().background(PanelRaised, RoundedCornerShape(9.dp)).padding(12.dp)) {
        Text(if (reset.quoteOriginal) "“${reset.quote}”" else reset.quote, color = TextPrimary, fontSize = 14.sp)
        val author = reset.author.takeIf { it.isNotEmpty() }?.let { "@$it" }
        val from = if (reset.quoteOriginal) listOf(author ?: "Original post")
            else listOf("Summary from ${reset.quoteFeed.ifEmpty { "a tracker" }}", author?.let { "about a post by $it" })
        Text((from + reset.publishedAt?.let { "posted ${resetTime(it)}" }).filterNotNull().joinToString(" · "), color = TextMuted, fontSize = 12.sp)
    }
    else {
        // The public app links the post instead of copying its text.
        val by = "Announced by " + reset.author.takeIf { it.isNotEmpty() }?.let { "@$it" }.orEmpty().ifEmpty { "a public post" }
        Text(listOfNotNull(by, reset.publishedAt?.let { "posted ${resetTime(it)}" }).joinToString(" · "), color = TextPrimary, fontSize = 13.sp)
    }
    if (reset.feeds.isNotEmpty()) Text("Reported by ${reset.feeds.joinToString(", ")}", color = TextMuted, fontSize = 12.sp)
    for (link in reset.sourceUrls) Link("Data: ${link.removePrefix("https://").trimEnd('/')}", link)
}

@Composable
private fun Link(text: String, url: String) {
    if (!url.startsWith("https://", ignoreCase = true)) return
    val handler = LocalUriHandler.current
    val context = LocalContext.current
    Text(text, color = UsedByYouText, fontSize = 13.sp,
        modifier = Modifier.clickable(role = Role.Button) { openFeedLink(handler, context, url) }.padding(vertical = 8.dp))
}

@Composable
private fun PendingCard(reset: AnnouncedReset, highlighted: Boolean, working: Boolean, onFiresale: () -> Unit) = ResetCard(if (highlighted) UsedByYouText else Line) {
    Row { Text(reset.product, color = TextMuted, fontSize = 13.sp, modifier = Modifier.weight(1f)); StatusTag(reset.status) }
    Text(reset.expectedBy?.let { "Expected by ${resetTime(it)}" } ?: "No time given", color = TextPrimary, fontSize = 19.sp, fontWeight = FontWeight.SemiBold)
    Text(listOf(resetCountdown(reset.expectedBy), "not confirmed for your account").filter { it.isNotEmpty() }.joinToString(" · "), color = TextMuted, fontSize = 13.sp)
    Source(reset)
    Effect(reset.effect)
    FiresaleButton(reset, working, onFiresale)
    Link("Read original post ↗", reset.url)
}

@Composable
private fun FiresaleButton(reset: AnnouncedReset, working: Boolean, onClick: () -> Unit) {
    val running = reset.effect.affectsSchedule
    if (running || reset.canStartFiresale) Button(onClick = onClick, enabled = !working,
        colors = ButtonDefaults.buttonColors(containerColor = if (running) Line else Accent, contentColor = TextPrimary)) {
        Text(if (running) "Stop firesale" else "Start firesale")
    }
}

@Composable
private fun PastAnnouncement(reset: AnnouncedReset, open: Boolean, working: Boolean, onFiresale: () -> Unit, onToggle: () -> Unit) {
    val due = reset.expectedBy?.takeIf { reset.status == "unconfirmed" }
    val time = due?.let { "Due ${resetTime(it)}" } ?: resetTime(reset.resolvedAt ?: reset.firstSeenAt)
    PastRow(reset.product, time, reset.status, open, onToggle) {
        Source(reset)
        Text(when (reset.status) {
            "completed" -> "Trackers reported this reset complete. That does not confirm it reached your accounts."
            "superseded" -> "Trackers later reported a completed reset."
            "withdrawn" -> "The announcement was withdrawn or corrected."
            else -> if (due != null) "The deadline passed without a completion report." else "No time was given, and no completion was reported."
        }, color = TextMuted, fontSize = 13.sp)
        // A reset reported done can still be on its way to an account.
        if (reset.effect.affectsSchedule || reset.canStartFiresale) {
            Effect(reset.effect)
            FiresaleButton(reset, working, onFiresale)
        }
        Link("Read original post ↗", reset.url)
    }
}

@Composable
private fun PastRow(title: String, time: String, status: String, open: Boolean, onToggle: () -> Unit, content: @Composable () -> Unit) {
    Surface(color = Panel, shape = RoundedCornerShape(13.dp), border = BorderStroke(1.dp, Line), modifier = Modifier.fillMaxWidth()) {
        Column {
            Row(
                Modifier.fillMaxWidth().clickable(onClick = onToggle).semantics { stateDescription = if (open) "Expanded" else "Collapsed" }.padding(14.dp),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Column(Modifier.weight(1f)) {
                    Text(title, color = TextPrimary, fontSize = 14.sp)
                    Text(time, color = TextMuted, fontSize = 12.sp)
                }
                StatusTag(status)
                Text(if (open) "⌄" else "›", color = TextMuted, fontSize = 16.sp)
            }
            if (open) Column(Modifier.padding(start = 14.dp, end = 14.dp, bottom = 14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) { content() }
        }
    }
}

private fun accountName(provider: String, label: String, account: String) =
    provider.replaceFirstChar(Char::uppercase) + " · " + label.ifEmpty { account }

private val resetKinds = mapOf("full" to "Full", "weekly" to "Weekly", "session" to "5-hour", "fable" to "Fable", "opus" to "Opus", "sonnet" to "Sonnet")

@Composable
private fun BankedCard(account: BankedAccount) = ResetCard {
    Text(accountName(account.provider, account.label, account.account), color = TextMuted, fontSize = 13.sp)
    Text(account.title, color = TextPrimary, fontSize = 19.sp, fontWeight = FontWeight.SemiBold)
    for (entry in account.resets) {
        val expiry = entry.expiresAt?.let { at -> listOf("Expires ${resetTime(at)}", resetCountdown(at)).filter { it.isNotEmpty() }.joinToString(" · ") } ?: "No expiry reported"
        Text(listOfNotNull("${entry.count} ×".takeIf { entry.count > 1 }, resetKinds[entry.kind]?.let { "$it ·" }, expiry).joinToString(" "), color = TextMuted, fontSize = 13.sp)
        if (entry.note.isNotEmpty()) Text(entry.note, color = Warn, fontSize = 12.sp)
    }
    if (account.stale) Text("From an older usage reading", color = Warn, fontSize = 12.sp)
    Effect(account.effect)
}
