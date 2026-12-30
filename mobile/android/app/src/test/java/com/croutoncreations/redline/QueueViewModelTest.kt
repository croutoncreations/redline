package com.croutoncreations.redline

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class QueueViewModelTest {

    private val dispatcher = StandardTestDispatcher()

    @Before fun setUp() = Dispatchers.setMain(dispatcher)

    @After fun tearDown() = Dispatchers.resetMain()

    private val queueJson = """
        {"provider_account_id":"claude-main","snapshot_label":"1m ago","snapshot_stale":false,
         "dispatch_available":true,"next_up_task_id":"docs-refresh","next_up_name":"Fix docs",
         "ready_count":1,"blocked_count":1,
         "candidates":[
           {"task_id":"docs-refresh","name":"Fix docs","priority":55,"eligible":true,"is_next_up":true},
           {"task_id":"bug-hunt","name":"Find a bug","priority":80,"eligible":false,
            "reason":"cooldown for 4h 27m"}]}
    """.trimIndent()

    private fun source(
        queue: (String) -> String = { queueJson },
        onControl: (String, String) -> Unit = { _, _ -> },
        hostOffline: (Throwable) -> Boolean = { false },
        tooManyPhones: (Throwable) -> Boolean = { false },
    ) = object : QueueSource {
        override fun fetchQueueJson(providerAccountId: String): String = queue(providerAccountId)
        override fun controlProvider(providerAccountId: String, control: String) =
            onControl(providerAccountId, control)
        override fun isUnauthorized(error: Throwable): Boolean = false
        override fun isHostOffline(error: Throwable): Boolean = hostOffline(error)
        override fun isTooManyPhones(error: Throwable): Boolean = tooManyPhones(error)
    }

    @Test
    fun loadsTheQueueForTheSelectedProvider() = runTest(dispatcher) {
        var requested: String? = null
        val model = QueueViewModel(source(queue = { id -> requested = id; queueJson }), dispatcher)

        model.setProviders(listOf("claude-main", "codex-main"))
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals("claude-main", requested)
        assertEquals(2, model.state.value.queue?.candidates?.size)
        assertEquals("Fix docs", model.state.value.queue?.nextUpName)
    }

    /** A hung queue load must end in a retryable failure, not an endless spinner. */
    @Test
    fun aHungLoadBecomesARetryableFailure() = runTest(dispatcher) {
        val release = java.util.concurrent.CountDownLatch(1)
        try {
            val model = QueueViewModel(
                source(queue = { release.await(); queueJson }),
                Dispatchers.IO, // a blocked thread, as on the phone
            )

            model.setProviders(listOf("claude-main"))
            dispatcher.scheduler.runCurrent()
            assertTrue("the load should start", model.state.value.loading)

            dispatcher.scheduler.advanceTimeBy(LOAD_TIMEOUT_MILLIS + 1)
            dispatcher.scheduler.runCurrent()

            assertTrue("the spinner must stop", !model.state.value.loading)
            assertEquals(UsageUiState.Failure.UNREACHABLE, model.state.value.failure)
        } finally {
            release.countDown()
        }
    }

    /** Switching providers must load that provider's queue, not reuse the old one. */
    @Test
    fun switchingProviderReloads() = runTest(dispatcher) {
        val requested = mutableListOf<String>()
        val model = QueueViewModel(source(queue = { id -> requested += id; queueJson }), dispatcher)

        model.setProviders(listOf("claude-main", "codex-main"))
        dispatcher.scheduler.advanceUntilIdle()
        model.selectProvider("codex-main")
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(listOf("claude-main", "codex-main"), requested)
        assertEquals("codex-main", model.state.value.selectedProvider)
    }

    /**
     * A pause changes what the queue will do, so the queue must be reloaded
     * rather than left showing the pre-pause picture.
     */
    @Test
    fun pausingReloadsTheQueue() = runTest(dispatcher) {
        var loads = 0
        var controlled: Pair<String, String>? = null
        val model = QueueViewModel(
            source(
                queue = { loads++; queueJson },
                onControl = { id, action -> controlled = id to action },
            ),
            dispatcher,
        )

        model.setProviders(listOf("claude-main"))
        dispatcher.scheduler.advanceUntilIdle()
        val loadsAfterFirst = loads

        model.controlProvider("pause")
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals("claude-main" to "pause", controlled)
        assertTrue("a control must refresh the queue", loads > loadsAfterFirst)
    }

    @Test
    fun reportsFailuresWithoutLosingTheProviderList() = runTest(dispatcher) {
        val model = QueueViewModel(
            source(queue = { throw RuntimeException("down") }),
            dispatcher,
        )

        model.setProviders(listOf("claude-main", "codex-main"))
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(UsageUiState.Failure.UNREACHABLE, model.state.value.failure)
        // Losing the picker would strand the user on a broken screen.
        assertEquals(2, model.state.value.providers.size)
    }

    /**
     * A host-offline (423) refusal must reach the queue screen as its own
     * case, the same as the usage screen: the desktop, relay, and
     * subscription can all be fine, and the remedy is to check the Mac.
     */
    @Test
    fun reportsHostOfflineDistinctlyFromUnreachable() = runTest(dispatcher) {
        val model = QueueViewModel(
            source(
                queue = { throw RuntimeException("dial relay: no_host") },
                hostOffline = { true },
            ),
            dispatcher,
        )

        model.setProviders(listOf("claude-main"))
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(UsageUiState.Failure.HOST_OFFLINE, model.state.value.failure)
    }

    /**
     * A too-many-phones (409) refusal must reach the queue screen as its own
     * case: the desktop is online and current, and the remedy is to close
     * another phone's session.
     */
    @Test
    fun reportsTooManyPhonesDistinctlyFromUnreachable() = runTest(dispatcher) {
        val model = QueueViewModel(
            source(
                queue = { throw RuntimeException("dial relay: too_many_clients") },
                tooManyPhones = { true },
            ),
            dispatcher,
        )

        model.setProviders(listOf("claude-main"))
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(UsageUiState.Failure.TOO_MANY_PHONES, model.state.value.failure)
    }

    /** A good load clears a stale failure. */
    @Test
    fun successfulLoadClearsAPreviousFailure() = runTest(dispatcher) {
        var fail = true
        val model = QueueViewModel(
            source(queue = { if (fail) throw RuntimeException("down") else queueJson }),
            dispatcher,
        )

        model.setProviders(listOf("claude-main"))
        dispatcher.scheduler.advanceUntilIdle()
        assertEquals(UsageUiState.Failure.UNREACHABLE, model.state.value.failure)

        fail = false
        model.refresh()
        dispatcher.scheduler.advanceUntilIdle()

        assertNull(model.state.value.failure)
    }

    /** An empty provider list must not fire a request for an empty provider. */
    @Test
    fun doesNotLoadWithoutAProvider() = runTest(dispatcher) {
        var loads = 0
        val model = QueueViewModel(source(queue = { loads++; queueJson }), dispatcher)

        model.setProviders(emptyList())
        dispatcher.scheduler.advanceUntilIdle()

        assertEquals(0, loads)
    }
}
