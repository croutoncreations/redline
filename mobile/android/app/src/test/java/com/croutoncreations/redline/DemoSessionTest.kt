package com.croutoncreations.redline

import java.time.Instant
import org.junit.Assert.*
import org.junit.Test

class DemoSessionTest {
    private var now = Instant.parse("2026-12-28T12:00:00Z")
    private val demo = DemoSession { now }
    private fun usage() = redlineJson.decodeFromString<UsageView>(demo.fetchUsageJson())
    private fun queue() = redlineJson.decodeFromString<QueueView>(demo.fetchQueueJson("studio"))

    @Test fun sampleAlertIsIsolatedAndRespectsAccountState() {
        val other = DemoSession { now }
        assertNotEquals(demo.controls.tag, other.controls.tag)
        assertTrue(demo.applyDemoAlert(true))
        assertTrue(demo.list().contains("2026-12-28T12:15:00Z"))
        assertFalse(other.list().contains("2026-12-28T12:15:00Z"))
        assertFalse(demo.applyDemoAlert(true))
        assertTrue(demo.applyDemoAlert(false))
        assertFalse(demo.list().contains("2026-12-28T12:15:00Z"))
        demo.controlProvider("studio", "pause")
        assertFalse(demo.applyDemoAlert(true))
        demo.controlProvider("studio", "resume")
        demo.setDisabled("studio", true)
        assertFalse(demo.applyDemoAlert(true))
        demo.removeAccount("studio")
        assertFalse(demo.applyDemoAlert(true))
    }

    @Test fun sampleAccountsStayLocalAndResetOnExit() {
        assertEquals(6, usage().providers.size)
        assertFalse(demo.fetchUsageJson().contains("_RESET}"))
        assertTrue(queue().dispatchAvailable)
        demo.controlProvider("studio", "pause")
        assertFalse(queue().dispatchAvailable)
        demo.controlProvider("studio", "resume")
        demo.setScheduling(false)
        assertFalse(queue().dispatchAvailable)
        demo.renameAccount("studio", "Edited")
        assertEquals("Edited", usage().providers.first().label)
        demo.setDisabled("studio", true)
        assertFalse(usage().providers.any { it.id == "studio" })
        val fresh = redlineJson.decodeFromString<UsageView>(DemoSession().fetchUsageJson())
        assertEquals("Studio", fresh.providers.first().label)
        assertEquals(true, fresh.schedulingEnabled)
    }

    @Test fun simulatedDispatchUpdatesHistoryAndLogs() {
        val task = queue().nextUpTaskId
        demo.controlTask(task, "disable")
        assertTrue(redlineJson.decodeFromString<DispatchView>(demo.dispatchTask(task)).refused)
        demo.controlTask(task, "enable")
        val result = redlineJson.decodeFromString<DispatchView>(demo.dispatchTask(task))
        assertTrue(result.started)
        val runs = redlineJson.decodeFromString<RunListView>(demo.fetchRunsJson())
        assertEquals(result.runId, runs.runs.first().id)
        assertEquals(3, runs.totalCount)
        assertTrue(demo.fetchRunLogs(result.runId, "stdout").contains("Simulation complete"))
        assertTrue(demo.fetchRunLogs("demo-run-2", "stderr").contains("missing"))
        assertEquals(3, redlineJson.decodeFromString<RunEventsView>(demo.fetchRunEvents(result.runId)).events.size)
    }

    @Test fun firesalesExpireAndCanBeStopped() {
        fun active() = redlineJson.decodeFromString<FiresalesView>(demo.list()).manual.size
        demo.start("studio", "15m")
        assertEquals(1, active())
        now = now.plusSeconds(900)
        assertEquals(0, active())
        demo.start("studio", "weekly_reset")
        demo.stop("studio")
        assertEquals(0, active())
    }

    @Test fun efficiencyUsesRealReportShapeAndRangeFilters() {
        val report = parseEfficiencyReport(demo.fetch("4", false))
        assertNotNull(report.monthly)
        val account = report.weekly!!.accounts.first()
        assertEquals(4, account.windows)
        assertEquals(1, account.earlyWindows)
        assertTrue(account.used in 0.0..1.0)
        assertTrue(account.lastWindow!!.curve.isNotEmpty())
        assertEquals(0, parseEfficiencyReport(demo.fetch("4", true)).weekly!!.totals.earlyWindows)
    }
}
