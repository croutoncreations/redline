import XCTest

final class RedlineUITests: XCTestCase {
    @MainActor
    func testSchedulingDisableAndEnable() {
        let app = XCUIApplication()
        app.launchArguments = ["--demo", "-usageLayout", "rings"]
        app.launch()
        app.buttons["settings"].tap()
        let disable = app.buttons["disable-scheduling"]
        XCTAssertTrue(disable.waitForExistence(timeout: 5))
        disable.tap()
        app.sheets.buttons["Disable"].tap()
        XCTAssertTrue(disable.waitForNonExistence(timeout: 5))
        app.buttons["Done"].tap()
        let enable = app.buttons["enable-scheduling"]
        XCTAssertTrue(enable.waitForExistence(timeout: 5))
        saveScreenshot("scheduling-paused")
        enable.tap()
        app.sheets.buttons["Enable"].tap()
        XCTAssertTrue(enable.waitForNonExistence(timeout: 5))
    }

    @MainActor
    func testResetsPageFromBannerAndAfterDismissal() {
        let app = XCUIApplication()
        app.launchArguments = ["--demo", "-usageLayout", "rings"]
        app.launch()
        let banner = app.buttons["resets-banner"]
        XCTAssertTrue(banner.waitForExistence(timeout: 10))
        saveScreenshot("resets-banner")
        banner.tap()
        let firesale = app.buttons["reset-firesale"]
        XCTAssertTrue(firesale.waitForExistence(timeout: 5))
        saveScreenshot("resets-announced")
        firesale.tap()
        app.sheets.buttons["Start firesale"].tap()
        XCTAssertTrue(app.buttons["Stop firesale"].waitForExistence(timeout: 5))
        app.segmentedControls["resets-section"].buttons.element(boundBy: 1).tap()
        XCTAssertTrue(app.staticTexts["3 resets"].waitForExistence(timeout: 5))
        saveScreenshot("resets-banked")
        app.navigationBars["Resets"].buttons["Done"].tap()
        app.buttons["resets-dismiss"].tap()
        let link = app.buttons["resets-link"]
        XCTAssertTrue(link.waitForExistence(timeout: 5))
        XCTAssertFalse(banner.exists)
        saveScreenshot("resets-dismissed")
        link.tap()
        XCTAssertTrue(firesale.waitForExistence(timeout: 5))
    }

    @MainActor
    func testResetAlertReplacesAnOpenSheet() {
        let app = XCUIApplication()
        app.launchArguments = ["--demo", "--demo-reset-alert"]
        app.launch()
        app.tabBars.buttons["Queue"].tap()
        let manage = app.buttons["Manage tasks"].firstMatch
        XCTAssertTrue(manage.waitForExistence(timeout: 5))
        manage.tap()
        XCTAssertTrue(app.navigationBars["Resets"].waitForExistence(timeout: 20))
        // The reset the alert named is expanded.
        XCTAssertTrue(app.staticTexts["The deadline passed without a completion report."].waitForExistence(timeout: 5))
        saveScreenshot("resets-from-alert")
    }

    @MainActor
    func testPrivacyPolicyAccessibleBeforeAndAfterPairing() {
        let app = XCUIApplication()
        app.launchArguments = ["--unpaired"]
        app.launch()
        let policy = app.descendants(matching: .any)["privacy-policy"].firstMatch
        XCTAssertTrue(policy.waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Try sample accounts and jobs offline. No Mac or account needed."].exists)
        app.buttons["explore-demo"].tap()
        app.buttons["settings"].tap()
        for _ in 0..<3 where !policy.isHittable { app.swipeUp() }
        XCTAssertTrue(policy.isHittable)
    }

    @MainActor
    func testForegroundRefreshRestoresUsageAndOpenGrokDetails() throws {
        let app = XCUIApplication(); app.launchArguments = ["--demo", "-usageLayout", "rings"]; app.launch()
        XCTAssertTrue(app.buttons["account-studio"].waitForExistence(timeout: 5))
        XCUIDevice.shared.press(.home); app.activate()
        XCTAssertTrue(app.buttons.matching(identifier: "account-studio").matching(NSPredicate(format: "NOT (label CONTAINS %@)", "out of date")).firstMatch.waitForExistence(timeout: 5))
        let card = app.buttons["grok-card-monthly"]
        for _ in 0..<4 where !card.isHittable { app.swipeUp() }
        card.tap()
        let ring = app.descendants(matching: .any)["grok-detail-ring"].firstMatch
        XCTAssertTrue(ring.waitForExistence(timeout: 5))
        XCUIDevice.shared.press(.home); app.activate()
        XCTAssertTrue(app.descendants(matching: .any).matching(identifier: "grok-detail-ring").matching(NSPredicate(format: "NOT (label CONTAINS %@)", "out of date")).firstMatch.waitForExistence(timeout: 5))
        saveScreenshot("resumed-grok-colors")
    }
    @MainActor
    func testGrokCardsShowAllowancesAndOpenDetailsInBothLayouts() throws {
        let app = XCUIApplication(); app.launchArguments = ["--demo"]; app.launch()
        app.buttons["settings"].tap()
        app.segmentedControls["usage-layout"].buttons["Rings"].tap()
        app.navigationBars["Settings"].buttons["Done"].tap()
        let monthly = app.buttons["grok-card-monthly"], weekly = app.buttons["grok-card-weekly"]
        for _ in 0..<4 where !weekly.isHittable { app.swipeUp() }
        XCTAssertTrue(monthly.waitForExistence(timeout: 5)); XCTAssertTrue(weekly.exists)
        XCTAssertTrue(monthly.label.contains("Grok Models 88 percent left"))
        XCTAssertTrue(weekly.label.contains("Grok Bot 63 percent left"))
        saveScreenshot("grok-ring-cards")
        monthly.tap()
        XCTAssertTrue(app.navigationBars["Grok usage"].waitForExistence(timeout: 3))
        let ring = app.descendants(matching: .any)["grok-detail-ring"].firstMatch
        XCTAssertTrue(ring.waitForExistence(timeout: 3))
        XCTAssertEqual(ring.value as? String, "3 layers")
        saveScreenshot("grok-layered-detail")
        app.swipeUp()
        saveScreenshot("grok-paced-bars")
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@ AND label CONTAINS %@", "Grok Models 88 percent left, resets in", "23 pts ahead")).firstMatch.exists)
        app.buttons["grok-next"].tap()
        XCTAssertEqual(ring.value as? String, "1 layer")
        app.buttons["grok-previous"].tap()

        app.navigationBars.buttons["Capacity"].tap()
        app.buttons["settings"].tap()
        app.segmentedControls["usage-layout"].buttons["Classic"].tap()
        app.navigationBars["Settings"].buttons["Done"].tap()
        for _ in 0..<4 where !weekly.isHittable { app.swipeUp() }
        XCTAssertTrue(monthly.exists); XCTAssertTrue(weekly.exists)
        saveScreenshot("grok-classic-cards")
        weekly.tap()
        XCTAssertTrue(app.navigationBars["Grok usage"].waitForExistence(timeout: 3))
        app.navigationBars.buttons["Capacity"].tap()
        app.buttons["settings"].tap()
        app.segmentedControls["usage-layout"].buttons["Rings"].tap()
        app.navigationBars["Settings"].buttons["Done"].tap()
    }
    @MainActor
    func testAccountManagementRenameAndLinkApplyLive() throws {
        let app = XCUIApplication(); app.launchArguments = ["--demo", "-usageLayout", "rings"]; app.launch()
        app.buttons["manage-accounts"].tap()
        let rename = app.buttons["account-rename-studio"]
        XCTAssertTrue(rename.waitForExistence(timeout: 5)); rename.tap()
        let name = app.textFields["account-label"]
        XCTAssertTrue(name.waitForExistence(timeout: 3)); name.tap(); name.typeText(" iOS")
        app.buttons["account-save"].tap()
        XCTAssertTrue(app.staticTexts["Studio iOS"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.descendants(matching: .any)["accounts-restart"].firstMatch.exists)
        saveScreenshot("account-management")
        app.buttons["account-discover"].tap()
        let card = app.buttons["discovered-codex@new-example"]
        XCTAssertTrue(card.waitForExistence(timeout: 5))
        saveScreenshot("account-discovery")
        card.tap()
        let label = app.textFields["new-account-label"]
        XCTAssertTrue(label.waitForExistence(timeout: 3)); label.tap(); label.typeText("Review account")
        app.buttons["account-link-confirm"].tap()
        XCTAssertTrue(app.staticTexts["Review account"].waitForExistence(timeout: 5))
        app.swipeUp()
        saveScreenshot("linked-account")
        let remove = app.buttons["account-remove-codex-new-example"]
        XCTAssertTrue(remove.waitForExistence(timeout: 3)); remove.tap()
        app.sheets.buttons["Remove account"].tap()
        let removed = expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: app.staticTexts["Review account"])
        wait(for: [removed], timeout: 5)
    }
    @MainActor
    func testClassicLayoutPersistsAndPagesAccounts() throws {
        let app = XCUIApplication(); app.launchArguments = ["--demo"]; app.launch()
        app.buttons["settings"].tap()
        app.segmentedControls["usage-layout"].buttons["Classic"].tap()
        app.navigationBars["Settings"].buttons["Done"].tap()
        let next = app.buttons["classic-next-codex"]
        XCTAssertTrue(next.waitForExistence(timeout: 5))
        saveScreenshot("classic-layout")
        next.tap()
        saveScreenshot("classic-next-account")
        app.terminate(); app.launch()
        XCTAssertTrue(next.waitForExistence(timeout: 5))
        app.buttons["settings"].tap()
        XCTAssertTrue(app.segmentedControls["usage-layout"].buttons["Classic"].isSelected)
        app.segmentedControls["usage-layout"].buttons["Rings"].tap()
        app.navigationBars["Settings"].buttons["Done"].tap()
        XCTAssertFalse(next.exists)
    }
    @MainActor
    func testFiresaleStartStopAndTaskEnableDisable() throws {
        let app = XCUIApplication()
        app.launchArguments = ["--demo", "-usageLayout", "rings"]
        app.launch()
        let account = app.buttons["account-studio"]
        XCTAssertTrue(account.waitForExistence(timeout: 5)); account.tap()
        let start = app.buttons["firesale-start"]
        XCTAssertTrue(start.waitForExistence(timeout: 5))
        for _ in 0..<6 where !start.isHittable { app.swipeUp() }
        start.tap()
        app.buttons["firesale-duration-2h"].tap()
        saveScreenshot("firesale-duration")
        app.buttons["firesale-confirm"].tap()
        let stop = app.buttons["firesale-stop"]
        XCTAssertTrue(stop.waitForExistence(timeout: 5))
        saveScreenshot("firesale-active")
        stop.tap(); app.sheets.buttons["Stop firesale"].tap()
        XCTAssertTrue(start.waitForExistence(timeout: 5))
        app.tabBars.buttons["Queue"].tap()
        app.buttons["manage-tasks"].tap()
        let toggle = app.buttons["task-toggle-docs"]
        XCTAssertTrue(toggle.waitForExistence(timeout: 5)); toggle.tap()
        app.sheets.buttons["Disable task"].tap()
        XCTAssertTrue(app.staticTexts.matching(identifier: "task-state-docs").matching(NSPredicate(format: "label CONTAINS %@", "Disabled")).firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["task-dispatch-docs"].exists)
        saveScreenshot("disabled-task")
        toggle.tap(); app.sheets.buttons["Enable task"].tap()
        XCTAssertTrue(app.buttons["task-dispatch-docs"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["task-state-docs"].label.contains("Enabled"))
        app.buttons["task-dispatch-docs"].tap()
        app.sheets.buttons["Simulate run"].tap()
        XCTAssertTrue(app.alerts["Redline"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.alerts.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "No real job")).firstMatch.exists)
        app.alerts.buttons["OK"].tap()
    }
    @MainActor
    func testHostedDemoConnectsThroughRelayAndCanBeReleased() throws {
        let app = XCUIApplication()
        app.launchArguments = ["--unpaired", "-usageLayout", "rings"]
        app.launch()
        let hosted = app.buttons["hosted-demo"]
        guard hosted.waitForExistence(timeout: 3) else { throw XCTSkip("Hosted demo is not configured for this build") }
        hosted.tap()
        guard app.staticTexts["Hosted demo · relay"].waitForExistence(timeout: 25) else {
            let error = app.staticTexts["pairing-error"]
            if error.exists && error.label.contains("hosted demo limit") {
                XCTFail("Hosted demo rate limited. Retry after the network window expires.")
            } else { XCTFail("Hosted demo did not connect") }
            return
        }
        // The session banner appears before its first network response. Require
        // a rendered account so a loading screen cannot pass this walkthrough.
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "account-")).firstMatch.waitForExistence(timeout: 20))
        XCTAssertTrue(app.navigationBars["Capacity"].exists)
        XCTAssertFalse(app.tabBars.buttons["Inbox"].exists)
        saveScreenshot("hosted-demo")
        app.tabBars.buttons["Queue"].tap()
        app.buttons["manage-tasks"].tap()
        let toggle = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "task-toggle-")).firstMatch
        XCTAssertTrue(toggle.waitForExistence(timeout: 5))
        let taskID = String(toggle.identifier.dropFirst("task-toggle-".count))
        let disabling = toggle.label == "Disable"
        toggle.tap()
        app.sheets.buttons[disabling ? "Disable task" : "Enable task"].tap()
        XCTAssertTrue(app.staticTexts.matching(identifier: "task-state-\(taskID)").matching(NSPredicate(format: "label CONTAINS %@", disabling ? "Disabled" : "Enabled")).firstMatch.waitForExistence(timeout: 5))
        saveScreenshot("hosted-tasks")
        app.navigationBars["Tasks"].buttons["Done"].tap()
        app.buttons["settings"].tap()
        XCTAssertTrue(app.navigationBars["Settings"].waitForExistence(timeout: 3))
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "Crouton HQ demo")).firstMatch.exists)
        for _ in 0..<4 where !app.buttons["unpair"].exists { app.swipeUp() }
        app.buttons["unpair"].tap()
        app.sheets.buttons["Leave demo"].tap()
        XCTAssertTrue(hosted.waitForExistence(timeout: 5))
    }
    @MainActor
    func testEmptyAndAttentionStates() {
        let app = XCUIApplication()
        app.launchArguments = ["--demo", "--demo-empty", "-usageLayout", "rings"]
        app.launch()
        XCTAssertTrue(app.staticTexts["No accounts yet"].waitForExistence(timeout: 5))
        saveScreenshot("empty")
        app.terminate()
        app.launchArguments = ["--demo", "--demo-attention", "-usageLayout", "rings"]
        app.launch()
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", "Needs attention")).firstMatch.waitForExistence(timeout: 5))
        let stale = app.buttons["account-nightly"]
        XCTAssertTrue(stale.waitForExistence(timeout: 5))
        XCTAssertTrue(stale.label.contains("out of date"))
        saveScreenshot("attention")
    }
    @MainActor
    func testRingsLayoutSummaryTilesAndDetail() {
        let app = XCUIApplication(); app.launchArguments = ["--demo", "-usageLayout", "rings"]; app.launch()
        let studio = app.buttons["account-studio"]
        XCTAssertTrue(studio.waitForExistence(timeout: 5))
        XCTAssertTrue(studio.label.hasPrefix("Studio, Codex Pro. Eligible. 3 banked resets, one expires in 20h. Weekly 68 percent left"))
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "LOWEST ELIGIBLE BALANCE")).firstMatch.exists)
        XCTAssertFalse(app.buttons["filter-all"].exists, "Six accounts do not earn filter chips")
        saveScreenshot("rings-overview")
        app.swipeUp()
        saveScreenshot("rings-overview-scrolled")
        app.swipeUp()
        saveScreenshot("rings-overview-end")
        app.swipeDown(); app.swipeDown()
        studio.tap()
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "Codex · 1 of 4")).firstMatch.waitForExistence(timeout: 3))
        saveScreenshot("rings-account-detail")
        app.swipeUp()
        saveScreenshot("rings-account-meters")
        app.swipeUp()
        saveScreenshot("rings-account-actions")
        app.buttons["account-next"].tap()
        XCTAssertTrue(app.staticTexts["Nightly builds"].waitForExistence(timeout: 3))
        app.navigationBars.buttons["Capacity"].tap()
        let api = app.buttons["account-api"]
        for _ in 0..<4 where !api.isHittable { app.swipeUp() }
        api.tap()
        saveScreenshot("rings-credits-detail")
    }
    @MainActor
    func testRingsFleetFiltersAndThreeColumns() {
        let app = XCUIApplication(); app.launchArguments = ["--demo", "--demo-fleet", "-usageLayout", "rings"]; app.launch()
        let credits = app.buttons["filter-credits"]
        XCTAssertTrue(credits.waitForExistence(timeout: 5))
        XCTAssertEqual(credits.label, "Credits, 2 accounts")
        saveScreenshot("rings-fleet")
        credits.tap()
        XCTAssertTrue(app.buttons["account-api"].waitForExistence(timeout: 3))
        XCTAssertFalse(app.buttons["account-studio"].exists)
        saveScreenshot("rings-fleet-credits")
    }
    @MainActor
    func testRingsAtAccessibilityTextSize() {
        let app = XCUIApplication()
        app.launchArguments = ["--demo", "-usageLayout", "rings", "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityL"]
        app.launch()
        XCTAssertTrue(app.buttons["account-studio"].waitForExistence(timeout: 5))
        saveScreenshot("rings-large-type")
        app.swipeUp()
        saveScreenshot("rings-large-type-scrolled")
        app.swipeDown()
        app.buttons["account-studio"].tap()
        app.swipeUp()
        saveScreenshot("rings-large-type-detail")
    }
    @MainActor
    func testDemoAccountQueueDispatchAndLogs() throws {
        let app = XCUIApplication()
        app.launchArguments = ["--demo", "-usageLayout", "rings"]
        app.launch()
        XCTAssertTrue(app.descendants(matching: .any)["demo-banner"].firstMatch.waitForExistence(timeout: 5))
        let account = app.buttons["account-studio"]
        XCTAssertTrue(account.waitForExistence(timeout: 5))
        account.tap()
        XCTAssertTrue(app.navigationBars["Studio"].waitForExistence(timeout: 3))
        saveScreenshot("account-detail")
        app.tabBars.buttons["Queue"].tap()
        let dispatch = app.buttons["dispatch-docs"]
        XCTAssertTrue(dispatch.waitForExistence(timeout: 5))
        dispatch.tap()
        app.sheets.buttons["Simulate run"].tap()
        XCTAssertTrue(app.alerts["Redline"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.alerts.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "No real job")).firstMatch.exists)
        app.alerts.buttons["OK"].tap()
        app.tabBars.buttons["Runs"].tap()
        let run = app.buttons["run-demo-run-1"]
        XCTAssertTrue(run.waitForExistence(timeout: 5))
        XCTAssertTrue(run.label.contains("NEW"))
        saveScreenshot("runs")
        run.tap()
        XCTAssertTrue(app.staticTexts["run-logs"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["run-logs"].label.contains("No agent command was executed"))
        XCTAssertTrue(app.staticTexts["Run started"].waitForExistence(timeout: 5))
        saveScreenshot("run-timeline")
        app.navigationBars.buttons["Runs"].tap()
        XCTAssertTrue(app.buttons.matching(identifier: "run-demo-run-1").matching(NSPredicate(format: "NOT (label CONTAINS %@)", "NEW")).firstMatch.waitForExistence(timeout: 5))
        app.buttons["run-actions"].tap()
        app.buttons["Mark all read"].tap()
        XCTAssertTrue(app.buttons.matching(identifier: "run-demo-run-2").matching(NSPredicate(format: "NOT (label CONTAINS %@)", "NEW")).firstMatch.waitForExistence(timeout: 5))
    }
    @MainActor
    func testOnboardingInvalidPairingAndDemoExit() {
        let app = XCUIApplication()
        app.launchArguments = ["--unpaired", "-usageLayout", "rings"]
        app.launch()
        XCTAssertTrue(app.buttons["explore-demo"].waitForExistence(timeout: 5))
        saveScreenshot("pairing")
        app.buttons["Paste a pairing code"].tap()
        let code = app.secureTextFields["pairing-code"]
        code.tap(); code.typeText("https://example.com/not-a-code")
        app.buttons["submit-pairing"].tap()
        XCTAssertTrue(app.staticTexts["pairing-error"].waitForExistence(timeout: 5))
        app.buttons["explore-demo"].tap()
        XCTAssertTrue(app.buttons["account-studio"].waitForExistence(timeout: 5))
        saveScreenshot("usage")
        app.buttons["settings"].tap()
        for _ in 0..<4 where !app.buttons["unpair"].exists { app.swipeUp() }
        app.buttons["unpair"].tap()
        app.sheets.buttons["Leave demo"].tap()
        XCTAssertTrue(app.buttons["explore-demo"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["account-studio"].exists)
    }
    @MainActor
    func testEfficiencyListDetailAndRangeSwitch() throws {
        let app = XCUIApplication(); app.launchArguments = ["--demo"]; app.launch()
        app.tabBars.buttons["Efficiency"].tap()
        let studio = app.buttons["efficiency-account-studio"]
        XCTAssertTrue(studio.waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Ranked by allowance used"].exists)
        saveScreenshot("efficiency")
        app.buttons["efficiency-range-12"].tap()
        XCTAssertTrue(app.staticTexts["Leaderboard"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Last 12 weeks"].exists)
        saveScreenshot("efficiency-12")
        studio.tap()
        let history = app.descendants(matching: .any)["efficiency-history-chart"].firstMatch
        XCTAssertTrue(history.waitForExistence(timeout: 5))
        XCTAssertTrue(history.label.contains("Every window · last 12 weeks: 12 windows"))
        app.buttons["efficiency-range-last"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["efficiency-fill-chart"].firstMatch.waitForExistence(timeout: 5))
        let allTime = app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", "Every window · all time")).firstMatch
        XCTAssertTrue(allTime.waitForExistence(timeout: 5))
        saveScreenshot("efficiency-detail")
        app.navigationBars.buttons["Efficiency"].tap()
        XCTAssertTrue(app.staticTexts["Ranked by allowance used"].waitForExistence(timeout: 5))
    }
    @MainActor private func saveScreenshot(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name; attachment.lifetime = .keepAlways
        add(attachment)
    }
}
