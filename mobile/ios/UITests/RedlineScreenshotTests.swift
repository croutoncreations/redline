import XCTest

/// App Store screenshots from the offline demo (synthetic data only). Run by
/// scripts/capture-ios-screenshots.sh, which sets REDLINE_SCREENSHOTS=1;
/// skipped in ordinary test runs. Attachments are named "<order>-<scene>".
final class RedlineScreenshotTests: XCTestCase {
    override func setUpWithError() throws {
        try XCTSkipUnless(ProcessInfo.processInfo.environment["REDLINE_SCREENSHOTS"] == "1", "Set REDLINE_SCREENSHOTS=1 to capture")
        continueAfterFailure = false
    }

    @MainActor
    func testAppStoreScenes() throws {
        let app = XCUIApplication()
        app.launchArguments = ["--demo", "-usageLayout", "rings"]
        app.launch()
        let studio = app.buttons["account-studio"]
        XCTAssertTrue(studio.waitForExistence(timeout: 10))
        capture("01-usage")

        studio.tap()
        XCTAssertTrue(app.buttons["account-next"].waitForExistence(timeout: 5))
        capture("02-account")
        app.navigationBars.buttons["Capacity"].tap()

        tab(app, "Efficiency")
        let efficiencyStudio = app.buttons["efficiency-account-studio"]
        XCTAssertTrue(efficiencyStudio.waitForExistence(timeout: 5))
        efficiencyStudio.tap()
        XCTAssertTrue(app.descendants(matching: .any)["efficiency-fill-chart"].firstMatch.waitForExistence(timeout: 5))
        capture("03-efficiency")
        app.navigationBars.buttons["Efficiency"].tap()

        tab(app, "Queue")
        XCTAssertTrue(app.buttons["dispatch-docs"].waitForExistence(timeout: 5))
        capture("04-queue")

        tab(app, "Runs")
        let run = app.buttons["run-demo-run-2"]
        XCTAssertTrue(run.waitForExistence(timeout: 5))
        capture("05-runs")
        run.tap()
        XCTAssertTrue(app.staticTexts["run-logs"].waitForExistence(timeout: 5))
        capture("06-run-detail")
        app.navigationBars.buttons["Runs"].tap()

        tab(app, "Usage")
        let grok = app.buttons["grok-card-monthly"]
        for _ in 0..<5 where !grok.isHittable { app.swipeUp() }
        grok.tap()
        XCTAssertTrue(app.descendants(matching: .any)["grok-detail-ring"].firstMatch.waitForExistence(timeout: 5))
        capture("07-grok")
        app.navigationBars.buttons.element(boundBy: 0).tap()

        for _ in 0..<5 where !studio.isHittable { app.swipeDown() }
        studio.tap()
        let start = app.buttons["firesale-start"]
        for _ in 0..<4 where !start.isHittable { app.swipeUp() }
        start.tap()
        XCTAssertTrue(app.buttons["firesale-duration-2h"].waitForExistence(timeout: 5))
        app.buttons["firesale-duration-2h"].tap()
        capture("08-firesale")
    }

    /// iPhone shows a bottom tab bar; iPad shows tabs at the top, outside `tabBars`.
    @MainActor private func tab(_ app: XCUIApplication, _ name: String) {
        let bar = app.tabBars.buttons[name]
        (bar.exists ? bar : app.buttons.matching(NSPredicate(format: "label == %@", name)).firstMatch).tap()
    }

    @MainActor private func capture(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name; attachment.lifetime = .keepAlways
        add(attachment)
    }
}
