package com.croutoncreations.redline

import android.app.Notification
import android.app.NotificationManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.view.View.MeasureSpec
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assume.assumeTrue
import org.junit.Rule
import org.junit.Test

/** Run explicitly on an isolated, unpaired install. No system notification shade in output. */
class StoreCaptureTest {
    @get:Rule val ui = createAndroidComposeRule<MainActivity>()
    private fun save(name: String, bitmap: Bitmap) {
        ui.activity.openFileOutput("store-$name.png", 0).use {
            check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }
    private fun screen(name: String) {
        ui.waitForIdle()
        Thread.sleep(600)
        save(name, ui.onAllNodes(isRoot()).onLast().captureToImage().asAndroidBitmap())
    }
    private fun tap(title: String) = ui.onNodeWithText(title).performClick()

    @Test fun capture() {
        assumeTrue(InstrumentationRegistry.getArguments().getString("storeDemo") == "offline")
        ui.onNodeWithText("Explore demo").assertExists()
        screen("welcome")
        tap("Explore demo")
        ui.onNodeWithText("Offline demo").assertExists()
        screen("usage")
        tap("Efficiency")
        screen("efficiency")
        tap("4 wk")
        screen("four-weeks")
        tap("Queue")
        ui.waitUntil(5000) { ui.onAllNodesWithText("Refresh developer docs").fetchSemanticsNodes().isNotEmpty() }
        screen("queue")
        ui.onAllNodesWithText("Simulate run")[0].performClick()
        ui.onNode(isDialog()).assertExists()
        ui.onNode(hasAnyAncestor(isDialog()) and hasText("Simulate run")).performClick()
        Thread.sleep(650)
        screen("runs")
        ui.onAllNodesWithText("Refresh developer docs")[0].performClick()
        ui.waitUntil(5000) { ui.onAllNodesWithText("stdout").fetchSemanticsNodes().isNotEmpty() }
        ui.mainClock.advanceTimeBy(1500)
        ui.waitForIdle()
        Thread.sleep(700)
        val automation = InstrumentationRegistry.getInstrumentation().uiAutomation
        check(automation.rootInActiveWindow.packageName == ui.activity.packageName)
        save("logs", automation.takeScreenshot())
        InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK)
        ui.waitForIdle()
        tap("Usage")
        tap("Simulate reset")
        val manager = ui.activity.getSystemService(NotificationManager::class.java)
        fun alert() = manager.activeNotifications.singleOrNull { it.tag?.startsWith("demo.") == true }?.notification
        ui.waitUntil(5000) { alert() != null }
        // Render the system's expanded RemoteViews for this alert alone to avoid other apps' data.
        val notification = checkNotNull(alert())
        ui.runOnIdle {
            val activity = ui.activity
            val remote = checkNotNull(Notification.Builder.recoverBuilder(activity, notification).createBigContentView())
            val parent = android.widget.FrameLayout(activity)
            val view = remote.apply(activity, parent)
            val width = activity.resources.displayMetrics.widthPixels - 56
            view.measure(MeasureSpec.makeMeasureSpec(width, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED))
            view.layout(0, 0, width, view.measuredHeight)
            val bitmap = Bitmap.createBitmap(width, view.measuredHeight, Bitmap.Config.ARGB_8888)
            view.draw(Canvas(bitmap))
            save("alert", bitmap)
        }
        notification.actions.single().actionIntent.send()
        Thread.sleep(900)
        screen("reset")
        tap("Studio")
        screen("detail")
        tap("Leave demo")
    }
}
