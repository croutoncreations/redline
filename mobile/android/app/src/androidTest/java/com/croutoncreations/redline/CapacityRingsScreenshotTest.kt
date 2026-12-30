package com.croutoncreations.redline

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

/**
 * The ring layout from synthetic fixtures (no demo, no account): a broken
 * session under "Needs attention", a monthly allowance labelled "Mo", and
 * Cursor's card split into a pools tile and a Grok tile. Captures to the app's
 * external files directory for review.
 */
class CapacityRingsScreenshotTest {

    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()

    private fun capture(name: String) {
        val bitmap = compose.onRoot().captureToImage().asAndroidBitmap()
        val directory = InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir("screenshots")!!
        directory.mkdirs()
        File(directory, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun shows(text: String) = compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()

    private fun window(left: Int, elapsed: Int, resets: Long) = Window(remainingPercent = left, elapsedPercent = elapsed, resetsInSeconds = resets)

    private val view = UsageView(
        providers = listOf(
            ProviderUsage(
                id = "work", provider = "claude", label = "Work", plan = "Max 20x",
                weekly = window(62, 40, 300_000), session = window(48, 55, 7_000), scheduling = Scheduling(decision = "RUN"),
                resetCredits = ResetCredits(
                    available = 2,
                    expiries = listOf(java.time.Instant.now().plusSeconds(18 * 3600).toString(), java.time.Instant.now().plusSeconds(6 * 86400).toString()),
                ),
            ),
            ProviderUsage(
                id = "side", provider = "claude", label = "Side project", accountStatus = "signed_out", stale = true,
                staleReason = "Claude CLI signed out · run claude login on your computer",
                weekly = window(30, 50, 200_000),
            ),
            ProviderUsage(
                id = "codex", provider = "codex", label = "Codex", weekly = window(50, 90, 560_000),
                scheduling = Scheduling(decision = "WAIT"), bankedResets = 1,
            ),
            ProviderUsage(
                id = "cursor-main", provider = "cursor", label = "cursor-main", weeklyLabel = "Monthly allowance",
                weekly = window(100, 30, 900_000), scheduling = Scheduling(decision = "RUN"),
            ),
            ProviderUsage(
                id = "credits", provider = "openai-api-credits", label = "Crouton Creations",
                credits = CreditsView(headline = "\$86.99 left", remainingPercent = 87, elapsedPercent = 30, expiresInSeconds = 1_800_000, promoLabel = "\$86.99 of \$100.00 left"),
                scheduling = Scheduling(decision = "WAIT"),
            ),
        ),
        cursor = CursorUsage(
            plan = "Pro", state = "Up to date", tone = "healthy",
            groups = listOf(
                CursorGroup(
                    "monthly", "Monthly",
                    listOf(
                        CursorMeter(label = "Cursor Models", hasLimit = true, remainingPercent = 100, elapsedPercent = 30, resetsInSeconds = 900_000),
                        CursorMeter(label = "Other Models", hasLimit = true, remainingPercent = 64, elapsedPercent = 30, resetsInSeconds = 900_000),
                        CursorMeter(label = "Total usage", hasLimit = true, remainingPercent = 82, elapsedPercent = 30, resetsInSeconds = 900_000),
                    ),
                ),
                CursorGroup(
                    "weekly", "Weekly",
                    listOf(CursorMeter(label = "Grok Bot", hasLimit = true, remainingPercent = 72, elapsedPercent = 50, resetsInSeconds = 300_000)),
                ),
                CursorGroup(
                    "on_demand", "On-demand",
                    listOf(CursorMeter(label = "On-demand spend", valueLabel = "\$12.40 spent")),
                ),
            ),
            balances = listOf(CursorBalance(label = "Credit grants", valueLabel = "\$20.00")),
            note = "Monthly pools schedule Cursor jobs; Grok Bot, on-demand spend and credits never do.",
        ),
    )

    @Test
    fun ringLayoutSplitsCursorAndFlagsOnlyBrokenSessions() {
        compose.setContent { UsageScreen(state = UsageUiState(view = view, live = LiveState.LIVE), onRetry = {}, rings = true) }
        compose.waitForIdle()
        capture("rings-top")
        assertTrue(shows("Needs attention"))
        // The chip is read as a sentence rather than its glyphs.
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Work"))
        assertTrue(
            compose.onAllNodes(hasContentDescription("2 banked resets, one expires in 18h", substring = true))
                .fetchSemanticsNodes().isNotEmpty(),
        )
        // At large font sizes tiles go to one column; scroll before looking.
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasContentDescription("Crouton Creations", substring = true))
        assertTrue(compose.onAllNodesWithText("\$86.99", substring = true, useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty())
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Grok Bot"))
        compose.waitForIdle()
        capture("rings-cursor")
        assertTrue(shows("Grok models"))
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasContentDescription("cursor-main", substring = true))
        assertTrue(shows("Mo"))
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Grok Bot"))

        // A Grok tile opens its own detail: every meter, then what tiles leave out.
        compose.onAllNodesWithContentDescription("Grok, Grok models", substring = true)[0].performClick()
        compose.waitForIdle()
        capture("rings-grok-detail")
        assertTrue(shows("Other Models"))
        assertTrue(shows("same 0–100% scale"))
        compose.onNodeWithText("Credit grants", substring = true).performScrollTo()
        assertTrue(shows("\$12.40 spent"))
        // ‹ › step to Grok Bot.
        compose.onAllNodesWithContentDescription("Next: Grok Bot")[0].performClick()
        compose.waitForIdle()
        capture("rings-grok-bot-detail")
        assertTrue(shows("2 of 2"))
    }

    @Test
    fun tappingUsageAgainClosesAnOpenDetail() {
        var close by mutableIntStateOf(0)
        compose.setContent {
            UsageScreen(state = UsageUiState(view = view, live = LiveState.LIVE), onRetry = {}, rings = true, closeDetails = close)
        }
        compose.waitForIdle()
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Grok Bot"))
        compose.onAllNodesWithContentDescription("Grok, Grok models", substring = true)[0].performClick()
        compose.waitForIdle()
        assertTrue(shows("Other Models"))
        // What MainActivity does when Usage is tapped while already open.
        close++
        compose.waitForIdle()
        assertFalse(shows("Other Models"))
        // Back on the tile grid (the Grok tiles may be scrolled off screen).
        assertTrue(compose.onAllNodes(hasScrollToNodeAction()).fetchSemanticsNodes().isNotEmpty())
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Grok Bot"))
        assertTrue(shows("Grok models"))
    }
}
