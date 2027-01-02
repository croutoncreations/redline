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
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.delay
import androidx.lifecycle.repeatOnLifecycle
import java.time.Duration
import java.time.Instant
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.lifecycle.compose.LocalLifecycleOwner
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
    RUNS("Runs"),
}

class MainActivity : ComponentActivity() {
    /** Where a tapped reset alert wants the Resets page opened, until it is. */
    private var requestedResets by mutableStateOf<String?>(null)

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        intent.getStringExtra(EXTRA_RESETS)?.let { requestedResets = it }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // Rotation and reopening from Recents replay the old intent.
        if (savedInstanceState == null && intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY == 0) {
            requestedResets = intent.getStringExtra(EXTRA_RESETS)
        }

        val settings = RedlineSettings(this)
        val holder = CoreClientHolder.shared(settings)

        setContent { AppRoot { Content(settings, holder) } }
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
            val demo by pairingModel.demo.collectAsState()
            val hosted by pairingModel.hosted.collectAsState()
            val inDemo = demo != null || hosted != null
            if (!paired && !inDemo) {
                // An alert from a demo or an old pairing has nothing to open here.
                LaunchedEffect(requestedResets) { requestedResets = null }
                PairingScreen(state = pairingState, onExplore = pairingModel::explore,
                    onHosted = if (BuildConfig.HOSTED_DEMO) ({ pairingModel.connectHosted() }) else null,
                    onScanned = pairingModel::pair)
                return
            }

            // Switching the view starts over with new view models, so neither
            // view keeps the other's accounts or its live stream.
            val display = remember { DisplayPreferences(this) }
            var fullView by remember { mutableStateOf(display.fullView) }
            val pairedStore = remember(pairingGeneration, demo, hosted, fullView) { PairedViewModelStore() }
            DisposableEffect(pairedStore) { onDispose { pairedStore.viewModelStore.clear() } }

            LaunchedEffect(hosted) {
                val session = hosted ?: return@LaunchedEffect
                delay(Duration.between(Instant.now(), session.expires).toMillis().coerceAtLeast(0L))
                if (pairingModel.hosted.value === session) {
                    settingsOpen = false
                    pairingModel.leaveDemo(expired = true)
                }
            }
            val unpair: () -> Unit = {
                if (inDemo) {
                    settingsOpen = false
                    pairingModel.leaveDemo()
                } else if (!unpairing) scope.launch {
                    unpairing = true
                    try {
                        push.unpair()
                    } catch (_: Exception) {
                        Toast.makeText(this@MainActivity, "Unpaired locally; registration removal failed. Revoke this device on the desktop.", Toast.LENGTH_LONG).show()
                    } finally {
                        pairingModel.forget()
                        // Dismissals name accounts on that computer.
                        DisplayPreferences(this@MainActivity).dismissedResets = emptySet()
                        pairingGeneration++
                        unpairing = false
                    }
                }
            }

            CompositionLocalProvider(LocalViewModelStoreOwner provides pairedStore) {
                Column(Modifier.fillMaxSize()) {
                    if (inDemo) {
                        if (demo?.hostUnavailable == true) {
                            Text("Hosted demo busy or unavailable. Using offline samples.", color = TextMuted,
                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
                        }
                        Row(Modifier.fillMaxWidth().background(AccentSoft).padding(horizontal = 16.dp),
                            verticalAlignment = Alignment.CenterVertically) {
                            Text(if (hosted == null) "Offline demo" else "Hosted demo", color = TextPrimary, modifier = Modifier.weight(1f))
                            if (demo != null) DemoResetButton(checkNotNull(demo))
                            androidx.compose.material3.TextButton(onClick = unpair) {
                                Text("Leave demo", color = TextPrimary)
                            }
                        }
                    }
                    key(fullView) {
                        PairedContent(settings, hosted?.holder ?: holder, push, demo, hosted?.controls, pairingState.isPaired, unpair,
                            fullView = fullView,
                            onFullView = if (BuildConfig.FULL_VIEW && !inDemo) ({
                                display.fullView = it
                                settingsOpen = false
                                fullView = it
                            }) else null,
                            settingsOpen = settingsOpen) { settingsOpen = it }
                    }
                }
            }
    }

    @Composable
    private fun PairedContent(
        settings: RedlineSettings,
        holder: CoreClientHolder,
        push: PushClient,
        demo: DemoSession?,
        hostedControls: DemoControls?,
        isPaired: Boolean,
        unpair: () -> Unit,
        fullView: Boolean,
        onFullView: ((Boolean) -> Unit)?,
        settingsOpen: Boolean,
        setSettingsOpen: (Boolean) -> Unit,
    ) {

            val hosted = hostedControls != null
            val inDemo = hosted || demo != null
            val firesaleModel: FiresaleViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        FiresaleViewModel(demo ?: CoreFiresaleSource(holder)) as T
                },
            )
            val firesaleState by firesaleModel.state.collectAsState()
            var firesaleSheetOpen by remember { mutableStateOf(false) }

            val usageModel: UsageViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        UsageViewModel(demo ?: CoreUsageSource(holder)) as T
                },
            )
            val runsModel: RunsViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        RunsViewModel(demo ?: CoreRunsSource(holder)) as T
                },
            )
            val queueModel: QueueViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        QueueViewModel(demo ?: CoreQueueSource(holder)) as T
                },
            )

            // The paired store is rebuilt with the activity, so the open
            // account, range and early choice are kept in instance state and
            // handed to each new view model: rotation keeps the detail open.
            val efficiencySaved = rememberSaveable(saver = savedStateHandleSaver) { SavedStateHandle() }
            val efficiencyModel: EfficiencyViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        EfficiencyViewModel(demo ?: CoreEfficiencySource(holder), saved = efficiencySaved) as T
                },
            )
            val efficiencyState by efficiencyModel.state.collectAsState()

            val accountsModel: AccountsViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        AccountsViewModel(demo ?: CoreAccountsSource(holder)) as T
                },
            )
            val accountsState by accountsModel.state.collectAsState()
            val resetsModel: ResetsViewModel = viewModel(
                factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        ResetsViewModel(demo ?: CoreResetsSource(holder)) as T
                },
            )
            val resetsState by resetsModel.state.collectAsState()
            // What the Resets page is open on, or null while it is closed.
            var resetsTarget by rememberSaveable { mutableStateOf<String?>(null) }
            var resetsOpened by rememberSaveable { mutableIntStateOf(0) }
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
            val usageState by usageModel.state.collectAsState()
            val display = remember { DisplayPreferences(this) }
            var dismissedResets by remember { mutableStateOf(if (inDemo) emptySet() else display.dismissedResets) }
            var ringsLayout by rememberSaveable { mutableStateOf(if (inDemo) true else display.ringsLayout) }
            val owner = LocalLifecycleOwner.current
            if (hosted) LaunchedEffect(owner, usageModel) {
                owner.lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
                    while (true) {
                        delay(20000L)
                        if (!usageModel.state.value.loading) usageModel.refresh()
                    }
                }
            }
            PushSettings(push, isPaired, settingsOpen, controls = demo?.controls ?: hostedControls,
                schedulingEnabled = usageState.view?.schedulingEnabled.takeUnless { hosted },
                onDisableScheduling = { usageModel.setScheduling(false) },
                ringsLayout = ringsLayout,
                onRingsLayout = { ringsLayout = it; if (!inDemo) display.ringsLayout = it },
                fullView = fullView,
                onFullView = onFullView,
                host = android.net.Uri.parse(settings.baseUrl).host ?: "Paired computer (relay-only)",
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
            val providers = usageState.view?.providers.orEmpty()
            // The hosted sample includes intentionally stale accounts. Start on one with work.
            val providerIds = (if (hosted) providers.sortedByDescending { it.dispatching && !it.stale }
                else providers).map { it.id }
            LaunchedEffect(providerIds, usageState.hasData) {
                if (usageState.view != null) queueModel.setProviders(providerIds)
            }
            // Firesales change on the desktop too (deadline, weekly reset, a
            // stop from the Mac), so reload the list whenever the usage view
            // does rather than only on resume or after a tap here.
            val usageView = usageState.view
            if (demo != null) LaunchedEffect(demo) { demo.alertChanges.collect { firesaleModel.refresh() } }
            LaunchedEffect(usageView) {
                if (!hosted && usageView != null) firesaleModel.refresh()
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

            LaunchedEffect(requestedResets) {
                requestedResets?.let {
                    accountsOpen = false
                    setSettingsOpen(false)
                    firesaleSheetOpen = false
                    tab = Tab.CAPACITY
                    resetsTarget = it
                    resetsOpened++
                    requestedResets = null
                    resetsModel.refresh()
                }
            }
            // Live usage names a new or changed announcement or banked reset before a resume does.
            LaunchedEffect(providers.map { listOf(it.id, it.pendingReset?.expectedBy, it.pendingReset?.firesale, it.resetCredits?.available, it.resetCredits?.expiries) }) {
                if (usageState.view != null) resetsModel.refresh()
            }

            OnResume {
                resetsModel.refresh()
                if (accountsOpen) {
                    accountsModel.refresh()
                    return@OnResume
                }
                when (tab) {
                    Tab.CAPACITY -> { usageModel.refresh(); if (!hosted) firesaleModel.refresh() }
                    Tab.EFFICIENCY -> if (hosted) Unit else efficiencyModel.refresh()
                    Tab.QUEUE -> queueModel.refresh()
                    Tab.RUNS -> runsModel.refresh()
                }
            }

            // Live updates run only while the capacity tab is actually on
            // screen. A stream held open behind another tab, or while the app
            // is backgrounded, would keep the radio awake for data nobody is
            // reading. Refresh-on-resume remains the floor underneath it.
            OnStartStop(
                active = !inDemo && tab == Tab.CAPACITY && !accountsOpen,
                onStart = usageModel::startLive,
                onStop = usageModel::stopLive,
            )

            resetsTarget?.let { target ->
                ResetsScreen(
                    state = resetsState,
                    target = target,
                    request = resetsOpened,
                    onClose = { resetsTarget = null },
                    onRefresh = resetsModel::refresh,
                    onFiresale = resetsModel::firesale,
                )
                return
            }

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
                            state = if (hosted) usageState.copy(view = usageState.view?.copy(schedulingEnabled = null)) else usageState,
                            demo = demo != null,
                            onRetry = { usageModel.refresh(); if (!hosted) firesaleModel.refresh() },
                            firesale = if (hosted) null else FiresaleControls(
                                state = firesaleState,
                                onOpen = { id -> firesaleModel.selectAccount(id); firesaleSheetOpen = true },
                                onStop = firesaleModel::stop,
                            ),
                            onSetScheduling = usageModel::setScheduling,
                            onControlProvider = { id, control ->
                                usageModel.controlProvider(id, control)
                            },
                            onViewQueue = { id ->
                                queueModel.selectProvider(id)
                                tab = Tab.QUEUE
                            },
                            onOpenAccounts = if (hosted) null else ({
                                accountsModel.refresh()
                                accountsOpen = true
                            }),
                            accountSelection = accountSelection,
                            resetBanner = run {
                                // A notice lapses at its deadline even when nothing else changes.
                                MinuteTick().value
                                visibleNotices(resetsState.view?.notices.orEmpty(), dismissedResets)
                                    .takeIf { it.isNotEmpty() }?.let { resetBannerText(it) }
                            },
                            onDismissResets = {
                                dismissedResets = dismissNotices(dismissedResets, resetsState.view?.notices.orEmpty())
                                if (!inDemo) display.dismissedResets = dismissedResets
                            },
                            onOpenResets = { resetsTarget = ""; resetsModel.refresh() },
                            onOpenResetBanner = {
                                val first = visibleNotices(resetsState.view?.notices.orEmpty(), dismissedResets).firstOrNull()
                                resetsTarget = if (first?.section == "banked") "banked" else ""
                                resetsModel.refresh()
                            },
                            onOpenSettings = { setSettingsOpen(true) },
                            onUnpair = if (!inDemo) unpair else null,
                            rings = ringsLayout,
                            closeDetails = closeUsageDetails,
                        )

                        Tab.EFFICIENCY -> if (hosted) {
                            Text("Choose Explore demo on the welcome screen to see sample efficiency history.",
                                color = TextPrimary, modifier = Modifier.padding(24.dp))
                        } else EfficiencyScreen(
                            state = efficiencyState,
                            onSelectRange = efficiencyModel::selectRange,
                            onSetIncludeEarly = efficiencyModel::setIncludeEarly,
                            onRefresh = efficiencyModel::refresh,
                            onOpenAccount = efficiencyModel::openAccount,
                            onCloseAccount = efficiencyModel::closeAccount,
                        )

                        Tab.QUEUE -> if (usageState.view == null) {
                            val failure = usageState.failure
                            if (failure == null) CenteredWork() else QueueFailure(failure, usageModel::refresh)
                        } else QueueScreen(
                            state = queueState,
                            onSelectProvider = queueModel::selectProvider,
                            onRefresh = queueModel::refreshUsage,
                            demo = inDemo,
                            onRun = { candidate ->
                                tab = Tab.RUNS
                                runsModel.dispatch(candidate.taskId)
                            },
                            onRetry = queueModel::refresh,
                        )

                        Tab.RUNS -> RunsScreen(
                            state = runsState,
                            demo = inDemo,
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
                    onSelect = { chosen ->
                        // Tapping Usage or Efficiency again goes back to every account.
                        if (chosen == Tab.EFFICIENCY && tab == Tab.EFFICIENCY) efficiencyModel.closeAccount()
                        if (chosen == Tab.CAPACITY && tab == Tab.CAPACITY) closeUsageDetails++
                        tab = chosen
                        // Switching tabs should show current data, not whatever
                        // was loaded the last time this tab was open.
                        when (chosen) {
                            Tab.CAPACITY -> { usageModel.refresh(); resetsModel.refresh(); if (!hosted) firesaleModel.refresh() }
                            Tab.EFFICIENCY -> if (hosted) Unit else efficiencyModel.refresh()
                            Tab.QUEUE -> queueModel.refresh()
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
private fun TabBar(selected: Tab, onSelect: (Tab) -> Unit) {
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
                Text(
                    tab.label,
                    color = if (active) TextPrimary else TextMuted,
                    fontSize = 13.sp,
                    fontWeight = if (active) FontWeight.Bold else FontWeight.Normal,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.height(20.dp),
                )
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
