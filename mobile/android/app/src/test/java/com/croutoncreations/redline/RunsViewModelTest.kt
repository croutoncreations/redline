package com.croutoncreations.redline

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class RunsViewModelTest {

    private val dispatcher = StandardTestDispatcher()

    // viewModelScope dispatches on Dispatchers.Main, which has no
    // implementation on the JVM until the test module installs one.
    @Before fun setUp() = Dispatchers.setMain(dispatcher)

    @After fun tearDown() = Dispatchers.resetMain()

    private val runsJson = """
        {"runs":[
          {"id":"aaaa1111-2222","short_id":"aaaa1111","task_id":"release-notes","state":"completed",
           "outcome":"completed","succeeded":true,"running":false,"duration_label":"1m 41s",
           "relative_label":"15h ago","summary":"Updated the changelog.",
           "pull_request_url":"https://example.com/pr/61"},
          {"id":"bbbb1111-2222","short_id":"bbbb1111","task_id":"nightly","state":"failed",
           "outcome":"failed","succeeded":false,"running":false,"duration_label":"30m",
           "relative_label":"2h ago","error":"tests failed"}
        ],"total_count":2,"failed_count":1,"running_count":0}
    """.trimIndent()

    private val tasksJson = """
        {"tasks":[
          {"id":"nightly","name":"Nightly tests","type":"recurring","state":"queued",
           "enabled":true,"dispatchable":true},
          {"id":"old","name":"Retired","type":"one_off","state":"disabled",
           "enabled":false,"dispatchable":false}
        ]}
    """.trimIndent()

    private fun source(
        runs: () -> String = { runsJson },
        tasks: () -> String = { tasksJson },
        logs: (String, String) -> String = { _, _ -> "log line\n" },
        dispatch: (String) -> String = { """{"started":true,"run_id":"new-run","reason":"capacity available"}""" },
        unauthorized: (Throwable) -> Boolean = { false },
        hostOffline: (Throwable) -> Boolean = { false },
        tooManyPhones: (Throwable) -> Boolean = { false },
    ) = object : RunsSource {
        override fun fetchRunsJson(): String = runs()
        override fun fetchTasksJson(): String = tasks()
        override fun fetchRunLogs(runId: String, stream: String): String = logs(runId, stream)
        override fun dispatchTask(taskId: String): String = dispatch(taskId)
        override fun isUnauthorized(error: Throwable): Boolean = unauthorized(error)
        override fun isHostOffline(error: Throwable): Boolean = hostOffline(error)
        override fun isTooManyPhones(error: Throwable): Boolean = tooManyPhones(error)
    }

    @Test
    fun loadsRunsAndCountsFailures() = runTest(dispatcher) {
        val model = RunsViewModel(source(), dispatcher)
        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        val state = model.state.value
        assertFalse(state.loading)
        assertNull(state.failure)
        assertEquals(2, state.runs?.runs?.size)
        assertEquals(1, state.runs?.failedCount)
        assertEquals("release-notes", state.runs?.runs?.get(0)?.taskId)
    }

    /**
     * Runs and tasks are two core calls, each paying its own direct attempt
     * before any relay fallback. Two slow but healthy calls together exceed one
     * call's budget, so they must be bounded separately, not share one.
     */
    @Test
    fun eachCallGetsItsOwnTimeBudget() = runTest(dispatcher) {
        // Each call blocks a real IO thread until the test releases it, so the
        // test controls exactly how much virtual time each one takes.
        val runsGate = java.util.concurrent.CountDownLatch(1)
        val tasksGate = java.util.concurrent.CountDownLatch(1)
        val tasksStarted = java.util.concurrent.atomic.AtomicBoolean(false)
        try {
            val model = RunsViewModel(
                source(
                    runs = { runsGate.await(); runsJson },
                    tasks = { tasksStarted.set(true); tasksGate.await(); tasksJson },
                ),
                Dispatchers.IO,
            )
            model.refresh()
            dispatcher.scheduler.runCurrent()

            // Runs takes two thirds of a budget, then answers.
            dispatcher.scheduler.advanceTimeBy(LOAD_TIMEOUT_MILLIS * 2 / 3)
            runsGate.countDown()
            awaitIo { tasksStarted.get() }

            // Tasks takes another two thirds. A shared budget would have
            // expired by now; a per-call one has not.
            dispatcher.scheduler.advanceTimeBy(LOAD_TIMEOUT_MILLIS * 2 / 3)
            dispatcher.scheduler.runCurrent()
            assertNull(
                "the second call must not be cut off by time the first one spent",
                model.state.value.failure,
            )
            tasksGate.countDown()
            awaitIo { !model.state.value.loading }

            assertNull(model.state.value.failure)
            assertEquals(2, model.state.value.runs?.runs?.size)
        } finally {
            runsGate.countDown()
            tasksGate.countDown()
        }
    }

    // The released IO thread resumes the view model on the test dispatcher;
    // pump it until the condition holds or a real-time deadline passes.
    private fun awaitIo(condition: () -> Boolean) {
        val deadline = System.nanoTime() + 5_000_000_000L
        while (!condition() && System.nanoTime() < deadline) {
            dispatcher.scheduler.runCurrent()
            Thread.sleep(5)
        }
        dispatcher.scheduler.runCurrent()
        assertTrue("timed out waiting for the view model", condition())
    }

    /** A transport failure must not be reported as a credential problem. */
    @Test
    fun reportsUnreachableSeparatelyFromUnauthorized() = runTest(dispatcher) {
        val model = RunsViewModel(
            source(runs = { throw RuntimeException("connection refused") }),
            dispatcher,
        )
        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(UsageUiState.Failure.UNREACHABLE, model.state.value.failure)
    }

    @Test
    fun reportsUnauthorized() = runTest(dispatcher) {
        val model = RunsViewModel(
            source(
                runs = { throw RuntimeException("401") },
                unauthorized = { true },
            ),
            dispatcher,
        )
        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(UsageUiState.Failure.UNAUTHORIZED, model.state.value.failure)
    }

    /**
     * A host-offline (423) refusal must reach the runs screen as its own
     * case, the same as the usage screen: the desktop, relay, and
     * subscription can all be fine, and the remedy is to check the Mac.
     */
    @Test
    fun reportsHostOfflineDistinctlyFromUnreachable() = runTest(dispatcher) {
        val model = RunsViewModel(
            source(
                runs = { throw RuntimeException("dial relay: no_host") },
                hostOffline = { true },
            ),
            dispatcher,
        )
        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(UsageUiState.Failure.HOST_OFFLINE, model.state.value.failure)
    }

    /**
     * A too-many-phones (409) refusal must reach the runs screen as its own
     * case: the desktop is online and current, and the remedy is to close
     * another phone's session.
     */
    @Test
    fun reportsTooManyPhonesDistinctlyFromUnreachable() = runTest(dispatcher) {
        val model = RunsViewModel(
            source(
                runs = { throw RuntimeException("dial relay: too_many_clients") },
                tooManyPhones = { true },
            ),
            dispatcher,
        )
        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(UsageUiState.Failure.TOO_MANY_PHONES, model.state.value.failure)
    }

    /**
     * A started dispatch and a held-back one look similar but mean opposite
     * things, so the UI must be able to tell them apart.
     */
    @Test
    fun dispatchReportsStarted() = runTest(dispatcher) {
        val model = RunsViewModel(source(), dispatcher)
        model.dispatch("nightly")
        dispatcher.scheduler.advanceUntilIdle()

        val result = model.state.value.lastDispatch
        assertTrue("a started dispatch must report started", result?.started == true)
        assertEquals("new-run", result?.runId)
    }

    @Test
    fun dispatchReportsHeldBackWithTheSchedulersReason() = runTest(dispatcher) {
        val model = RunsViewModel(
            source(dispatch = { """{"started":false,"reason":"weekly pace would be exceeded"}""" }),
            dispatcher,
        )
        model.dispatch("nightly")
        dispatcher.scheduler.advanceUntilIdle()

        val result = model.state.value.lastDispatch
        assertFalse("nothing started", result?.started == true)
        assertEquals("weekly pace would be exceeded", result?.reason)
    }

    @Test
    fun dispatchReportsRefusal() = runTest(dispatcher) {
        val model = RunsViewModel(
            source(dispatch = { """{"started":false,"refused":true,"reason":"task is disabled"}""" }),
            dispatcher,
        )
        model.dispatch("old")
        dispatcher.scheduler.advanceUntilIdle()

        val result = model.state.value.lastDispatch
        assertTrue("a refusal must be marked", result?.refused == true)
        assertEquals("task is disabled", result?.reason)
        assertTrue("A refusal from Queue must still load Runs", model.state.value.hasData)
    }

    /** Refreshing after a dispatch must not leave the old banner on screen. */
    @Test
    fun refreshClearsAStaleDispatchResult() = runTest(dispatcher) {
        val model = RunsViewModel(source(), dispatcher)
        model.dispatch("nightly")
        dispatcher.scheduler.advanceUntilIdle()
        assertTrue(model.state.value.lastDispatch != null)

        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        assertNull("a refresh starts a new picture", model.state.value.lastDispatch)
    }

    @Test
    fun loadsLogsForARun() = runTest(dispatcher) {
        var requested: Pair<String, String>? = null
        val model = RunsViewModel(
            source(logs = { id, stream -> requested = id to stream; "stdout contents" }),
            dispatcher,
        )
        model.loadLogs("aaaa1111-2222")
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals("aaaa1111-2222" to "stdout", requested)
        assertEquals("stdout contents", model.state.value.logs)
    }

    /**
     * A successful load must clear an earlier failure, or the screen keeps
     * claiming to be offline over live data.
     */
    @Test
    fun successfulRefreshClearsAPreviousFailure() = runTest(dispatcher) {
        var fail = true
        val model = RunsViewModel(
            source(runs = { if (fail) throw RuntimeException("down") else runsJson }),
            dispatcher,
        )
        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()
        assertEquals(UsageUiState.Failure.UNREACHABLE, model.state.value.failure)

        fail = false
        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        assertNull(model.state.value.failure)
        assertEquals(2, model.state.value.runs?.runs?.size)
    }

    /**
     * A refresh must not wipe the open run's detail.
     *
     * refresh() runs on every resume, and the detail sheet's visibility is
     * composable-local while its contents live here. Backgrounding the phone
     * while reading a failed run's stderr is exactly when someone is looking,
     * and rebuilding the state from scratch blanks the sheet and silently
     * resets the selected stream back to stdout.
     */
    @Test
    fun refreshPreservesOpenRunDetail() = runTest(dispatcher) {
        val model = RunsViewModel(source(), dispatcher)

        model.loadLogs("aaaa1111-2222", "stderr")
        dispatcher.scheduler.advanceUntilIdle()
        assertEquals("stderr", model.state.value.logStream)
        assertEquals("log line\n", model.state.value.logs)

        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(
            "a refresh must not reset the selected log stream",
            "stderr",
            model.state.value.logStream,
        )
        assertEquals(
            "a refresh must not blank the open run's logs",
            "log line\n",
            model.state.value.logs,
        )
    }
}
