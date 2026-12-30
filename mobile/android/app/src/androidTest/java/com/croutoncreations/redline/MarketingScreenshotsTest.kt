package com.croutoncreations.redline

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.test.platform.app.InstrumentationRegistry
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import java.io.File
import java.time.Instant
import org.junit.Rule
import org.junit.Test

/**
 * Staged marketing captures of the ring layout. Every account, name and
 * number here is made up; nothing comes from a real desktop. Run on demand:
 *
 *   am instrument -w -e class com.croutoncreations.redline.MarketingScreenshotsTest ...
 *
 * and pull `files/marketing/` from the app's external files directory.
 *
 * With `-e frame play` each scene is drawn into an exact 1080 x 1920 px
 * (9:16) frame, the shape Google Play wants for portrait phone screenshots,
 * and written to `files/marketing-play/` instead. Play also wants no alpha
 * channel; flatten the PNGs to RGB before uploading.
 */
class MarketingScreenshotsTest {

    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()

    private val play = InstrumentationRegistry.getArguments().getString("frame") == "play"

    private fun capture(name: String) {
        compose.waitForIdle()
        val node = if (play) compose.onNodeWithTag(PLAY_FRAME) else compose.onRoot()
        val bitmap = node.captureToImage().asAndroidBitmap()
        // A window smaller than 1080 x 1920 px would shrink the frame without
        // saying so; Play needs the exact size, so fail rather than save it.
        if (play) check(bitmap.width == 1080 && bitmap.height == 1920) {
            "Play frame is ${bitmap.width}x${bitmap.height}; run on a device of at least 1080x1920 px"
        }
        val directory = InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir(if (play) "marketing-play" else "marketing")!!
        directory.mkdirs()
        File(directory, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun show(view: UsageView) {
        compose.setContent {
            val screen = @Composable { UsageScreen(state = UsageUiState(view = view, live = LiveState.LIVE), onRetry = {}, rings = true) }
            if (play) {
                // Exactly 1080 x 1920 device pixels, whatever the density.
                val (w, h) = with(LocalDensity.current) { 1080.toDp() to 1920.toDp() }
                Box(Modifier.size(w, h).testTag(PLAY_FRAME)) { screen() }
            } else {
                screen()
            }
        }
        compose.waitForIdle()
    }

    private companion object {
        const val PLAY_FRAME = "play-frame"
    }

    private fun open(name: String) {
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasContentDescription(name, substring = true))
        compose.onAllNodesWithContentDescription(name, substring = true)[0].performClick()
        compose.waitForIdle()
    }

    /** Scrolls the list so [matcher]'s top sits [insetDp] below the scrolling area's top. */
    private fun alignToTop(matcher: androidx.compose.ui.test.SemanticsMatcher, insetDp: Int) {
        // The vertical list; the filter chips are a second, horizontal scroller.
        val scroller = compose.onNode(hasScrollToNodeAction())
        val viewportTop = scroller.fetchSemanticsNode().boundsInRoot.top
        val top = compose.onAllNodes(matcher)[0].fetchSemanticsNode().boundsInRoot.top
        val inset = with(compose.density) { insetDp.dp.toPx() }
        scroller.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, top - viewportTop - inset) }
        compose.waitForIdle()
    }

    private fun at(seconds: Long) = Instant.now().plusSeconds(seconds).toString()
    private fun w(left: Int, elapsed: Int, resets: Long) = Window(remainingPercent = left, elapsedPercent = elapsed, resetsInSeconds = resets, resetsAt = at(resets))

    private val run = Scheduling(decision = "RUN", reason = "weekly surplus ahead of pace")
    private val wait = Scheduling(decision = "WAIT", reason = "current 5-hour reserve protected")

    // --- The cast ---------------------------------------------------------

    private val studio = ProviderUsage(
        id = "studio", provider = "claude", label = "Studio", plan = "Max 20x",
        weekly = w(68, 52, 3 * 86400 + 9 * 3600), session = w(54, 60, 2 * 3600 + 1200),
        scheduling = Scheduling(
            decision = "RUN", reason = "weekly surplus ahead of pace", reservePercent = 20,
            weeklyFloors = listOf(WeeklyFloor(50, 2 * 86400, false), WeeklyFloor(20, 3 * 86400, false)),
        ),
        pools = listOf(Pool(key = "fable", label = "Fable", role = "weekly", remainingPercent = 81, elapsedPercent = 52, resetsInSeconds = 3 * 86400 + 9 * 3600, resetsAt = at(3 * 86400 + 9 * 3600))),
        resetCredits = ResetCredits(
            available = 3,
            expiries = listOf(at(20 * 3600), at(9 * 86400), at(16 * 86400)),
            kinds = listOf(
                ResetKindGroup("full", "Full", 1, expiries = listOf(at(20 * 3600))),
                ResetKindGroup("fable", "Fable", 2, expiries = listOf(at(9 * 86400), at(16 * 86400))),
            ),
        ),
    )
    private val nightly = ProviderUsage(
        id = "nightly", provider = "claude", label = "Nightly builds", plan = "Max 5x",
        weekly = w(41, 70, 2 * 86400), session = w(22, 45, 3 * 3600), scheduling = wait,
    )
    private val research = ProviderUsage(
        id = "research", provider = "codex", label = "Research", plan = "Pro",
        weekly = w(77, 40, 4 * 86400 + 6 * 3600), scheduling = run, bankedResets = 1,
    )
    private val clientWork = ProviderUsage(
        id = "client", provider = "codex", label = "Client work", plan = "Plus",
        weekly = w(18, 55, 3 * 86400), scheduling = Scheduling(decision = "WAIT", reason = "weekly floor armed"),
    )
    private val apiCredits = ProviderUsage(
        id = "api", provider = "openai-api-credits", label = "Prototype lab",
        credits = CreditsView(
            headline = "\$142.50 left", remainingPercent = 71, elapsedPercent = 40, expiresInSeconds = 18 * 86400,
            expiresAt = at(18 * 86400), promoLabel = "\$142.50 of \$200.00 left",
            grants = listOf(CreditGrantView("Credit grant", "\$142.50 of \$200.00", at(18 * 86400))),
        ),
        scheduling = run,
    )
    private val grokPlan = ProviderUsage(
        id = "grok-build", provider = "cursor", label = "Build agent", plan = "Pro", weeklyLabel = "Monthly allowance",
        weekly = w(88, 35, 19 * 86400), scheduling = run,
    )
    private val signedOut = ProviderUsage(
        id = "laptop", provider = "claude", label = "Travel laptop", plan = "Pro", accountStatus = "signed_out", stale = true,
        staleReason = "Claude CLI signed out · run claude login on your computer", weekly = w(35, 50, 2 * 86400),
    )

    private val grok = CursorUsage(
        plan = "Pro", state = "Up to date", tone = "healthy", updatedLabel = "Updated 2 min ago",
        note = "Monthly pools schedule Grok jobs; Grok Bot, on-demand spend and credits never do.",
        groups = listOf(
            CursorGroup(
                "monthly", "Monthly",
                listOf(
                    CursorMeter(label = "Grok Models", hasLimit = true, remainingPercent = 88, elapsedPercent = 35, resetsInSeconds = 19 * 86400, resetsAt = at(19 * 86400)),
                    CursorMeter(label = "Other Models", hasLimit = true, remainingPercent = 59, elapsedPercent = 35, resetsInSeconds = 19 * 86400, resetsAt = at(19 * 86400)),
                    CursorMeter(label = "Total usage", hasLimit = true, remainingPercent = 74, elapsedPercent = 35, resetsInSeconds = 19 * 86400, resetsAt = at(19 * 86400)),
                ),
            ),
            CursorGroup("weekly", "Weekly", listOf(CursorMeter(label = "Grok Bot", hasLimit = true, remainingPercent = 63, elapsedPercent = 45, resetsInSeconds = 4 * 86400, resetsAt = at(4 * 86400)))),
            CursorGroup("on_demand", "On-demand", listOf(CursorMeter(label = "On-demand spend", valueLabel = "\$8.20 spent"))),
        ),
        balances = listOf(CursorBalance(label = "Credit grants", valueLabel = "\$25.00")),
    )

    // --- Scenes -----------------------------------------------------------

    /** The hero: a healthy mixed fleet, nothing broken. */
    @Test
    fun heroFleet() {
        // The 9:16 Play frame fits two rows of tiles whole; the phone fits three.
        val fleet = if (play) listOf(studio, research, nightly, apiCredits) else listOf(studio, research, nightly, apiCredits, grokPlan, clientWork)
        show(UsageView(providers = fleet, cursor = if (play) null else grok))
        capture("01-fleet")
    }

    /**
     * Grok's tiles with a monthly allowance and a behind-pace account. Staged
     * as its own small fleet so it fits unscrolled: scrolling the hero list
     * clamps at the end and leaves half a tile row at the top.
     */
    @Test
    fun grokTiles() {
        show(UsageView(providers = listOf(grokPlan, research), cursor = grok))
        // The 9:16 frame is shorter than the phone: scroll just enough to
        // bring the legend in, keeping the tiles whole.
        compose.onNode(hasScrollToNodeAction()).performScrollToNode(hasContentDescription("Key:", substring = true))
        capture("02-fleet-scrolled")
    }

    /** One broken session lifted into "Needs attention". */
    @Test
    fun needsAttention() {
        show(UsageView(providers = listOf(studio, signedOut, research, nightly, apiCredits)))
        capture("03-needs-attention")
    }

    /** An account's detail: big rings, every meter, floors and banked resets. */
    @Test
    fun accountDetail() {
        show(UsageView(providers = listOf(studio, nightly, research, apiCredits)))
        open("Studio")
        capture("04-detail-top")
        // Scroll so the "Usage meters" card starts just under the nav row,
        // whole, rather than cutting through the hero card above it.
        val scroller = compose.onNode(hasScrollAction())
        val viewportTop = scroller.fetchSemanticsNode().boundsInRoot.top
        val eyebrowTop = compose.onNodeWithText("Usage meters", ignoreCase = true).fetchSemanticsNode().boundsInRoot.top
        // Measured on a Pixel 8 capture: this puts the meters card's top edge
        // about 6dp under the nav row, with the card above fully scrolled away.
        val inset = with(compose.density) { 3.dp.toPx() }
        scroller.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, eyebrowTop - viewportTop - inset) }
        compose.waitForIdle()
        capture("05-detail-bottom")
    }

    /** Grok's monthly pools and the Grok Bot allowance. */
    @Test
    fun grokDetail() {
        show(UsageView(providers = listOf(studio, research), cursor = grok))
        open("Grok, Grok models")
        capture("06-grok-detail")
    }

    /** API credits, paced over the grant's life. */
    @Test
    fun creditsDetail() {
        show(UsageView(providers = listOf(apiCredits, studio, research)))
        open("Prototype lab")
        capture("07-credits-detail")
    }

    /** One account fills the width. */
    @Test
    fun singleAccount() {
        show(UsageView(providers = listOf(studio)))
        capture("08-single-account")
    }

    /** A dozen accounts across providers, three to a row. */
    @Test
    fun dozenAccounts() {
        val names = listOf(
            "Studio" to "claude", "Nightly builds" to "claude", "Docs team" to "claude", "Design review" to "claude",
            "Research" to "codex", "Client work" to "codex", "Data pipeline" to "codex", "Mobile app" to "codex",
            "Build agent" to "cursor", "Prototype lab" to "openai-api-credits", "Eval runs" to "anthropic-api-credits", "Weekend hacks" to "claude",
        )
        val weekly = listOf(68, 41, 83, 57, 77, 18, 92, 46, 88, 0, 0, 64)
        val session = listOf(54, 22, 90, 61, 0, 0, 0, 0, 0, 0, 0, 100)
        val elapsed = listOf(52, 70, 30, 48, 40, 55, 20, 66, 35, 0, 0, 10)
        val accounts = names.mapIndexed { i, (name, provider) ->
            when {
                provider.endsWith("api-credits") -> apiCredits.copy(
                    id = "a$i", provider = provider, label = name,
                    credits = if (i == 9) apiCredits.credits!! else apiCredits.credits!!.copy(
                        // Every figure for the second balance agrees: $61.20 of $100.00.
                        headline = "\$61.20 left", remainingPercent = 61, elapsedPercent = 47,
                        promoLabel = "\$61.20 of \$100.00 left",
                        grants = apiCredits.credits!!.grants.map { it.copy(amountLabel = "\$61.20 of \$100.00") },
                    ),
                )
                provider == "cursor" -> grokPlan.copy(id = "a$i", label = name)
                else -> ProviderUsage(
                    id = "a$i", provider = provider, label = name,
                    plan = if (provider == "claude") "Max 20x" else "Pro",
                    weekly = w(weekly[i], elapsed[i], (3 + i % 4) * 86400L),
                    session = if (provider == "claude") w(session[i], 50, 2 * 3600L + i * 600) else null,
                    scheduling = if (weekly[i] > 50) run else wait,
                    bankedResets = if (i % 5 == 1) 2 else null,
                )
            }
        }
        show(UsageView(providers = accounts))
        // The Play frame fits three whole rows of tiles once the summary and
        // filter chips are scrolled away.
        if (play) alignToTop(hasContentDescription("Studio, Claude", substring = true), 10)
        capture("09-dozen-accounts")
    }
}
