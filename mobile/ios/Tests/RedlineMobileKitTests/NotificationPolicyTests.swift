import XCTest
@testable import RedlineMobileKit

final class NotificationPolicyTests: XCTestCase {
    func testPushMetadataCannotInjectAnAddressOrUseAnInvalidCursor() {
        XCTAssertEqual(NotificationPolicy.deliveryID(["delivery_id": "42", "url": "https://evil.example.com"]), 42)
        for value in [true, -1, 0, 1.5, "1.5", "-1", "9007199254740992", "https://evil.example.com", NSNull()] as [Any] {
            XCTAssertNil(NotificationPolicy.deliveryID(["delivery_id": value]))
        }
    }
    func testOnlyTheRequestedDeliveryCanReplaceTheGenericAlert() throws {
        let rows = try MobileJSON.decode([NotificationDelivery].self, from: #"[{"id":42,"title":"Reset","message":"Ready"}]"#)
        XCTAssertEqual(NotificationPolicy.matching(42, in: rows)?.message, "Ready")
        XCTAssertNil(NotificationPolicy.matching(43, in: rows))
    }
    func testActionComesFromDeliveryAndRetractedCompletedOrInvalidActionsAreExcluded() throws {
        func delivery(_ event: String, _ data: [String: String]) throws -> NotificationDelivery {
            let bytes = try JSONSerialization.data(withJSONObject: ["id": 42, "title": "Reset", "message": "Ready", "event_type": event, "data": data])
            return try MobileJSON.decode(NotificationDelivery.self, from: String(decoding: bytes, as: UTF8.self))
        }
        XCTAssertEqual(try delivery("reset.announced", ["kind":"PROMISED","key":"known"]).firesaleAction?.operation, .start)
        XCTAssertEqual(try delivery("firesale.started", ["trigger":"manual","account":"example"]).firesaleAction?.operation, .stop)
        XCTAssertNil(try delivery("reset.announced", ["kind":"COMPLETED","key":"known"]).firesaleAction)
        XCTAssertNil(try delivery("reset.announced", ["kind":"PROMISED","key":"known","retracted":"true"]).firesaleAction)
        XCTAssertNil(try delivery("reset.announced", ["kind":"PROMISED","manual_account":"example","manual_for":"999h"]).firesaleAction)
        XCTAssertNil(try delivery("job.completed", ["manual_account":"example"]).firesaleAction)
    }
    func testNotificationActionIsBoundToPairingAndCannotUseAPNsTargets() throws {
        let raw = #"{"base_url":"https://mac.example","pairing_token":"once"}"#
        let code = try MobileJSON.decode(PairingRequest.self, from: raw)
        let first = PairingConfiguration(request: code, token: "first"), second = PairingConfiguration(request: code, token: "second")
        let info: [AnyHashable: Any] = ["delivery_id":"42","redline_pairing":NotificationPolicy.pairingBinding(first),"redline_action":"start","target":"attacker","url":"https://attacker.example"]
        XCTAssertEqual(NotificationPolicy.request(actionIdentifier: NotificationPolicy.startAction, info: info, pairing: first)?.deliveryID, 42)
        XCTAssertNil(NotificationPolicy.request(actionIdentifier: NotificationPolicy.startAction, info: info, pairing: second))
        XCTAssertNil(NotificationPolicy.request(actionIdentifier: NotificationPolicy.stopAction, info: info, pairing: first))
        XCTAssertNil(NotificationPolicy.request(actionIdentifier: "OPEN_REDLINE", info: info, pairing: first))
    }
    func testOnlyRecentDeliveriesCanOfferNotificationActions() throws {
        let at = try XCTUnwrap(DisplayTime.date("2026-12-02T12:00:00Z"))
        let delivery = try MobileJSON.decode(NotificationDelivery.self, from: #"{"id":42,"title":"Reset","message":"Ready","created_at":"2026-12-02T12:00:00Z"}"#)
        XCTAssertTrue(NotificationPolicy.isFresh(delivery, now: at))
        XCTAssertFalse(NotificationPolicy.isFresh(delivery, now: at.addingTimeInterval(86401)))
        XCTAssertFalse(NotificationPolicy.isFresh(delivery, now: at.addingTimeInterval(-301)))
    }
}

extension NotificationPolicyTests {
    func testCategoryAndTestTitle() {
        for (event, expected) in [("reset.announced", "reset_announcements"), ("reset.expiring", "resets"),
                                  ("account.signed_out", "accounts"), ("firesale.started", "firesale"),
                                  ("run.failed", "errors"), ("primer.failed", "errors"), ("scheduler.error", "errors"),
                                  ("run.completed", "jobs")] {
            let delivery = NotificationDelivery(id: 1, title: "Example", message: "", eventType: event, data: ["test": "true"], createdAt: nil)
            XCTAssertEqual(delivery.topic.rawValue, expected)
            XCTAssertEqual(delivery.displayTitle, "Test: Example")
        }
        let paused = NotificationDelivery(id: 2, title: "Test alert", message: "", eventType: "run.failed",
                                          data: ["test": "true", "outcome": "usage_limit_waiting"], createdAt: nil)
        XCTAssertEqual(paused.topic, .jobs)
        XCTAssertEqual(paused.displayTitle, "Test alert")
    }

    func testLocalDayAndTimePreserveQuotedTimes() throws {
        let zone = try XCTUnwrap(TimeZone(identifier: "America/Los_Angeles"))
        let text = "Thu 02:10 UTC / Thu 02:10 UTC"
        func local(_ data: [String: String]) -> String {
            NotificationDelivery(id: 3, title: "", message: text, eventType: "reset.announced", data: data, createdAt: nil)
                .localizedMessage(zone: zone, locale: Locale(identifier: "en_GB"))
        }
        let stamp = "2026-12-03T02:10:00Z"
        for key in ["expires_at", "deadline", "effective_reset_at", "window_end"] {
            let localized = local([key: stamp])
            XCTAssertTrue(localized.contains("Wed") && localized.contains("18:10") && localized.hasSuffix(" / Thu 02:10 UTC"))
        }
        XCTAssertTrue(local(["window_end": stamp, "quote_source": "original_post"]).hasPrefix("Thu 02:10 UTC / Wed"))
        XCTAssertEqual(local(["window_end": stamp, "kind": "COMPLETED"]), text)
        XCTAssertEqual(local(["window_end": "bad"]), text)
    }
}

extension NotificationPolicyTests {
    func testQueueOnlyForOnePushWorthyFollowup() {
        func proposal(_ push: String, _ count: String, _ id: String) -> NotificationDelivery {
            NotificationDelivery(id: 1, title: "", message: "", eventType: "followup.proposed",
                                 data: ["push": push, "count": count, "followup_id": id], createdAt: nil)
        }
        XCTAssertEqual(proposal("true", "1", "abc").topic, .followups)
        XCTAssertEqual(proposal("true", "1", "abc").operation, .queue)
        XCTAssertNil(proposal("true", "2", "abc").operation)
        XCTAssertNil(proposal("false", "1", "abc").operation)
        XCTAssertNil(proposal("true", "1", "").operation)
    }
}
