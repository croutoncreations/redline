import XCTest

final class InboxUITests: XCTestCase {
    @MainActor
    func testOfflineReviewQueueAndUndo() {
        let app = XCUIApplication()
        app.launchArguments = ["--demo"]
        app.launch()
        app.tabBars.buttons["Inbox"].tap()
        let review = app.buttons["review-demo-followup"]
        XCTAssertTrue(review.waitForExistence(timeout: 5))
        review.tap()
        let queue = app.buttons["queue-reviewed"]
        XCTAssertTrue(queue.waitForExistence(timeout: 5))
        queue.tap()
        let undo = app.buttons["undo-followup"]
        XCTAssertTrue(undo.waitForExistence(timeout: 5))
        undo.tap()
        XCTAssertTrue(review.waitForExistence(timeout: 5))
    }
}
