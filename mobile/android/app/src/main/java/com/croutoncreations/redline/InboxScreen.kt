package com.croutoncreations.redline

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.RadioButton
import androidx.compose.material3.RadioButtonDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.time.Duration
import java.time.Instant
import kotlinx.coroutines.delay

/** Everything the inbox can ask of its view model. */
data class InboxActions(
    val onRetry: () -> Unit,
    val onSelectFilter: (InboxFilter) -> Unit,
    val onMarkAllRead: () -> Unit,
    val onQueue: (String) -> Unit,
    val onQueueOn: (String, String) -> Unit,
    val onOpenAccounts: (String) -> Unit,
    val onCloseAccounts: () -> Unit,
    val onSnooze: (String, String) -> Unit,
    val onDismiss: (String) -> Unit,
    val onUndo: (String) -> Unit,
    val onRestore: (String) -> Unit,
    val onDismissMessage: () -> Unit,
    val onOpenReview: (String) -> Unit,
    val onCloseReview: () -> Unit,
    val onSelectReviewTab: (ReviewTab) -> Unit,
    val onEditPrompt: (String) -> Unit,
    val onEditNote: (String) -> Unit,
    val onChooseReviewAccount: (String) -> Unit,
    val onSavePrompt: () -> Unit,
    val onResetPrompt: () -> Unit,
    val onQueueReviewed: () -> Unit,
    val onMarkRead: (String) -> Unit = {},
)

/**
 * Follow-ups proposed by finished runs, grouped by run, each one tap from
 * Queue, Snooze or Dismiss. Matches the mobile web Inbox tab.
 */
@Composable
fun InboxScreen(state: InboxUiState, actions: InboxActions) {
    val review = state.review
    val reviewItem = state.reviewItem
    Surface(color = Background, modifier = Modifier.fillMaxSize()) {
        Box(Modifier.fillMaxSize()) {
            if (review != null && reviewItem != null) {
                ReviewScreen(state, review, reviewItem, actions)
            } else {
                Column(Modifier.fillMaxSize()) {
                    InboxHeader(state, actions)
                    when {
                        state.list == null && state.failure != null -> InboxFailure(state.failure, actions.onRetry)
                        state.list == null -> InboxWork()
                        state.list.items.isEmpty() -> InboxEmpty(state.filter)
                        else -> InboxList(state, actions)
                    }
                }
            }
            state.message?.let { message ->
                InboxSnackbar(message, actions, Modifier.align(Alignment.BottomCenter))
            }
        }
    }
    state.sheetFor?.let { id -> AccountSheet(id, state, actions) }
}

@Composable
private fun InboxHeader(state: InboxUiState, actions: InboxActions) {
    Column(
        Modifier
            .fillMaxWidth()
            .background(Panel)
            .padding(horizontal = 16.dp, vertical = 12.dp),
    ) {
        Text("NEEDS A DECISION", color = Accent, fontSize = 10.sp, fontWeight = FontWeight.Bold, letterSpacing = 1.sp)
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("Inbox", color = TextPrimary, fontWeight = FontWeight.Bold, fontSize = 16.sp, modifier = Modifier.semantics { heading() })
            Spacer(Modifier.weight(1f))
            if (state.failure != null && state.list != null) {
                Text("Offline", color = Warn, fontSize = 12.sp)
                Spacer(Modifier.width(12.dp))
            }
            InboxTextButton(
                "Mark all as read",
                enabled = state.badge > 0 && "all" !in state.working,
                color = Accent,
                onClick = actions.onMarkAllRead,
            )
        }
        Spacer(Modifier.height(4.dp))
        Row(Modifier.selectableGroup(), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            InboxFilter.entries.forEach { filter ->
                val selected = filter == state.filter
                val count = when (filter) {
                    InboxFilter.OPEN -> state.summary.open
                    InboxFilter.SNOOZED -> state.summary.snoozed
                    InboxFilter.DONE -> 0
                }
                // The chip stays compact; its touch target is the full 48dp.
                Box(
                    Modifier
                        .minimumInteractiveComponentSize()
                        .selectable(selected = selected, role = Role.Tab) { actions.onSelectFilter(filter) },
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        if (count > 0) "${filter.label} · $count" else filter.label,
                        color = if (selected) Accent else TextMuted,
                        fontSize = 12.sp,
                        fontWeight = if (selected) FontWeight.Bold else FontWeight.Normal,
                        modifier = Modifier
                            .clip(RoundedCornerShape(20.dp))
                            .background(if (selected) AccentSoft else Background)
                            .border(1.dp, if (selected) Accent else Line, RoundedCornerShape(20.dp))
                            .padding(horizontal = 12.dp, vertical = 6.dp),
                    )
                }
            }
        }
    }
}

@Composable
private fun InboxList(state: InboxUiState, actions: InboxActions) {
    LazyColumn(
        contentPadding = PaddingValues(start = 12.dp, end = 12.dp, top = 12.dp, bottom = 72.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        state.groups.forEach { group ->
            item(key = "run:${group.runId}") {
                Text(
                    "${group.taskName} · ${group.items.size}".uppercase(),
                    color = TextMuted,
                    fontSize = 10.sp,
                    fontWeight = FontWeight.Bold,
                    letterSpacing = 1.sp,
                    modifier = Modifier.padding(top = 6.dp, start = 4.dp),
                )
            }
            items(group.items, key = { it.id }) { item ->
                FollowupCard(item, state, actions = actions)
            }
        }
    }
}

@Composable
private fun FollowupCard(item: Followup, state: InboxUiState, actions: InboxActions) {
    val working = item.id in state.working
    val tone = severityColor(item.severity)
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(Panel)
            .border(1.dp, Line, RoundedCornerShape(12.dp))
            .clickable(onClickLabel = "Review") { actions.onOpenReview(item.id) },
    ) {
        // Unread items carry a bar in their severity's colour; read ones none.
        Box(Modifier.width(3.dp).fillMaxHeight().heightIn(min = 120.dp).background(if (item.read) Color.Transparent else tone))
        Column(Modifier.padding(14.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                SeverityPill(item.severity)
                if (item.edited) {
                    Spacer(Modifier.width(6.dp))
                    Text("prompt edited", color = Warn, fontSize = 10.sp)
                }
                Spacer(Modifier.weight(1f))
                Text(
                    listOfNotNull(
                        followupAge(item.createdAt, Instant.now()),
                        if (item.seenCount > 1) "seen ${item.seenCount}×" else null,
                    ).joinToString(" · "),
                    color = TextMuted, fontSize = 11.sp,
                )
            }
            Spacer(Modifier.height(8.dp))
            Text(item.title, color = TextPrimary, fontSize = 15.sp, fontWeight = FontWeight.Bold)
            if (item.finding.summary.isNotBlank()) {
                Spacer(Modifier.height(4.dp))
                Text(item.finding.summary, color = TextMuted, fontSize = 13.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
            followupStateLine(item)?.let {
                Spacer(Modifier.height(6.dp))
                Text(it, color = TextMuted, fontSize = 12.sp)
            }
            if (item.isOpen) {
                Spacer(Modifier.height(12.dp))
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (state.requireReview) {
                        // "Require review" is on: every prompt is read before it runs.
                        InboxPrimaryButton(
                            if (working) "Working…" else "Review",
                            enabled = !working,
                            onClick = { actions.onOpenReview(item.id) },
                            modifier = Modifier.weight(1f),
                        )
                    } else {
                        val account = state.targets[item.id]?.takeIf { it.defaultProfileId.isNotBlank() }?.defaultRowTitle
                        QueueSplitButton(
                            label = if (working) "Working…" else "Queue",
                            description = "Queue \"${item.title}\" on " + (account ?: "your default account"),
                            enabled = !working,
                            onQueue = { actions.onQueue(item.id) },
                            onPick = { actions.onOpenAccounts(item.id) },
                            modifier = Modifier.weight(1f),
                        )
                    }
                    SnoozeButton(enabled = !working) { duration -> actions.onSnooze(item.id, duration) }
                    InboxTextButton("Dismiss", enabled = !working, color = TextMuted) { actions.onDismiss(item.id) }
                }
            } else if (item.state == "dismissed" || item.state == "expired") {
                Spacer(Modifier.height(8.dp))
                InboxOutlinedButton(if (working) "Working…" else "Restore", enabled = !working) { actions.onRestore(item.id) }
            }
        }
    }
}

/** Where a follow-up outside the open list went. */
private fun followupStateLine(item: Followup): String? = when (item.state) {
    "snoozed" -> "Snoozed" + (item.snoozedUntil?.let { until ->
        runCatching { " until " + firesaleDeadline(until) }.getOrDefault("")
    } ?: "")
    "queued" -> "Queued" // The saved preferred profile does not identify the eventual runner.
    "dismissed" -> "Dismissed" + (item.dismissedReason.takeIf { it.isNotBlank() }?.let { ": \"$it\"" } ?: "")
    "expired" -> "Expired"
    else -> null
}

/** "41m", "3h", "2d" since the follow-up was proposed. */
internal fun followupAge(createdAt: String, now: Instant): String? {
    val created = runCatching { Instant.parse(createdAt) }.getOrNull() ?: return null
    val age = Duration.between(created, now)
    return when {
        age.toMinutes() < 1 -> "now"
        age.toHours() < 1 -> "${age.toMinutes()}m"
        age.toDays() < 1 -> "${age.toHours()}h"
        else -> "${age.toDays()}d"
    }
}

private fun severityColor(severity: String): Color = when (severity) {
    "critical", "high" -> Danger
    "medium" -> Warn
    else -> TextMuted
}

@Composable
private fun SeverityPill(severity: String) {
    val tone = severityColor(severity)
    Text(
        severity.uppercase(),
        color = tone,
        fontSize = 10.sp,
        fontWeight = FontWeight.Bold,
        fontFamily = FontFamily.Monospace,
        modifier = Modifier
            .clip(RoundedCornerShape(4.dp))
            .border(1.dp, tone.copy(alpha = 0.6f), RoundedCornerShape(4.dp))
            .padding(horizontal = 6.dp, vertical = 2.dp),
    )
}

/** Queue on the default account; the ▾ opens the account picker for this one item. */
@Composable
private fun QueueSplitButton(
    label: String,
    description: String,
    enabled: Boolean,
    onQueue: () -> Unit,
    onPick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    Row(modifier.heightIn(min = 48.dp).clip(RoundedCornerShape(8.dp)).background(if (enabled) Accent else Line)) {
        Box(
            Modifier
                .weight(1f)
                .heightIn(min = 48.dp)
                .clickable(enabled = enabled, role = Role.Button, onClick = onQueue)
                .semantics { contentDescription = description },
            contentAlignment = Alignment.Center,
        ) { Text(label, color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.Bold) }
        Box(Modifier.width(1.dp).height(48.dp).background(Background.copy(alpha = 0.3f)))
        Box(
            Modifier
                .width(48.dp)
                .height(48.dp)
                .clickable(enabled = enabled, role = Role.Button, onClick = onPick)
                .semantics { contentDescription = "Choose account" },
            contentAlignment = Alignment.Center,
        ) { Text("▾", color = TextPrimary, fontSize = 13.sp) }
    }
}

/** A filled button at least 48dp tall: the inbox's main action. */
@Composable
private fun InboxPrimaryButton(label: String, enabled: Boolean, onClick: () -> Unit, modifier: Modifier = Modifier) {
    Box(
        modifier
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(8.dp))
            .background(if (enabled) Accent else Line)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(horizontal = 12.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(label, color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

/** A bordered button at least 48dp tall. */
@Composable
private fun InboxOutlinedButton(label: String, enabled: Boolean, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Box(
        modifier
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(8.dp))
            .border(1.dp, Line, RoundedCornerShape(8.dp))
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(horizontal = 14.dp),
        contentAlignment = Alignment.Center,
    ) { Text(label, color = if (enabled) TextPrimary else TextMuted, fontSize = 13.sp) }
}

/** A text-only button with a 48dp touch target. */
@Composable
private fun InboxTextButton(label: String, enabled: Boolean, color: Color, onClick: () -> Unit) {
    Box(
        Modifier
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(8.dp))
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(horizontal = 10.dp),
        contentAlignment = Alignment.Center,
    ) { Text(label, color = if (enabled) color else TextMuted, fontSize = 13.sp, fontWeight = FontWeight.Medium) }
}

@Composable
private fun SnoozeButton(enabled: Boolean, onSnooze: (String) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box {
        InboxOutlinedButton("Snooze", enabled = enabled) { open = true }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }, modifier = Modifier.background(PanelRaised)) {
            followupSnoozeChoices.forEach { (duration, label) ->
                DropdownMenuItem(
                    text = { Text(label, color = TextPrimary) },
                    onClick = { open = false; onSnooze(duration) },
                )
            }
        }
    }
}

/**
 * The per-item account picker, as on mobile web: the default rule first,
 * then each account, chosen by radio and confirmed with Queue job.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AccountSheet(id: String, state: InboxUiState, actions: InboxActions) {
    val targets = state.targets[id]
    val item = state.list?.items?.find { it.id == id }
    // "" is the default row; null until the accounts arrive.
    var chosen by remember(id) { mutableStateOf<String?>(null) }
    LaunchedEffect(targets) {
        if (targets != null && chosen == null) {
            chosen = if (targets.defaultProfileId.isNotBlank()) "" else targets.targets.firstOrNull { it.available }?.profileId
        }
    }
    ModalBottomSheet(onDismissRequest = actions.onCloseAccounts, containerColor = Panel, contentColor = TextPrimary) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 20.dp).padding(bottom = 24.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text("Queue on…", fontSize = 20.sp, fontWeight = FontWeight.Bold, modifier = Modifier.semantics { heading() })
            item?.let { Text(it.title, color = TextMuted, fontSize = 13.sp) }
            if (targets == null) {
                Box(Modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(color = Accent)
                }
            } else {
                Column(Modifier.selectableGroup(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    AccountOption(
                        title = targets.defaultRowTitle,
                        detail = "default · " + targets.defaultRowDetail,
                        selected = chosen == "",
                        enabled = targets.defaultProfileId.isNotBlank(),
                    ) { chosen = "" }
                    targets.targets.forEach { target ->
                        AccountOption(
                            title = target.label,
                            detail = target.detail + if (target.source) " · source run" else "",
                            selected = chosen == target.profileId,
                            enabled = target.available,
                        ) { chosen = target.profileId }
                    }
                }
            }
            Text("Applies to this follow-up only.", color = TextMuted, fontSize = 12.sp)
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                Spacer(Modifier.weight(1f))
                InboxTextButton("Cancel", enabled = true, color = TextPrimary, onClick = actions.onCloseAccounts)
                val ready = chosen != null && id !in state.working
                InboxPrimaryButton(
                    if (state.requireReview) "Review" else "Queue job",
                    enabled = ready,
                    onClick = { chosen?.let { actions.onQueueOn(id, it) } },
                )
            }
        }
    }
}

@Composable
private fun AccountOption(title: String, detail: String, selected: Boolean, enabled: Boolean, onSelect: () -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 56.dp)
            .clip(RoundedCornerShape(10.dp))
            .background(if (selected) AccentSoft else PanelRaised)
            .border(1.dp, if (selected) Accent else Color.Transparent, RoundedCornerShape(10.dp))
            .selectable(selected = selected, enabled = enabled, role = Role.RadioButton, onClick = onSelect)
            .padding(horizontal = 6.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        RadioButton(
            selected = selected, onClick = null, enabled = enabled,
            colors = RadioButtonDefaults.colors(selectedColor = Accent, unselectedColor = TextMuted),
            modifier = Modifier.padding(horizontal = 8.dp),
        )
        Column(Modifier.weight(1f)) {
            Text(title, color = if (enabled) TextPrimary else TextMuted, fontSize = 14.sp, fontWeight = FontWeight.Medium)
            Text(detail, color = TextMuted, fontSize = 12.sp)
        }
    }
}

@Composable
private fun InboxSnackbar(message: InboxMessage, actions: InboxActions, modifier: Modifier) {
    // A snackbar, not a dialog: it goes away on its own.
    LaunchedEffect(message) {
        delay(if (message.undoId != null) 8_000 else 4_000)
        actions.onDismissMessage()
    }
    Row(
        modifier
            .padding(12.dp)
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(PanelRaised)
            .border(1.dp, if (message.undoId != null) Good.copy(alpha = 0.5f) else Line, RoundedCornerShape(10.dp))
            .padding(start = 14.dp, end = 4.dp, top = 4.dp, bottom = 4.dp)
            .heightIn(min = 48.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(message.text, color = TextPrimary, fontSize = 13.sp, modifier = Modifier.weight(1f))
        message.undoId?.let { id ->
            InboxTextButton("Undo", enabled = true, color = Good) { actions.onUndo(id) }
        }
    }
}

@Composable
private fun ReviewScreen(state: InboxUiState, review: InboxReview, item: Followup, actions: InboxActions) {
    BackHandler(onBack = actions.onCloseReview)
    val working = item.id in state.working
    val targets = state.targets[item.id]
    Column(Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxWidth().background(Panel).padding(horizontal = 16.dp, vertical = 12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                InboxTextButton("‹ Inbox", enabled = true, color = TextPrimary, onClick = actions.onCloseReview)
                Spacer(Modifier.weight(1f))
                if (!item.read) {
                    InboxTextButton("Mark read", enabled = !working, color = TextMuted, onClick = { actions.onMarkRead(item.id) })
                }
                state.reviewPosition?.let { (position, total) ->
                    Text("$position of $total", color = TextMuted, fontSize = 11.sp)
                }
            }
            Spacer(Modifier.height(4.dp))
            Row(verticalAlignment = Alignment.CenterVertically) {
                SeverityPill(item.severity)
                Spacer(Modifier.weight(1f))
                if (state.reviewEdited) Text("Edited", color = Warn, fontSize = 11.sp)
            }
            Spacer(Modifier.height(6.dp))
            Text(item.title, color = TextPrimary, fontSize = 17.sp, fontWeight = FontWeight.Bold)
            Spacer(Modifier.height(10.dp))
            Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).border(1.dp, Line, RoundedCornerShape(8.dp))) {
                ReviewTab.entries.forEach { tab ->
                    val selected = tab == review.tab
                    Box(
                        Modifier
                            .weight(1f)
                            .heightIn(min = 48.dp)
                            .background(if (selected) AccentSoft else Color.Transparent)
                            .selectable(selected = selected, role = Role.Tab) { actions.onSelectReviewTab(tab) },
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            if (tab == ReviewTab.FINDING) "FINDING" else "AGENT PROMPT",
                            color = if (selected) Accent else TextMuted,
                            fontSize = 11.sp, fontWeight = FontWeight.Bold, letterSpacing = 1.sp,
                        )
                    }
                }
            }
        }
        Column(
            Modifier
                .weight(1f)
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(16.dp),
        ) {
            when (review.tab) {
                ReviewTab.FINDING -> FindingTab(item)
                ReviewTab.PROMPT -> PromptTab(state, review, item, working, actions)
            }
        }
        if (item.isOpen) {
            Row(
                Modifier.fillMaxWidth().background(Panel).padding(12.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                var accountsOpen by remember { mutableStateOf(false) }
                Box {
                    InboxOutlinedButton("Account ▾", enabled = targets != null) { accountsOpen = true }
                    DropdownMenu(expanded = accountsOpen, onDismissRequest = { accountsOpen = false }, modifier = Modifier.background(PanelRaised)) {
                        DropdownMenuItem(
                            enabled = targets?.defaultProfileId?.isNotBlank() == true,
                            text = {
                                Column {
                                    Text(targets?.defaultRowTitle.orEmpty(), color = TextPrimary)
                                    Text(targets?.defaultRowDetail.orEmpty(), color = TextMuted, fontSize = 11.sp)
                                }
                            },
                            onClick = { accountsOpen = false; actions.onChooseReviewAccount("") },
                        )
                        targets?.targets?.forEach { target ->
                            DropdownMenuItem(
                                enabled = target.available,
                                text = {
                                    Column {
                                        Text(target.label, color = if (target.available) TextPrimary else TextMuted)
                                        Text(target.detail, color = TextMuted, fontSize = 11.sp)
                                    }
                                },
                                onClick = { accountsOpen = false; actions.onChooseReviewAccount(target.profileId) },
                            )
                        }
                    }
                }
                val account = if (review.profileId.isNotBlank()) targets?.labelFor(review.profileId) ?: review.profileId
                else targets?.defaultRowTitle.orEmpty()
                InboxPrimaryButton(
                    if (working) "Working…" else if (account.isBlank()) "Queue job" else "Queue job · $account",
                    enabled = !working && review.draft.isNotBlank(),
                    onClick = actions.onQueueReviewed,
                    modifier = Modifier.weight(1f),
                )
            }
        }
    }
}

@Composable
private fun FindingTab(item: Followup) {
    val uriHandler = LocalUriHandler.current
    Text("WHAT IT FOUND", color = Accent, fontSize = 10.sp, fontWeight = FontWeight.Bold, letterSpacing = 1.sp)
    Spacer(Modifier.height(8.dp))
    val tags = listOf(item.kind, item.size.takeIf { it.isNotBlank() }?.let { "$it job" }.orEmpty()).filter { it.isNotBlank() }
    if (tags.isNotEmpty()) {
        Text(tags.joinToString(" · "), color = TextMuted, fontSize = 12.sp)
        Spacer(Modifier.height(8.dp))
    }
    Text(item.finding.summary, color = TextPrimary, fontSize = 14.sp)
    if (item.finding.evidence.isNotEmpty()) {
        Spacer(Modifier.height(14.dp))
        Text("EVIDENCE", color = TextMuted, fontSize = 10.sp, fontWeight = FontWeight.Bold, letterSpacing = 1.sp)
        Spacer(Modifier.height(4.dp))
        item.finding.evidence.forEach { line -> Text("• $line", color = TextPrimary, fontSize = 13.sp) }
    }
    if (item.finding.impact.isNotBlank()) {
        Spacer(Modifier.height(14.dp))
        Text("IMPACT", color = TextMuted, fontSize = 10.sp, fontWeight = FontWeight.Bold, letterSpacing = 1.sp)
        Spacer(Modifier.height(4.dp))
        Text(item.finding.impact, color = TextPrimary, fontSize = 13.sp)
    }
    Spacer(Modifier.height(14.dp))
    if (item.reportUrl.startsWith("https://") || item.reportUrl.startsWith("http://")) {
        InboxTextButton("Full report ↗", enabled = true, color = Accent) { uriHandler.openUri(item.reportUrl) }
    }
    Text(
        listOfNotNull(
            "Source run ${item.runId.take(8)}",
            "seen ${maxOf(item.seenCount, 1)}×",
            item.expiresAt?.let { "expires ${firesaleDeadline(it)}" },
        ).joinToString(" · "),
        color = TextMuted, fontSize = 11.sp,
    )
}

@Composable
private fun PromptTab(state: InboxUiState, review: InboxReview, item: Followup, working: Boolean, actions: InboxActions) {
    val fieldColors = OutlinedTextFieldDefaults.colors(
        focusedTextColor = TextPrimary, unfocusedTextColor = TextPrimary,
        focusedBorderColor = Accent, unfocusedBorderColor = Line,
        focusedLabelColor = TextMuted, unfocusedLabelColor = TextMuted,
    )
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text("AGENT PROMPT", color = Accent, fontSize = 10.sp, fontWeight = FontWeight.Bold, letterSpacing = 1.sp)
        Spacer(Modifier.weight(1f))
        val canSave = item.isOpen && !working && review.draft != item.prompt
        InboxTextButton("Save draft", enabled = canSave, color = Accent, onClick = actions.onSavePrompt)
        if (state.reviewEdited || item.edited) {
            InboxTextButton("Reset", enabled = !working && item.isOpen, color = Accent) {
                // An unsaved edit just goes back; a saved one is reset on the desktop.
                if (item.edited) actions.onResetPrompt() else actions.onEditPrompt(item.proposedPrompt)
            }
        }
    }
    Spacer(Modifier.height(8.dp))
    OutlinedTextField(
        value = review.draft,
        onValueChange = actions.onEditPrompt,
        isError = review.draft.isBlank(),
        supportingText = if (review.draft.isBlank()) ({ Text("Enter a prompt before queueing.") }) else null,
        enabled = item.isOpen,
        textStyle = TextStyle(fontFamily = FontFamily.Monospace, fontSize = 12.sp, color = TextPrimary),
        colors = fieldColors,
        modifier = Modifier.fillMaxWidth().heightIn(min = 240.dp),
    )
    Spacer(Modifier.height(6.dp))
    Text("Redline adds the source job, run and report link below your prompt.", color = TextMuted, fontSize = 11.sp)
    Spacer(Modifier.height(12.dp))
    OutlinedTextField(
        value = review.note,
        onValueChange = actions.onEditNote,
        enabled = item.isOpen,
        label = { Text("Note for this job (optional)") },
        colors = fieldColors,
        modifier = Modifier.fillMaxWidth(),
    )
    if (item.isOpen) {
        Spacer(Modifier.height(14.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            SnoozeButton(enabled = !working) { duration -> actions.onSnooze(item.id, duration) }
            InboxTextButton("Dismiss", enabled = !working, color = TextMuted) { actions.onDismiss(item.id) }
        }
    }
}

@Composable
private fun InboxEmpty(filter: InboxFilter) {
    Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            Text(
                when (filter) {
                    InboxFilter.OPEN -> "Nothing to decide"
                    InboxFilter.SNOOZED -> "Nothing is snoozed."
                    InboxFilter.DONE -> "No queued, dismissed or expired follow-ups yet."
                },
                color = if (filter == InboxFilter.OPEN) TextPrimary else TextMuted, fontSize = 14.sp,
            )
            if (filter == InboxFilter.OPEN) {
                Spacer(Modifier.height(4.dp))
                Text("Follow-ups from your audit jobs show up here.", color = TextMuted, fontSize = 13.sp)
            }
        }
    }
}

@Composable
private fun InboxWork() {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        CircularProgressIndicator(color = Accent)
    }
}

@Composable
private fun InboxFailure(failure: UsageUiState.Failure, onRetry: () -> Unit) {
    Box(Modifier.fillMaxSize().clickable(onClick = onRetry), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            Text(
                when (failure) {
                    UsageUiState.Failure.UNAUTHORIZED -> "Redline rejected this device"
                    UsageUiState.Failure.UNREACHABLE -> "Cannot reach Redline"
                    UsageUiState.Failure.ENTITLEMENT_REFUSED -> "Remote access needs a current subscription"
                    UsageUiState.Failure.HOST_OFFLINE -> "Your Mac is not connected to the relay"
                    UsageUiState.Failure.TOO_MANY_PHONES -> "Too many phones are connected"
                },
                color = TextPrimary, fontSize = 16.sp,
            )
            Spacer(Modifier.height(6.dp))
            Text("Tap to retry.", color = TextMuted, fontSize = 13.sp)
        }
    }
}

@Preview
@Composable
private fun InboxPreview() {
    val items = listOf(
        Followup(
            id = "a", runId = "r1", taskName = "ToneClone onboarding", title = "Confirmation email takes 3+ minutes to arrive",
            severity = "high", finding = FollowupFinding(summary = "4 of 5 attempts over 2 min; one at 3m41s."),
        ),
        Followup(
            id = "b", runId = "r1", taskName = "ToneClone onboarding", title = "\"Create account\" stays disabled with no hint",
            severity = "medium", read = true, finding = FollowupFinding(summary = "No inline error after an invalid email."),
        ),
    )
    val noop = InboxActions(
        {}, {}, {}, {}, { _, _ -> }, {}, {}, { _, _ -> }, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {},
    )
    InboxScreen(
        InboxUiState(list = FollowupList(items, FollowupSummary(open = 2, unread = 1)), summary = FollowupSummary(open = 2, unread = 1),
            message = InboxMessage("Queued on steve", undoId = "a")),
        noop,
    )
}
