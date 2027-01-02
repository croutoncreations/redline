package com.croutoncreations.redline

import java.time.Instant
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.serialization.encodeToString

/** One offline desktop. View models call these sources from separate IO coroutines. */
internal class DemoSession(val hostUnavailable: Boolean = false, private val now: () -> Instant = Instant::now) :
    UsageSource, QueueSource, RunsSource, AccountsSource, FiresaleSource, EfficiencySource, ResetsSource {

    private fun fixture(name: String) = checkNotNull(javaClass.getResourceAsStream("/$name.json"))
        .bufferedReader().use { it.readText() }

    private val origin = now()
    private val daySeconds = 86400L
    private val weeklyReset = origin.plusSeconds(3 * 86400L).toString()
    private val sample = redlineJson.decodeFromString<UsageView>(
        fixture("usage")
            .replace("{WEEK_RESET}", weeklyReset)
            .replace("{SESSION_RESET}", origin.plusSeconds(7200).toString())
            .replace("{MONTH_RESET}", origin.plusSeconds(19 * 86400L).toString())
            .replace("{SOON_RESET}", origin.plusSeconds(71940).toString())
            .replace("{LATER_RESET}", origin.plusSeconds(8 * 86400L).toString()),
    )
    private val accounts = sample.providers.associateBy { it.id }.toMutableMap()
    private val disabled = mutableSetOf<String>()
    private val sales = mutableMapOf<String, ManualFiresale>()
    private var automatic = true
    private val changes = kotlinx.coroutines.flow.MutableStateFlow(0)
    val alertChanges = changes.asStateFlow()
    val controls = DemoControls(hosted = false)
    var alerts: DemoAlerts? = null

    // A notification never resolves a paired account, even if it has the same ID.
    @Synchronized fun applyDemoAlert(startSale: Boolean): Boolean {
        if (startSale) {
            val account = accounts["studio"] ?: return false
            if (!automatic || account.paused || account.id in disabled) return false
            if (sales[account.id]?.let { Instant.parse(it.deadline) > now() } == true) return false
            start(account.id, "15m")
        } else {
            stop("studio")
        }
        changes.value++
        return true
    }
    private val queue = redlineJson.decodeFromString<QueueView>(fixture("queue"))
    private val disabledTasks = mutableSetOf("tests")
    private val runs = redlineJson.decodeFromString<RunListView>(fixture("runs")).runs.toMutableList()

    override fun isUnauthorized(error: Throwable) = false
    override fun isNotFound(error: Throwable) = false
    override fun isHostOffline(error: Throwable) = false
    override fun isTooManyPhones(error: Throwable) = false
    override fun isEntitlementRefused(error: Throwable) = false

    @Synchronized override fun fetchUsageJson(): String {
        val visible = accounts.values.filterNot { it.id in disabled }
        return redlineJson.encodeToString(sample.copy(
            schedulingEnabled = automatic, generatedAt = now().toString(),
            providers = visible.map { account ->
                val peers = visible.filter { it.provider == account.provider }
                account.copy(accountIndex = peers.indexOf(account) + 1, accountCount = peers.size)
            },
        ))
    }

    @Synchronized override fun setScheduling(enabled: Boolean) { automatic = enabled }

    @Synchronized override fun controlProvider(providerAccountId: String, control: String) {
        val account = accounts.getValue(providerAccountId)
        when (control) {
            "pause", "resume" -> accounts[providerAccountId] = account.copy(paused = control == "pause")
            "refresh" -> Unit
            else -> error("Unknown account action")
        }
    }

    @Synchronized override fun fetchAccountsJson() = redlineJson.encodeToString(AccountsView(
        accounts.values.map {
            val off = it.id in disabled
            AccountEntry(it.id, it.provider, it.label, editable = true, disabled = off,
                state = if (off) "Disabled" else "Sample account", tone = if (off) "muted" else "good")
        },
    ))

    override fun discoverJson(provider: String) = redlineJson.encodeToString(
        DiscoverView(provider, listOf(DiscoveredCard("sandbox", "Pro", hasWeekly = true))),
    )

    @Synchronized override fun addAccount(id: String, provider: String, label: String, card: String): String {
        require(id.isNotBlank() && id !in accounts)
        accounts[id] = ProviderUsage(id, provider, label, stale = true, staleReason = "Waiting for first reading")
        return fetchAccountsJson()
    }

    @Synchronized override fun renameAccount(id: String, label: String): String {
        accounts[id] = accounts.getValue(id).copy(label = label)
        return fetchAccountsJson()
    }

    @Synchronized override fun setDisabled(id: String, disabled: Boolean): String {
        if (disabled) this.disabled.add(id) else this.disabled.remove(id)
        if (disabled) sales.remove(id)
        return fetchAccountsJson()
    }

    @Synchronized override fun removeAccount(id: String): String {
        accounts.remove(id)
        disabled.remove(id)
        sales.remove(id)
        return fetchAccountsJson()
    }

    @Synchronized override fun list(): String {
        sales.values.removeAll { Instant.parse(it.deadline) <= now() }
        return redlineJson.encodeToString(FiresalesView(sales.values.toList(),
            accounts.values.filter { it.id !in disabled && it.weekly != null }.map {
                FiresaleAccount(it.id, it.label, it.provider, weeklyReset)
            }))
    }

    @Synchronized override fun start(account: String, until: String) {
        val start = now()
        val end = when (until) {
            "15m" -> start.plusSeconds(900)
            "2h" -> start.plusSeconds(7200)
            "weekly_reset" -> Instant.parse(weeklyReset)
            else -> error("Unknown duration")
        }
        sales[account] = ManualFiresale(account, start.toString(), end.toString(), "Demo")
    }

    @Synchronized override fun stop(account: String) { sales.remove(account) }

    @Synchronized override fun fetchResetsJson(): String {
        fun at(hours: Long) = origin.plusSeconds(hours * 3600).toString()
        val running = sales["studio"]?.let { Instant.parse(it.deadline) > now() } == true
        fun post(key: String, status: String, quote: String, posted: Long, due: Long?, resolved: Long? = null) =
            AnnouncedReset(key, "Codex", status, quote, quoteOriginal = true, author = "sample_author", feeds = listOf("sample-tracker"),
                publishedAt = at(posted), expectedBy = due?.let(::at), firstSeenAt = at(posted), resolvedAt = resolved?.let(::at))
        val pending = post("demo-reset", "promised", "We’re resetting limits for everyone later today.", -2, 20).copy(
            canStartFiresale = !running,
            effect = if (running) ResetEffect(true, "A firesale is running so queued jobs can use the remaining allowance.")
                else ResetEffect(detail = "Start a firesale to use the remaining allowance before the reset."))
        return redlineJson.encodeToString(ResetsView(
            monitoring = true,
            announced = AnnouncedResets(listOf(pending), listOf(
                post("demo-done", "completed", "Limits have been reset for all plans.", -100, -97, -96),
                post("demo-missed", "unconfirmed", "A reset is coming by the end of the day.", -250, -240))),
            banked = BankedResetsView(
                listOf(BankedAccount("studio", "Studio", "codex", "3 resets", 3, resets = listOf(BankedEntry(expiresAt = origin.plusSeconds(71940).toString()), BankedEntry(2, expiresAt = at(192))),
                    effect = ResetEffect(detail = "Redline will remind you before these expire."))),
                listOf(PastBankedReset("demo-used", "studio", "Studio", "codex", "redeemed", at(-190), "Redeemed from Redline."))),
            notices = listOf(ResetNotice("demo-reset", "announced", "Codex reset expected by", at(20)),
                ResetNotice("demo-banked", "banked", "Studio banked reset expires", origin.plusSeconds(71940).toString())),
        ))
    }

    override fun announcementFiresale(key: String, action: String) {
        check(applyDemoAlert(action == "start")) { "Check the sample account, scheduling and active firesales in Usage." }
    }

    @Synchronized override fun fetchQueueJson(providerAccountId: String): String {
        val account = accounts[providerAccountId]
        val hold = when {
            account == null || account.stale || providerAccountId in disabled -> "No current reading"
            account.paused -> "Account paused"
            !automatic -> "Automatic scheduling is off"
            account.scheduling?.admits != true -> account.scheduling?.reason ?: "Waiting for capacity"
            else -> null
        }
        var next: QueueCandidate? = null
        val candidates = queue.candidates.mapIndexed { index, candidate ->
            val reason = if (candidate.taskId in disabledTasks) "Task disabled" else hold
            candidate.copy(priority = index + 1, eligible = reason == null,
                reason = reason ?: "Ready to run", isNextUp = reason == null && next == null)
                .also { if (it.isNextUp) next = it }
        }
        val ready = candidates.count { it.eligible }
        return redlineJson.encodeToString(queue.copy(providerAccountId = providerAccountId,
            dispatchAvailable = ready > 0, providerReason = hold ?: "", candidates = candidates,
            nextUpTaskId = next?.taskId.orEmpty(), nextUpName = next?.name.orEmpty(),
            readyCount = ready, blockedCount = candidates.size - ready))
    }

    @Synchronized override fun fetchTasksJson() = redlineJson.encodeToString(TaskListView(
        queue.candidates.map {
            val enabled = it.taskId !in disabledTasks
            TaskSummary(it.taskId, it.name, "Demo", enabled = enabled, dispatchable = enabled)
        },
    ))

    @Synchronized override fun controlTask(taskId: String, control: String) {
        when (control) {
            "enable" -> disabledTasks.remove(taskId)
            "disable" -> disabledTasks.add(taskId)
            else -> error("Unknown task action")
        }
    }

    @Synchronized override fun dispatchTask(taskId: String): String {
        val task = queue.candidates.first { it.taskId == taskId }
        if (taskId in disabledTasks) return redlineJson.encodeToString(DispatchView(refused = true, reason = "Task disabled"))
        val id = "demo-run-${runs.size + 1}"
        runs.add(0, RunSummary(id, shortId = id, taskId = taskId, name = task.name,
            metaLabel = "Simulation", state = "completed", succeeded = true, relativeLabel = "Just now",
            durationLabel = "4s", summary = "Simulation complete. No commands ran or allowance was used."))
        return redlineJson.encodeToString(DispatchView(started = true, runId = id))
    }

    @Synchronized override fun fetchRunsJson() = redlineJson.encodeToString(
        RunListView(runs, runs.size, runs.count { !it.succeeded }),
    )

    @Synchronized override fun fetchRunLogs(runId: String, stream: String): String {
        val run = runs.first { it.id == runId }
        return if (stream == "stderr") run.error.ifBlank { "No errors in this simulated run." }
        else "Redline demo · ${run.name}\nLoaded example repository\nChecking configuration…\n${run.summary}"
    }

    @Synchronized override fun fetchRunEvents(runId: String): String {
        val run = runs.first { it.id == runId }
        return redlineJson.encodeToString(RunEventsView(listOf(
            RunEvent("started", "Simulation started", "0s"),
            RunEvent("check", "Checked configuration", "2s"),
            RunEvent(run.state, if (run.succeeded) "Completed" else "Failed", run.durationLabel),
        )))
    }

    @Synchronized override fun fetch(range: String, excludeEarly: Boolean): String {
        val count = when (range) {
            "last" -> 1
            "4" -> 4
            "12" -> 12
            else -> 16
        }
        val groups = accounts.values.filter { it.weekly != null && it.id !in disabled }
            .groupBy { it.provider == "cursor" }
            .map { (monthly, members) ->
                val period = (if (monthly) 30 else 7) * daySeconds
                val rows = members.mapIndexed { index, account ->
                    val history = (15 downTo 0).filterNot { excludeEarly && it == 2 }.takeLast(count).map { n ->
                        val end = origin.minusSeconds(n * period)
                        val start = end.minusSeconds(period)
                        val used = (94 - (n * 7 + index * 11) % 38) / 100.0
                        EfficiencyWindow(start.toString(), end.toString(), if (n == 2) "early" else "scheduled",
                            used, 1 - used, .18, 3, (0..7).map { day ->
                                EfficiencyCurvePoint(start.plusSeconds(day * period / 7).toString(),
                                    used * day / 7, .18 * day / 7)
                            })
                    }
                    EfficiencyAccount(account.id, account.label, account.provider, history.size, history.count { it.isEarly },
                        history.map { it.used }.average(), history.sumOf { it.lost }, history.sumOf { it.redline ?: 0.0 },
                        history, history.last())
                }
                val totals = EfficiencyTotals(rows.sumOf { it.windows }, rows.sumOf { it.earlyWindows },
                    rows.map { it.used }.average(), rows.sumOf { it.lost }, rows.sumOf { it.redline ?: 0.0 })
                EfficiencyGroup(if (monthly) "monthly" else "weekly", if (monthly) "mo" else "wk", totals, rows)
            }
        return redlineJson.encodeToString(EfficiencyReport(range, excludeEarly, groups))
    }
}
