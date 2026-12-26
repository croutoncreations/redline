import XCTest
@testable import RedlineMobileKit

final class PaceSegmentsTests: XCTestCase {
    func testSpareStopsSolidAtPaceAndHatchesTheRemainingCapacity() {
        let scale = PaceSegments(remaining: 76, elapsed: 55)
        XCTAssertEqual(scale.pace, 45); XCTAssertEqual(scale.solidEnd, 45)
        XCTAssertEqual(scale.hatched, 45...76); XCTAssertEqual(scale.gap, .spare(31))
    }
    func testBehindHatchesBeyondActualAllowanceUpToThePaceMark() {
        let scale = PaceSegments(remaining: 25, elapsed: 55)
        XCTAssertEqual(scale.solidEnd, 25); XCTAssertEqual(scale.hatched, 25...45)
        XCTAssertEqual(scale.gap, .behind(20))
    }
    func testStaleUnopenedAndMissingPaceNeverDrawAHypotheticalGap() {
        for scale in [PaceSegments(remaining: 76, elapsed: 55, known: false), PaceSegments(remaining: 76, elapsed: nil), PaceSegments(remaining: 100, elapsed: 0)] {
            XCTAssertNil(scale.pace); XCTAssertNil(scale.hatched)
            XCTAssertEqual(scale.solidEnd, scale.remaining); XCTAssertEqual(scale.gap, .unknown)
        }
    }
    func testToleranceAndBoundsMatchAndroidWithoutOverrunningTheTrack() {
        let tolerance = PaceSegments(remaining: 51, elapsed: 55)
        XCTAssertEqual(tolerance.solidEnd, 51); XCTAssertNil(tolerance.hatched)
        XCTAssertEqual(PaceSegments(remaining: 5, elapsed: 100).pace, 0)
        XCTAssertEqual(PaceSegments(remaining: -20, elapsed: 50).remaining, 0)
        XCTAssertEqual(PaceSegments(remaining: 120, elapsed: 50).remaining, 100)
        for remaining in 0...100 { for elapsed in 0...100 {
            let scale = PaceSegments(remaining: remaining, elapsed: elapsed)
            XCTAssertTrue((0...100).contains(scale.solidEnd))
            if let range = scale.hatched { XCTAssertTrue((0...100).contains(range.lowerBound)); XCTAssertTrue((0...100).contains(range.upperBound)) }
        } }
    }
}
