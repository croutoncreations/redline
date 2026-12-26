package com.croutoncreations.redline

import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Test

class RunStatusTest {
    @Test
    fun `a run waiting for a usage limit is not shown as failed`() {
        val run = Json { ignoreUnknownKeys = true }.decodeFromString<RunSummary>(
            """{"id":"r","state":"failed","outcome":"usage_limit_waiting","waiting":true}""",
        )
        assertEquals("Paused at usage limit", statusLabel(run))
        assertEquals(Warn, statusTone(run))
    }

    @Test
    fun `a terminal failure is still shown as failed`() {
        val run = RunSummary(id = "r", state = "failed", outcome = "usage_limited")
        assertEquals("Failed", statusLabel(run))
        assertEquals(Danger, statusTone(run))
    }
}
