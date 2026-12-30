package com.croutoncreations.redline

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assume.assumeTrue
import org.junit.Rule
import org.junit.Test
import org.json.JSONObject

/** Opt-in only. Run against a disposable empty service or overview fixture. Pass fixtureRoute=relay to require relay-only pairing. */
class DesktopCompatibilityTest {
    @get:Rule val ui = createAndroidComposeRule<MainActivity>()

    @Test fun direct() {
        val host = InstrumentationRegistry.getArguments().getString("fixtureOS")
        assumeTrue(BuildConfig.DEBUG && host in listOf("windows", "linux"))
        val mode = InstrumentationRegistry.getArguments().getString("fixtureMode")
        require(mode == "service" || mode == "demo")
        val app = ui.activity
        check(!RedlineSettings(app).isPaired)
        val code = app.openFileInput("fixture-url").bufferedReader().use { it.readText().trim() }
        app.deleteFile("fixture-url")
        val route = InstrumentationRegistry.getArguments().getString("fixtureRoute", "direct")
        require(route == "direct" || route == "relay")
        val relayOnly = route == "relay"
        val prefix = if (relayOnly) "https://relay/pair#" else "http://127.0.0.1:17446/pair#token="
        require(code.startsWith(prefix))
        fun tap(label: String) = ui.onNodeWithText(label).performClick()
        tap("Paste a pairing code")
        ui.onNode(hasSetTextAction()).performTextReplacement(code)
        tap("Pair this device")
        val settings = RedlineSettings(app)
        ui.waitUntil(15000) { settings.isPaired }
        if (relayOnly) {
            check(settings.baseUrl.isEmpty() && settings.relayConfigured)
        } else {
            check(settings.baseUrl == "http://127.0.0.1:17446")
        }
        val client = CoreClientHolder.shared(settings).client()
        val usage = client.fetchUsage()
        check("codex-main" in usage)
        if (mode == "service") {
            if (relayOnly) {
                check(client.fetchAccounts().contains("codex-main"))
                check(client.fetchQueue("codex-main").isNotBlank())
                check(client.fetchEfficiency("last", false).isNotBlank())
                check(client.fetchRuns().isNotBlank())
                check(client.fetchNotificationsAfter(0, 10).isNotBlank())
                CoreClientHolder.shared(settings).dropRelay()
                check(client.fetchUsage().contains("codex-main"))
                ui.activityRule.scenario.recreate()
                ui.waitUntil(8000) { ui.onAllNodesWithText("Usage").fetchSemanticsNodes().isNotEmpty() }
            }
            check("Mac" !in usage)
            client.startFiresale("codex-main", "15m")
            try {
                check("codex-main" in JSONObject(client.listFiresales()).getJSONArray("manual").toString())
            } finally { client.stopFiresale("codex-main") }
            check(JSONObject(client.listFiresales()).getJSONArray("manual").length() == 0)
            client.registerPush("android", "fcm", "redline-local-fixture-no-delivery")
            client.unregisterPush()
            client.setScheduling(true)
            try {
                check(JSONObject(client.fetchUsage()).getBoolean("scheduling_enabled"))
            } finally { client.setScheduling(false) }
            unpair(settings)
            return
        }
        check("claude-main" in usage)
        check("codex-main" in client.fetchAccounts())
        check("bug-hunt" in client.fetchQueue("codex-main"))
        check("demo-run-release" in client.fetchRuns())
        check(client.fetchRunLogs("demo-run-release", "stdout").isNotBlank())
        check(client.fetchEfficiency("last", false).isNotBlank())
        check(client.fetchNotificationsAfter(0, 10).isNotBlank())
        client.controlProvider("codex-main", "pause")
        try {
            check(client.fetchQueue("codex-main").contains("\"dispatch_available\":false"))
        } finally { client.controlProvider("codex-main", "resume") }
        check("codex-main" in client.listFiresales())
        check(!JSONObject(client.dispatchTask("bug-hunt")).getBoolean("started"))
        val run = JSONObject(client.dispatchTask("test-coverage"))
        check(run.getBoolean("started")) { run.optString("reason") }
        check(run.getString("run_id") in client.fetchRuns())
        tap("Queue")
        ui.waitUntil(8000) { ui.onAllNodesWithText("DISPATCH QUEUE").fetchSemanticsNodes().isNotEmpty() }
        tap("Efficiency")
        tap("4 wk")
        tap("Runs")
        ui.waitUntil(8000) { ui.onAllNodesWithText("Draft release notes").fetchSemanticsNodes().isNotEmpty() }
        tap("Usage")
        unpair(settings)
    }

    private fun unpair(settings: RedlineSettings) {
        fun tap(label: String) = ui.onNodeWithText(label).performClick()
        ui.onNodeWithContentDescription("More options").performClick()
        tap("Unpair this device")
        tap("Unpair")
        ui.waitUntil(6000) { !settings.isPaired }
    }
}
