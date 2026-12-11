package com.croutoncreations.redline

import android.content.Intent
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.ui.draw.clip
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import kotlinx.coroutines.launch
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import androidx.lifecycle.ViewModelStoreOwner
import androidx.lifecycle.viewmodel.compose.LocalViewModelStoreOwner
import androidx.lifecycle.viewmodel.compose.viewModel

/** Holds the view models of one pairing; cleared when the phone unpairs. */
internal class PairedViewModelStore : ViewModelStoreOwner {
    override val viewModelStore = ViewModelStore()
}

/** The screens reachable from the bottom bar. */
private enum class Tab(val label: String) {
    CAPACITY("Usage"),
    EFFICIENCY("Efficiency"),
    QUEUE("Queue"),
    INBOX("Inbox"),
    RUNS("Runs"),
}

class MainActivity : ComponentActivity() {

    /**
     * Bumped each time a redline://inbox link arrives (a follow-ups
     * notification), so the paired content switches to the Inbox tab.
     */
    private val inboxRequests = mutableIntStateOf(0)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // Only a fresh launch: a restored activity already shows the tab it had.
        if (savedInstanceState == null) handleDeepLink(intent)

        val settings = RedlineSettings(this)
        val holder = CoreClientHolder.shared(settings)

        setContent { AppRoot { Content(settings, holder) } }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleDeepLink(intent)
    }

    private fun handleDeepLink(intent: Intent?) {
        if (isInboxDeepLink(intent?.dataString)) inboxRequests.intValue++
    }

    @Composable
    private fun Content(settings: RedlineSettings, holder: CoreClientHolder) {
            val push = remember { PushClient(this, settings, holder) }
            val scope = rememberCoroutineScope()
            var settingsOpen by remember { mutableStateOf(false) }
            var unpairing by remember { mutableStateOf(false) }
            val pairingModel: PairingViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        PairingViewModel(CorePairingSource(), settings) as T
                },
            )
            val pairingState by pairingModel.state.collectAsState()

            // Bumped when the credential is cleared, which re-reads settings
            // and drops straight back to the pairing screen. Without it the
            // app would keep showing a dashboard it can no longer fetch, since
            // settings.isPaired is a plain read rather than observable state.
            var pairingGeneration by remember { mutableIntStateOf(0) }

            // Pairing state is read once at launch and then follows the view
            // model, so a successful pairing moves straight to the app without
            // needing a restart.
            val paired = remember(pairingGeneration, pairingState.isPaired) {
                settings.isPaired || pairingState.isPaired
            }
            // Every desktop-scoped view model (usage, queue, runs, accounts,
            // firesales) lives in a store owned by this pairing, not the
            // activity. Unpairing clears it: their in-flight work is
            // cancelled and none of the previous desktop's data, kept on
            // failed refreshes by design, can show under a new pairing.
            val pairedStore = remember(pairingGeneration) { PairedViewModelStore() }
            DisposableEffect(pairedStore) { onDispose { pairedStore.viewModelStore.clear() } }

            if (!paired) {
                PairingScreen(state = pairingState, onScanned = pairingModel::pair)
                return
            }

            val unpair: () -> Unit = {
                if (!unpairing) scope.launch {
                    unpairing = true
                    try {
                        push.unpair()
                    } catch (_: Exception) {
                        Toast.makeText(this@MainActivity, "Unpaired locally; registration removal failed. Revoke this device on the desktop.", Toast.LENGTH_LONG).show()
                    } finally {
                        pairingModel.forget()
                        pairingGeneration++
                        unpairing = false
                    }
                }
            }

            CompositionLocalProvider(LocalViewModelStoreOwner provides pairedStore) {
                PairedContent(settings, holder, push, pairingState.isPaired, unpair, settingsOpen) { settingsOpen = it }
            }
    }

    @Composable
    private fun PairedContent(
        settings: RedlineSettings,
        holder: CoreClientHolder,
        push: PushClient,
        isPaired: Boolean,
        unpair: () -> Unit,
        settingsOpen: Boolean,
        setSettingsOpen: (Boolean) -> Unit,
    ) {

            val firesaleModel: FiresaleViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        FiresaleViewModel(CoreFiresaleSource(holder)) as T
                },
            )
            val firesaleState by firesaleModel.state.collectAsState()
            var firesaleSheetOpen by remember { mutableStateOf(false) }

            val usageModel: UsageViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        UsageViewModel(CoreUsageSource(holder)) as T
                },
            )
            val runsModel: RunsViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        RunsViewModel(CoreRunsSource(holder)) as T
                },
            )
            val queueModel: QueueViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        QueueViewModel(CoreQueueSource(holder)) as T
                },
            )
            val inboxModel: InboxViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        InboxViewModel(CoreInboxSource(holder)) as T
                },
            )
            val inboxState by inboxModel.state.collectAsState()
            // The launcher badge follows the inbox's unread count whenever the
            // desktop reports it: after a refresh, an action or Mark all as read.
            val knownUnread = inboxState.knownUnread
            val knownUnreadHigh = inboxState.knownUnreadHigh
            LaunchedEffect(knownUnread, knownUnreadHigh) {
                if (knownUnread != null) push.showFollowupBadge(knownUnread, knownUnreadHigh)
            }

            // The paired store is rebuilt with the activity, so the open
            // account, range and early choice are kept in instance state and
            // handed to each new view model: rotation keeps the detail open.
            val efficiencySaved = rememberSaveable(saver = savedStateHandleSaver) { SavedStateHandle() }
            val efficiencyModel: EfficiencyViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        EfficiencyViewModel(CoreEfficiencySource(holder), saved = efficiencySaved) as T
                },
            )
            val efficiencyState by efficiencyModel.state.collectAsState()

            val accountsModel: AccountsViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        AccountsViewModel(CoreAccountsSource(holder)) as T
                },
            )
            val accountsState by accountsModel.state.collectAsState()
            // The accounts screen sits over the tabs; Back closes it.
            var accountsOpen by rememberSaveable { mutableStateOf(false) }
            // Which account each carousel shows, kept above the tabs so it
            // survives switching away and back for the rest of the session.
            val accountSelection = rememberAccountSelection()
            // Keeps each tab's own saved state (scroll position) while it is
            // off screen.
            val tabStates = rememberSaveableStateHolder()

            var tab by rememberSaveable { mutableStateOf(Tab.CAPACITY) }
            // Bumped when Usage is tapped while already open: back to every account.
            var closeUsageDetails by rememberSaveable { mutableIntStateOf(0) }
            // A follow-ups notification opens the Inbox, over Accounts too.
            val inboxRequest by inboxRequests
            LaunchedEffect(inboxRequest) {
                if (inboxRequest > 0) {
                    accountsOpen = false
                    tab = Tab.INBOX
                    inboxModel.refresh()
                }
            }
            val usageState by usageModel.state.collectAsState()
            val display = remember { DisplayPreferences(this) }
            var ringsLayout by remember { mutableStateOf(display.ringsLayout) }
            PushSettings(push, isPaired, settingsOpen,
                ringsLayout = ringsLayout,
                onRingsLayout = { ringsLayout = it; display.ringsLayout = it },
                host = android.net.Uri.parse(settings.baseUrl).host ?: "Paired Mac (relay-only)",
                connection = when {
                    usageState.failure != null -> "Unavailable · last route ${if (usageState.transport == Transport.Relay) "relay" else "direct"}"
                    !usageState.hasData -> "Connecting"
                    usageState.transport == Transport.Relay -> "Relay"
                    else -> "Direct"
                },
                onUnpair = unpair, onClose = { setSettingsOpen(false) })
            if (firesaleSheetOpen) {
                FiresaleSheet(firesaleState, firesaleModel::selectDuration, firesaleModel::start,
                    onDismiss = { firesaleSheetOpen = false })
            }
            val runsState by runsModel.state.collectAsState()
            val queueState by queueModel.state.collectAsState()

            // The queue picker needs the provider list, which the usage screen
            // already fetched. Passing it across avoids a second request for
            // something the app knows.
            val providerIds = usageState.view?.providers?.map { it.id }.orEmpty()
            LaunchedEffect(providerIds) {
                if (providerIds.isNotEmpty()) queueModel.setProviders(providerIds)
            }
            // Firesales change on the desktop too (deadline, weekly reset, a
            // stop from the Mac), so reload the list whenever the usage view
            // does rather than only on resume or after a tap here.
            val usageView = usageState.view
            LaunchedEffect(usageView) {
                if (usageView != null) firesaleModel.refresh()
            }

            // Refreshing on resume is the guaranteed floor: whatever background
            // work did or did not happen, the numbers are correct whenever the
            // user is actually looking at them. Only the visible screen
            // refreshes, so the background one does not spend the desktop's
            // time on data nobody is reading.
            // Restored after the process was killed with Accounts open, the
            // new view model has nothing to show; load it rather than spin.
            LaunchedEffect(accountsOpen) {
                if (accountsOpen && accountsState.view == null && !accountsState.loading) accountsModel.refresh()
            }

            OnResume {
                // The Inbox badge is on the tab bar, so it stays current
                // whichever tab is showing.
                if (tab != Tab.INBOX) inboxModel.refreshSummary()
                if (accountsOpen) {
                    accountsModel.refresh()
                    return@OnResume
                }
                when (tab) {
                    Tab.CAPACITY -> { usageModel.refresh(); firesaleModel.refresh() }
                    Tab.EFFICIENCY -> efficiencyModel.refresh()
                    Tab.QUEUE -> queueModel.refresh()
                    Tab.INBOX -> inboxModel.refresh()
                    Tab.RUNS -> runsModel.refresh()
                }
            }

            // Live updates run only while the capacity tab is actually on
            // screen. A stream held open behind another tab, or while the app
            // is backgrounded, would keep the radio awake for data nobody is
            // reading. Refresh-on-resume remains the floor underneath it.
            OnStartStop(
                active = tab == Tab.CAPACITY && !accountsOpen,
                onStart = usageModel::startLive,
                onStop = usageModel::stopLive,
            )

            if (accountsOpen) {
                AccountsScreen(
                    state = accountsState,
                    onClose = {
                        accountsOpen = false
                        usageModel.refresh()
                    },
                    onRetry = accountsModel::refresh,
                    onDiscover = accountsModel::discover,
                    onCloseDiscover = accountsModel::closeDiscover,
                    onAdd = accountsModel::add,
                    onRename = accountsModel::rename,
                    onSetDisabled = accountsModel::setDisabled,
                    onRemove = accountsModel::remove,
                    onDismissMessage = accountsModel::dismissMessage,
                )
                return
            }

            Column(Modifier.fillMaxSize()) {
                Box(Modifier.weight(1f)) {
                    tabStates.SaveableStateProvider(tab.name) {
                    when (tab) {
                        Tab.CAPACITY -> UsageScreen(
                            state = usageState,
                            onRetry = { usageModel.refresh(); firesaleModel.refresh() },
                            firesale = FiresaleControls(
                                state = firesaleState,
                                onOpen = { id -> firesaleModel.selectAccount(id); firesaleSheetOpen = true },
                                onStop = firesaleModel::stop,
                            ),
                            onControlProvider = { id, control ->
                                usageModel.controlProvider(id, control)
                            },
                            onViewQueue = { id ->
                                queueModel.selectProvider(id)
                                tab = Tab.QUEUE
                            },
                            onOpenAccounts = {
                                accountsModel.refresh()
                                accountsOpen = true
                            },
                            accountSelection = accountSelection,
                            onOpenSettings = { setSettingsOpen(true) },
                            onUnpair = unpair,
                            rings = ringsLayout,
                            closeDetails = closeUsageDetails,
                        )

                        Tab.EFFICIENCY -> EfficiencyScreen(
                            state = efficiencyState,
                            onSelectRange = efficiencyModel::selectRange,
                            onSetIncludeEarly = efficiencyModel::setIncludeEarly,
                            onRefresh = efficiencyModel::refresh,
                            onOpenAccount = efficiencyModel::openAccount,
                            onCloseAccount = efficiencyModel::closeAccount,
                        )

                        Tab.QUEUE -> QueueScreen(
                            state = queueState,
                            onSelectProvider = queueModel::selectProvider,
                            onRefresh = queueModel::refreshUsage,
                            onRun = { candidate -> runsModel.dispatch(candidate.taskId) },
                            onRetry = queueModel::refresh,
                        )

                        Tab.INBOX -> InboxScreen(
                            state = inboxState,
                            actions = InboxActions(
                                onRetry = inboxModel::refresh,
                                onSelectFilter = inboxModel::selectFilter,
                                onMarkAllRead = inboxModel::markAllRead,
                                onMarkRead = inboxModel::markRead,
                                onQueue = { id -> inboxModel.queue(id) },
                                onQueueOn = { id, profile -> inboxModel.queue(id, profileId = profile) },
                                onOpenAccounts = inboxModel::openAccounts,
                                onCloseAccounts = inboxModel::closeAccounts,
                                onSnooze = inboxModel::snooze,
                                onDismiss = inboxModel::dismiss,
                                onUndo = inboxModel::undo,
                                onRestore = inboxModel::restore,
                                onDismissMessage = inboxModel::dismissMessage,
                                onOpenReview = inboxModel::openReview,
                                onCloseReview = inboxModel::closeReview,
                                onSelectReviewTab = inboxModel::selectReviewTab,
                                onEditPrompt = inboxModel::editPrompt,
                                onEditNote = inboxModel::editNote,
                                onChooseReviewAccount = inboxModel::chooseReviewAccount,
                                onSavePrompt = inboxModel::savePrompt,
                                onResetPrompt = inboxModel::resetPrompt,
                                onQueueReviewed = inboxModel::queueReviewed,
                            ),
                        )

                        Tab.RUNS -> RunsScreen(
                            state = runsState,
                            onRetry = runsModel::refresh,
                            onSelectRun = { run -> runsModel.loadLogs(run.id) },
                            onDismissRun = runsModel::clearLogs,
                            onDispatch = runsModel::dispatch,
                            onDismissDispatch = runsModel::clearDispatchResult,
                            onSelectStream = { run, stream ->
                                runsModel.loadLogs(run.id, stream)
                            },
                            onControlTask = runsModel::controlTask,
                        )
                    }
                    }
                }
                TabBar(
                    selected = tab,
                    badges = mapOf(Tab.INBOX to inboxState.badge),
                    onSelect = { chosen ->
                        // Tapping Usage or Efficiency again goes back to every account.
                        if (chosen == Tab.EFFICIENCY && tab == Tab.EFFICIENCY) efficiencyModel.closeAccount()
                        if (chosen == Tab.CAPACITY && tab == Tab.CAPACITY) closeUsageDetails++
                        tab = chosen
                        // Switching tabs should show current data, not whatever
                        // was loaded the last time this tab was open.
                        when (chosen) {
                            Tab.CAPACITY -> { usageModel.refresh(); firesaleModel.refresh() }
                            Tab.EFFICIENCY -> efficiencyModel.refresh()
                            Tab.QUEUE -> queueModel.refresh()
                            // Opening the inbox does not clear its badge:
                            // only acting or Mark all read does.
                            Tab.INBOX -> inboxModel.refresh()
                            Tab.RUNS -> {
                                runsModel.refresh()
                                // Opening the runs tab is the moment the user
                                // has seen what happened, so the badge clears
                                // here rather than needing its own gesture.
                                runsModel.markAllRead()
                            }
                        }
                    },
                )
            }
    }
}

/** Saves a [SavedStateHandle]'s plain values (strings, booleans) as instance state. */
private val savedStateHandleSaver = Saver<SavedStateHandle, HashMap<String, Any?>>(
    save = { handle -> HashMap(handle.keys().associateWith { handle.get<Any?>(it) }) },
    restore = { SavedStateHandle(it) },
)

/** Test tag on the app's root content, used to check it clears the system bars. */
internal const val ROOT_CONTENT_TAG = "root-content"

/**
 * The root every screen is drawn inside, kept clear of the system bars.
 *
 * Android 15 draws apps targeting SDK 35+ edge to edge whatever the theme
 * says, so since the targetSdk 36 bump the window runs under the status bar
 * and the gesture handle. The outer box keeps painting the app background
 * there, so the bars sit on the same colour; the inner one pads the content
 * clear of them -- and of a display cutout -- so the clock and tray no longer
 * cover the header, nor the handle the tab bar.
 */
@Composable
private fun AppRoot(content: @Composable () -> Unit) {
    Box(Modifier.fillMaxSize().background(Background)) {
        Box(
            Modifier
                .fillMaxSize()
                .windowInsetsPadding(WindowInsets.safeDrawing)
                .testTag(ROOT_CONTENT_TAG),
        ) { content() }
    }
}

@Composable
private fun TabBar(selected: Tab, badges: Map<Tab, Int>, onSelect: (Tab) -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .background(Panel)
            .padding(vertical = 10.dp),
    ) {
        Tab.entries.forEach { tab ->
            val active = tab == selected
            Box(
                Modifier
                    .weight(1f)
                    .clickable { onSelect(tab) },
                contentAlignment = Alignment.Center,
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        tab.label,
                        color = if (active) TextPrimary else TextMuted,
                        fontSize = 13.sp,
                        fontWeight = if (active) FontWeight.Bold else FontWeight.Normal,
                        textAlign = TextAlign.Center,
                        modifier = Modifier.height(20.dp),
                    )
                    val badge = badges[tab] ?: 0
                    if (badge > 0) {
                        Text(
                            if (badge > 99) "99+" else badge.toString(),
                            color = TextPrimary,
                            fontSize = 10.sp,
                            fontWeight = FontWeight.Bold,
                            modifier = Modifier
                                .padding(start = 4.dp)
                                .clip(RoundedCornerShape(8.dp))
                                .background(Accent)
                                .padding(horizontal = 5.dp, vertical = 1.dp),
                        )
                    }
                }
            }
        }
    }
}

/**
 * Keeps a subscription alive only while [active] and the screen is in the
 * foreground.
 *
 * Both conditions matter: a stream left running behind another tab or a
 * backgrounded app costs battery and data for something nobody is looking at.
 */
@Composable
private fun OnStartStop(active: Boolean, onStart: () -> Unit, onStop: () -> Unit) {
    val owner = LocalLifecycleOwner.current
    val start by rememberUpdatedState(onStart)
    val stop by rememberUpdatedState(onStop)

    // Keyed on the lifecycle owner and the active flag only. Keying on
    // anything that changes per frame would dispose and re-run this on every
    // recomposition, and the disposal calls stop() -- which is how a live
    // stream ends up reporting itself as offline while frames are arriving.
    DisposableEffect(owner, active) {
        if (!active) {
            stop()
            return@DisposableEffect onDispose { }
        }
        // addObserver replays the events already reached, so ON_START arrives
        // on registration when the screen is foreground. Starting again here
        // would tear down the subscription that had just been created.
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_START -> start()
                Lifecycle.Event.ON_STOP -> stop()
                else -> Unit
            }
        }
        owner.lifecycle.addObserver(observer)
        onDispose {
            owner.lifecycle.removeObserver(observer)
            stop()
        }
    }
}

/** Runs [action] every time the screen returns to the foreground. */
@Composable
private fun OnResume(action: () -> Unit) {
    val owner = LocalLifecycleOwner.current
    val current by rememberUpdatedState(action)
    DisposableEffect(owner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) current()
        }
        owner.lifecycle.addObserver(observer)
        onDispose { owner.lifecycle.removeObserver(observer) }
    }
}
