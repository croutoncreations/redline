package com.croutoncreations.redline

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class EfficiencyViewModelTest {
    private val dispatcher = StandardTestDispatcher()
    @Before fun setup() = Dispatchers.setMain(dispatcher)
    @After fun cleanup() = Dispatchers.resetMain()

    private class Source : EfficiencySource {
        val calls = mutableListOf<Pair<String, Boolean>>()
        var error: Exception? = null
        var missing = false
        var raw: (String) -> String = { range ->
            """{"range":"$range","groups":[{"period":"weekly","unit":"wk",
               "totals":{"windows":1,"used":0.5,"lost":0.5,"redline":null},
               "accounts":[{"provider_account_id":"a","label":"Alpha","provider":"claude",
               "windows":1,"used":0.5,"lost":0.5,"redline":null}]}]}"""
        }
        override fun fetch(range: String, excludeEarly: Boolean): String {
            calls += range to excludeEarly
            error?.let { throw it }
            return raw(range)
        }
        override fun isNotFound(error: Throwable) = missing
    }

    @Test
    fun opensOnLastWindowIncludingEarlyResets() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, dispatcher)
        assertEquals(EfficiencyRange.LAST, model.state.value.range)
        assertTrue(model.state.value.includeEarly)
        model.refresh()
        assertTrue(model.state.value.loading)
        runCurrent()
        assertEquals(listOf("last" to false), source.calls)
        assertFalse(model.state.value.loading)
        assertEquals("last", model.state.value.report?.range)
    }

    @Test
    fun changingRangeAndEarlyRefetchesWithThem() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, dispatcher)
        model.selectRange(EfficiencyRange.ALL); runCurrent()
        model.setIncludeEarly(false); runCurrent()
        assertEquals(listOf("all" to false, "all" to true), source.calls)
        assertEquals(EfficiencyRange.ALL, model.state.value.range)
        assertFalse(model.state.value.includeEarly)
    }

    @Test
    fun selectingTheSameRangeDoesNotRefetch() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, dispatcher)
        model.refresh(); runCurrent()
        model.selectRange(EfficiencyRange.LAST); runCurrent()
        model.setIncludeEarly(true); runCurrent()
        assertEquals(1, source.calls.size)
    }

    @Test
    fun aNewRequestSupersedesTheOneInFlight() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, dispatcher)
        model.refresh()
        model.selectRange(EfficiencyRange.TWELVE)
        runCurrent()
        assertEquals("12", model.state.value.report?.range)
        assertFalse(model.state.value.loading)
    }

    @Test
    fun anOldDesktopIsReportedAsNotSupported() = runTest(dispatcher) {
        val source = Source().apply { error = IllegalStateException("404"); missing = true }
        val model = EfficiencyViewModel(source, dispatcher)
        model.refresh(); runCurrent()
        assertTrue(model.state.value.notSupported)
        assertNull(model.state.value.error)
        assertFalse(model.state.value.loading)
    }

    @Test
    fun anOrdinaryFailureAfterA404IsNotReportedAsAnOldDesktop() = runTest(dispatcher) {
        val source = Source().apply { error = IllegalStateException("404"); missing = true }
        val model = EfficiencyViewModel(source, dispatcher)
        model.refresh(); runCurrent()
        source.error = IllegalStateException("Connection refused"); source.missing = false
        model.refresh(); runCurrent()
        assertFalse(model.state.value.notSupported)
        assertEquals("Connection refused", model.state.value.error)
    }

    @Test
    fun aFailedRefreshKeepsTheDataAndSaysWhy() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, dispatcher)
        model.refresh(); runCurrent()
        source.error = IllegalStateException("asleep")
        model.refresh(); runCurrent()
        assertNotNull(model.state.value.report)
        assertEquals("asleep", model.state.value.error)
        assertFalse(model.state.value.loading)
        source.error = null
        model.refresh(); runCurrent()
        assertNull(model.state.value.error)
    }

    @Test
    fun malformedJsonIsAnErrorNotACrash() = runTest(dispatcher) {
        val source = Source().apply { raw = { "not json" } }
        val model = EfficiencyViewModel(source, dispatcher)
        model.refresh(); runCurrent()
        assertNotNull(model.state.value.error)
        assertNull(model.state.value.report)
    }

    @Test
    fun openingAnAccountOnTheLastWindowAlsoFetchesItsAllTimeHistory() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, ioDispatcher = dispatcher)
        model.refresh(); runCurrent()
        model.openAccount("a"); runCurrent()
        assertEquals("a", model.state.value.selectedAccount)
        assertEquals(listOf("last" to false, "all" to false), source.calls)
        assertEquals("all", model.state.value.allTime?.range)
        // Already fetched: opening another account doesn't ask again.
        model.closeAccount()
        assertNull(model.state.value.selectedAccount)
        model.openAccount("a"); runCurrent()
        assertEquals(2, source.calls.size)
    }

    @Test
    fun theAllTimeRangeIsItsOwnComparison() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, ioDispatcher = dispatcher)
        model.selectRange(EfficiencyRange.ALL); runCurrent()
        model.openAccount("a"); runCurrent()
        assertEquals(listOf("all" to false), source.calls)
    }

    @Test
    fun rangeAndEarlyChangesKeepTheAccountSelectedAndRefetchAllTime() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, ioDispatcher = dispatcher)
        model.refresh(); runCurrent()
        model.openAccount("a"); runCurrent()
        model.selectRange(EfficiencyRange.FOUR); runCurrent()
        assertEquals("a", model.state.value.selectedAccount)
        model.setIncludeEarly(false); runCurrent()
        assertEquals("a", model.state.value.selectedAccount)
        // The comparison follows the early-reset choice.
        assertEquals("all" to true, source.calls.last())
        assertNotNull(model.state.value.allTime)
    }

    @Test
    fun aFailedAllTimeFetchLeavesTheDetailUsable() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, ioDispatcher = dispatcher)
        model.refresh(); runCurrent()
        source.error = IllegalStateException("asleep")
        model.openAccount("a"); runCurrent()
        assertEquals("a", model.state.value.selectedAccount)
        assertNull(model.state.value.allTime)
        assertNull(model.state.value.error)
        assertNotNull(model.state.value.report)
        assertFalse(model.state.value.allTimeLoading)
    }

    @Test
    fun theSelectionIsRestoredFromSavedState() = runTest(dispatcher) {
        val saved = androidx.lifecycle.SavedStateHandle()
        val first = EfficiencyViewModel(Source(), dispatcher, saved)
        first.selectRange(EfficiencyRange.TWELVE); runCurrent()
        first.openAccount("a"); runCurrent()
        val restored = EfficiencyViewModel(Source(), dispatcher, saved)
        assertEquals("a", restored.state.value.selectedAccount)
        assertEquals(EfficiencyRange.TWELVE, restored.state.value.range)
        restored.closeAccount()
        assertNull(EfficiencyViewModel(Source(), dispatcher, saved).state.value.selectedAccount)
    }

    @Test
    fun refreshingOverDataIsNotAColdLoad() = runTest(dispatcher) {
        val source = Source()
        val model = EfficiencyViewModel(source, dispatcher)
        model.refresh(); runCurrent()
        model.refresh()
        assertTrue(model.state.value.refreshing)
        assertTrue(model.state.value.loading)
        runCurrent()
        assertFalse(model.state.value.refreshing)
    }
}
