import XCTest
@testable import RedlineMobileKit

final class ReviewPromptTests: XCTestCase {
    private func history(_ ids: [String], running: Int = 0) throws -> RunList {
        let runs = try ids.map { id in
            try MobileJSON.decode(RunSummary.self, from: """
            {"id":"\(id)","name":"","relative_label":"","duration_label":"","state":"failed","running":false,"succeeded":false,"waiting":\(id == "waiting")}
            """)
        }
        return RunList(runs: runs, totalCount: ids.count, runningCount: running, failedCount: nil)
    }

    func testNeedsDistinctCompletionsAcrossSessionsAndCountsFailures() throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let first = ReviewPrompt(defaults: defaults)
        let old = try history(["a", "b", "c"])
        XCTAssertFalse(first.observe(old, isDemo: true))
        let second = ReviewPrompt(defaults: defaults)
        XCTAssertFalse(second.observe(try history(["a", "b", "d"]), isDemo: false))
        XCTAssertFalse(second.observe(old, isDemo: false))
        let next = ReviewPrompt(defaults: defaults)
        XCTAssertFalse(next.observe(old, isDemo: false))
        XCTAssertFalse(next.observe(try history(["a", "b", "d", "waiting"]), isDemo: true))
        XCTAssertFalse(next.observe(try history(["a", "d", "d", "waiting"]), isDemo: false))
        XCTAssertFalse(next.observe(try history(["a", "b", "d"], running: 1), isDemo: false))
        XCTAssertTrue(next.observe(try history(["a", "b", "d"]), isDemo: false))
        let attempted = Date()
        XCTAssertTrue(next.claim(version: "1.0.0", now: attempted))
        XCTAssertFalse(next.claim(version: "1.0.0"))
        let later = ReviewPrompt(defaults: defaults)
        XCTAssertTrue(later.observe(old, isDemo: false))
        XCTAssertFalse(later.claim(version: "1.0.0"))
        XCTAssertFalse(later.claim(version: "1.1.0"))
        let future = attempted.addingTimeInterval(121 * 86_400)
        XCTAssertFalse(later.claim(version: "1.0.0", now: future))
        XCTAssertTrue(later.claim(version: "1.1.0", now: future))
    }

    func testDemoAndUnpairCannotCarryEligibilityIntoRealSessions() throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let runs = try history(["a", "b", "c"])
        XCTAssertFalse(ReviewPrompt(defaults: defaults).observe(runs, isDemo: false))
        let prompt = ReviewPrompt(defaults: defaults)
        let updated = try history(["a", "b", "d"])
        XCTAssertFalse(prompt.observe(updated, isDemo: true))
        XCTAssertFalse(prompt.claim(version: "1.0.0"))
        XCTAssertTrue(prompt.observe(updated, isDemo: false))
        prompt.forgetHistory()
        XCTAssertFalse(prompt.claim(version: "1.0.0"))
        XCTAssertFalse(ReviewPrompt(defaults: defaults).observe(runs, isDemo: false))
    }
}
