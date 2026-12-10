package com.croutoncreations.redline

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.onRoot
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

/**
 * Renders the Efficiency screen from report fixtures (androidTest assets,
 * invented by assets/efficiency/generate.py) for 1, 2 and 8 accounts, last window and all time, and
 * saves each to the app's external files directory for review. The detail
 * cases tap a row of the 8-account fixture and render that account's view.
 */
class EfficiencyScreenshotTest {

    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()

    private fun fixture(name: String): EfficiencyReport {
        val raw = InstrumentationRegistry.getInstrumentation().context.assets
            .open("efficiency/$name.json").bufferedReader().use { it.readText() }
        return parseEfficiencyReport(raw)
    }

    private fun capture(name: String) {
        val bitmap = compose.onRoot().captureToImage().asAndroidBitmap()
        val directory = InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir("screenshots")!!
        directory.mkdirs()
        File(directory, "efficiency-$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test
    fun rendersEveryLayout() {
        var current by mutableStateOf(EfficiencyUiState())
        compose.setContent {
            EfficiencyScreen(state = current, onSelectRange = {}, onSetIncludeEarly = {}, onRefresh = {})
        }
        for (range in listOf(EfficiencyRange.LAST, EfficiencyRange.ALL)) {
            for (accounts in listOf(1, 2, 8)) {
                val name = "${range.wire}-$accounts"
                current = EfficiencyUiState(range = range, report = fixture(name))
                compose.waitForIdle()
                assertTrue(compose.onAllNodesWithText("EFFICIENCY").fetchSemanticsNodes().isNotEmpty())
                capture(name)
            }
        }
    }

    /** Numbered ranges read in weeks, and the monthly section in months. */
    @Test
    fun namesNumberedRangesInWeeksAndMonths() {
        compose.setContent {
            EfficiencyScreen(
                state = EfficiencyUiState(range = EfficiencyRange.TWELVE, report = fixture("all-8").copy(range = "12")),
                onSelectRange = {}, onSetIncludeEarly = {}, onRefresh = {},
            )
        }
        compose.waitForIdle()
        compose.onNodeWithText("12 wk").assertExists()
        compose.onNodeWithText("Last 12 weeks").assertExists()
        compose.onNode(hasScrollAction()).performScrollToNode(hasText("Monthly quotas · last 12 months"))
        compose.onNodeWithText("Monthly quotas · last 12 months").assertExists()
        capture("12-8")
    }

    /** Opens an account by tapping its row, the way a person would. */
    private fun opensDetailsFor(label: String) = SemanticsMatcher("opens details for $label") {
        it.config.getOrNull(SemanticsActions.OnClick)?.label == "Open details for $label"
    }

    @Test
    fun cardsForOneOrTwoAccountsOpenTheDetail() {
        var current by mutableStateOf(EfficiencyUiState())
        var opened: String? = null
        compose.setContent {
            EfficiencyScreen(state = current, onSelectRange = {}, onSetIncludeEarly = {}, onRefresh = {}, onOpenAccount = { opened = it })
        }
        for (range in listOf(EfficiencyRange.LAST, EfficiencyRange.ALL)) {
            for (accounts in listOf(1, 2)) {
                opened = null
                val report = fixture("${range.wire}-$accounts")
                current = EfficiencyUiState(range = range, report = report)
                compose.waitForIdle()
                val first = report.weekly!!.accounts.first()
                compose.onNode(opensDetailsFor(first.label)).performClick()
                assertEquals("${range.wire}-$accounts", first.providerAccountId, opened)
            }
        }
    }

    private fun tapRow(label: String) {
        compose.onNode(hasContentDescription("$label:", substring = true)).performClick()
        compose.waitForIdle()
    }

    @Test
    fun rendersTheAccountDetail() {
        val allTime = fixture("all-8")
        var current by mutableStateOf(EfficiencyUiState())
        compose.setContent {
            EfficiencyScreen(
                state = current,
                onSelectRange = {},
                onSetIncludeEarly = {},
                onRefresh = {},
                onOpenAccount = { id -> current = current.copy(selectedAccount = id) },
                onCloseAccount = { current = current.copy(selectedAccount = null) },
            )
        }

        // Last window: the ranked list opens Main with its all-time timeline.
        current = EfficiencyUiState(range = EfficiencyRange.LAST, report = fixture("last-8"), allTime = allTime)
        compose.waitForIdle()
        tapRow("Main")
        assertEquals("claude-main", current.selectedAccount)
        compose.onNodeWithText("Every window · all time").assertExists()
        capture("detail-last-main")

        // The on-screen back control returns to the list.
        compose.onNodeWithText("All accounts").performClick()
        compose.waitForIdle()
        assertNull(current.selectedAccount)

        // Monthly quotas open in months.
        tapRow("Cursor")
        assertEquals("cursor-main", current.selectedAccount)
        compose.onNodeWithText("MONTHLY ALLOWANCE USED").assertExists()
        capture("detail-last-cursor")

        // While the all-time report is still loading.
        current = current.copy(selectedAccount = "claude-main", allTime = null, allTimeLoading = true)
        compose.waitForIdle()
        capture("detail-last-main-loading")

        // All time: the leaderboard opens Codex with its own history.
        current = EfficiencyUiState(range = EfficiencyRange.ALL, report = allTime)
        compose.waitForIdle()
        tapRow("Codex")
        assertEquals("codex-main", current.selectedAccount)
        compose.onNodeWithText("Every window · all time").assertExists()
        capture("detail-all-codex")

        // An account with no window in the range says so and offers the way back.
        current = current.copy(selectedAccount = "claude-gone")
        compose.waitForIdle()
        compose.onNodeWithText("← All accounts").assertExists()
        capture("detail-missing")
    }
}
