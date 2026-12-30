package com.croutoncreations.redline

import android.app.Notification
import android.app.NotificationManager
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Rule
import org.junit.Test

class ReviewDemoTest {
    @get:Rule val ui = createAndroidComposeRule<MainActivity>()

    private fun waitFor(label: String) {
        ui.waitUntil(60000) { ui.onAllNodesWithText(label, substring = true).fetchSemanticsNodes().isNotEmpty() }
    }

    private fun tap(label: String) {
        waitFor(label)
        ui.onNodeWithText(label).performClick()
    }

    // Opt in explicitly. This consumes a temporary synthetic desktop on the public broker.
    @Test fun hosted() {
        assumeTrue(InstrumentationRegistry.getArguments().getString("reviewDemo") == "hosted")
        tap("Connect to hosted demo")
        ui.waitUntil(60000) {
            ui.onAllNodesWithText("Hosted demo").fetchSemanticsNodes().isNotEmpty() ||
                ui.onAllNodesWithText("unavailable", substring = true).fetchSemanticsNodes().isNotEmpty()
        }
        ui.onNodeWithText("Hosted demo").assertExists()
        try {
            tap("Queue")
            ui.waitUntil(30000) {
                listOf("Improve test coverage", "Find and fix one real bug", "Draft release notes").any {
                    ui.onAllNodesWithText(it, substring = true).fetchSemanticsNodes().isNotEmpty()
                }
            }
        } finally {
            tap("Leave demo")
        }
        waitFor("Explore demo")
    }

    @Test fun busyHost() {
        assumeTrue(InstrumentationRegistry.getArguments().getString("reviewDemo") == "busy")
        tap("Connect to hosted demo")
        waitFor("Using offline samples")
        waitFor("Simulate reset")
        tap("Leave demo")
        waitFor("Explore demo")
    }

    private fun openMenu(label: String) {
        ui.onNodeWithContentDescription("More options").performClick()
        tap(label)
    }

    private fun controls(hosted: Boolean) {
        val manager = ui.activity.getSystemService(NotificationManager::class.java)
        openMenu("Settings")
        val toggle = ui.onNodeWithText("Push notifications")
        toggle.performScrollTo().assertIsOn().performClick()
        ui.onNodeWithText("Send test notification").assertDoesNotExist()
        toggle.assertIsOff().performClick()
        val jobs = ui.onNodeWithText("Jobs")
        jobs.performScrollTo().assertIsOn().performClick().assertIsOff()
        ui.onNodeWithText("Send test notification").performScrollTo().performClick()
        if (manager.areNotificationsEnabled()) {
            ui.waitUntil(5000) { manager.activeNotifications.any { it.tag?.startsWith("demo.") == true && it.id == 1 } }
        } else {
            waitFor("Preview only")
        }
        ui.onNodeWithText(if (hosted) "Connection · Hosted relay" else "Connection · Offline simulation").performScrollTo()
        ui.onNodeWithText("Unpair this device").performScrollTo().performClick()
        tap("Cancel")
        tap("Unpair this device")
        tap("Unpair")
        waitFor("Explore demo")
        ui.waitUntil(5000) { manager.activeNotifications.none { it.tag?.startsWith("demo.") == true } }
    }

    @Test fun reviewWithoutNotifications() {
        assumeTrue(!ui.activity.getSystemService(NotificationManager::class.java).areNotificationsEnabled())
        ui.onNodeWithText("Privacy policy").assertExists()
        ui.onNodeWithText("Support").assertExists()
        tap("Paste a pairing code")
        tap("Cancel paste")
        tap("Explore demo")
        waitFor("Studio")
        openMenu("Settings")
        ui.onNodeWithText("Push notifications").performScrollTo().performClick()
        InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK)
        ui.waitUntil(5000) { ui.onAllNodesWithText("Settings").fetchSemanticsNodes().isEmpty() }
        ui.activityRule.scenario.recreate()
        waitFor("Offline demo")
        tap("Simulate reset")
        tap("Start firesale")
        tap("Stop firesale")
        waitFor("back to normal")
        tap("Close")
        tap("Leave demo")
        waitFor("Explore demo")
    }

    @Test fun reviewControls() {
        tap("Explore demo")
        waitFor("Studio")
        openMenu("Accounts")
        waitFor("Rename")
        ui.onAllNodesWithText("Rename")[0].performClick()
        ui.onNode(hasSetTextAction()).performTextReplacement("Demo desk")
        tap("Save")
        waitFor("Demo desk")
        tap("‹ Usage")
        controls(false)
        tap("Explore demo")
        waitFor("Studio")
        ui.onNodeWithText("Demo desk").assertDoesNotExist()
        openMenu("Settings")
        ui.onNodeWithText("Jobs").performScrollTo().assertIsOn()
        ui.onNodeWithText("Unpair this device").performScrollTo().performClick()
        tap("Unpair")
        waitFor("Explore demo")
    }

    @Test fun hostedControls() {
        assumeTrue(InstrumentationRegistry.getArguments().getString("reviewDemo") == "hosted")
        tap("Connect to hosted demo")
        waitFor("Hosted demo")
        ui.onNodeWithText("Hosted demo").assertExists()
        tap("Runs")
        tap("Usage")
        controls(true)
    }

    @Test fun offlineReset() {
        val manager = ui.activity.getSystemService(NotificationManager::class.java)
        assumeTrue(manager.areNotificationsEnabled())
        fun alert() = manager.activeNotifications.singleOrNull { it.tag?.startsWith("demo.") == true }?.notification
        fun message(title: String): Notification {
            ui.waitUntil(8000) { alert()?.extras?.getString(Notification.EXTRA_TITLE) == "Demo · $title" }
            return checkNotNull(alert())
        }
        tap("Explore demo")
        tap("Simulate reset")
        val start = message("Reset announced").actions.single()
        assertTrue(start.title == "Start firesale")
        start.actionIntent.send()
        val stop = message("Firesale started").actions.single()
        assertTrue(stop.title == "Stop firesale")
        stop.actionIntent.send()
        message("Firesale stopped")
        tap("Leave demo")
        waitFor("Explore demo")
        ui.waitUntil(5000) { alert() == null }
        tap("Explore demo")
        start.actionIntent.send()
        ui.waitForIdle()
        assertTrue(alert() == null)
        tap("Leave demo")
    }
}
