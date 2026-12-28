import XCTest
import RedlineCore
import RedlineMobileKit
@testable import Redline

final class RelayBridgeTests: XCTestCase {
    func testPairingPreservesCookieThroughObjectiveCAndGoProxy() throws {
        let bridge = RLRelayFallback { method, path, _, full, _ in
            XCTAssertEqual(method, "POST")
            XCTAssertEqual(path, "/v1/pairing/redeem")
            XCTAssertTrue(full, "Pairing must use the header-preserving selector")
            return #"{"status":204,"header":{"Set-Cookie":["redline_api_session=native-test-credential; Path=/; HttpOnly; Secure"]},"body":""}"#
        }
        var error: NSError?
        let token = CoreRedeemPairingVia("", "one-time", bridge, &error)
        XCTAssertNil(error)
        XCTAssertEqual(token, "native-test-credential")
    }

    func testScopedClientRequiresCompatibleDesktopEvenOverRelay() throws {
        let request = try MobileJSON.decode(PairingRequest.self, from: #"{"base_url":"","pairing_token":"sample"}"#)
        let client = CoreService.scopedClient(PairingConfiguration(request: request, token: "sample"))
        let bridge = RLRelayFallback { method, path, _, _, _ in
            XCTAssertEqual(method, "GET")
            XCTAssertTrue(path?.hasPrefix("/v1/ios/dashboard?") == true)
            return #"404 {"error":"example detail that must not be shown"}"#
        }
        client.setRelayFallback(bridge)
        var error: NSError?
        _ = client.fetchUsage(&error)
        let failure = CoreFailure(try XCTUnwrap(error))
        XCTAssertEqual(failure.message, "Update Redline on your Mac to use this version of the iPhone app.")
    }

    func testCompactFallbackPreservesUnauthorizedAndGoErrorClassification() throws {
        let bridge = RLRelayFallback { _, _, _, full, _ in
            XCTAssertFalse(full)
            return #"401 {"error":"invalid credential"}"#
        }
        let client = try XCTUnwrap(CoreNewClient("", "revoked"))
        client.setRelayFallback(bridge)
        var error: NSError?
        _ = client.fetchUsage(&error)
        XCTAssertNotNil(error)
        XCTAssertTrue(CoreIsUnauthorized(error), "NSError must retain the Go error's classification")
        XCTAssertTrue(CoreFailure(try XCTUnwrap(error)).unauthorized)
    }

    func testCompactFallbackDoesNotTurnARefusedDispatchIntoSuccess() throws {
        let bridge = RLRelayFallback { _, _, _, full, _ in
            XCTAssertFalse(full)
            return #"409 {"error":"Task is already running"}"#
        }
        let client = try XCTUnwrap(CoreNewClient("", "session"))
        client.setRelayFallback(bridge)
        var error: NSError?
        let raw = client.dispatchTask("task", error: &error)
        XCTAssertNil(error)
        let result = try MobileJSON.decode(DispatchResult.self, from: raw)
        XCTAssertFalse(result.started)
        XCTAssertTrue(result.refused)
    }

    func testMalformedPairingNeverOpensANetworkConnection() {
        XCTAssertThrowsError(try CoreService.pair("https://example.com/not-pairing"))
        XCTAssertThrowsError(try CoreService.pair("http://example.com/pair#token=secret"))
    }

    func testFiresaleMutationsKeepHTTPMethodsBodiesAndTypedErrors() throws {
        let client = try XCTUnwrap(CoreNewClient("", "session"))
        let bridge = RLRelayFallback { method, path, body, _, _ in
            XCTAssertEqual(path, method == "DELETE" ? "/v1/firesales/studio" : "/v1/firesales")
            if method == "POST" {
                let payload = try? JSONSerialization.jsonObject(with: Data((body ?? "").utf8)) as? [String: String]
                XCTAssertEqual(payload?["account"], "studio")
                XCTAssertEqual(payload?["until"], "2h")
                return "201 {}"
            }
            if method == "DELETE" { return #"404 {"error":"sale ended"}"# }
            return #"404 {"error":"endpoint not found"}"#
        }
        client.setRelayFallback(bridge)
        try client.startFiresale("studio", until: "2h")
        XCTAssertThrowsError(try client.stopFiresale("studio")) { XCTAssertTrue(CoreIsNotFound($0 as NSError)) }
        var error: NSError?
        _ = client.listFiresales(&error)
        XCTAssertTrue(CoreIsNotFound(try XCTUnwrap(error)))
    }
}
