package com.croutoncreations.redline

import java.time.Instant
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class ResetsTest {
    private val dispatcher = StandardTestDispatcher()
    @Before fun setup() = Dispatchers.setMain(dispatcher)
    @After fun cleanup() = Dispatchers.resetMain()

    private fun delivery(type: String, vararg data: Pair<String, String>) = PushDelivery(1, type, "t", "m", mapOf(*data))

    @Test fun resetAlertsOpenTheirReset() {
        assertEquals("announcement:1", delivery("reset.announced", "key" to "announcement:1").resetsTarget)
        assertEquals("banked", delivery("reset.expiring").resetsTarget)
        assertEquals("announcement:1", delivery("firesale.started", "announcement_key" to "announcement:1").resetsTarget)
        assertNull(delivery("firesale.started", "trigger" to "manual").resetsTarget)
        assertNull(delivery("run.failed").resetsTarget)
    }

    @Test fun dismissalHidesOnlyThatNotice() {
        val now = Instant.parse("2026-07-20T12:00:00Z")
        val first = ResetNotice("a:1", text = "Codex reset expected by", at = "2026-07-22T12:00:00Z")
        val moved = first.copy(id = "a:2")
        val past = ResetNotice("b", text = "old", at = "2026-07-20T11:00:00Z")
        assertEquals(listOf(moved), visibleNotices(listOf(first, moved, past), setOf("a:1"), now))
        assertEquals("Codex reset expected by TIME · 1 more", resetBannerText(listOf(first, moved)) { "TIME" })
    }

    @Test fun pageAdmitsWhatItDoesNotKnow() {
        val now = Instant.parse("2026-07-20T12:00:00Z")
        assertEquals("Could not check for announcements", ResetsView(monitoring = true, checkFailed = true).emptyPending().first)
        assertEquals("Waiting for the first check.", ResetsView(monitoring = true).emptyPending().second)
        val late = ResetsView(announced = AnnouncedResets(listOf(AnnouncedReset("k", expectedBy = "2026-07-20T11:59:00Z"))))
        assertEquals(listOf("2026-07-20T11:59:00Z"), late.outdated(now))
        assertTrue(late.outdated(now.minusSeconds(120)).isEmpty())
        assertEquals(setOf("a", "b"), dismissNotices(setOf("a"), listOf(ResetNotice("b", text = ""))))
    }

    private class Source : ResetsSource {
        var fetchError: Exception? = null
        var actionError: Exception? = null
        var missing = false
        override fun fetchResetsJson(): String { fetchError?.let { throw it }; return """{"monitoring":true,"unknown":1}""" }
        override fun announcementFiresale(key: String, action: String) { actionError?.let { throw it } }
        override fun isNotFound(error: Throwable) = missing
    }

    @Test fun failuresKeepTheLastPage() = runTest(dispatcher) {
        val source = Source()
        val model = ResetsViewModel(source, dispatcher)
        model.refresh(); runCurrent()
        source.actionError = Exception("no matching announcement")
        model.firesale("k", "start"); runCurrent()
        assertEquals("no matching announcement", model.state.value.error)
        assertTrue(!model.state.value.working)
        source.fetchError = Exception("offline")
        model.refresh(); runCurrent()
        assertNotNull(model.state.value.view)
        source.missing = true
        model.refresh(); runCurrent()
        assertTrue(model.state.value.notSupported)
        assertNull(model.state.value.error)
    }

    @Test fun offlineDemoHasEverySection() {
        val view = redlineJson.decodeFromString<ResetsView>(DemoSession().fetchResetsJson())
        assertTrue(view.announced.pending.isNotEmpty() && view.announced.recent.isNotEmpty())
        assertTrue(view.banked.available.isNotEmpty() && view.banked.recent.isNotEmpty())
    }
}
