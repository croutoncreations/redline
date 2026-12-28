import XCTest
import RedlineMobileKit
@testable import Redline

final class KeychainTests: XCTestCase {
    func testPairingRoundTripReplacementAndUnpairUseRealKeychain() throws {
        // A unique service prevents this test from touching a user's pairing.
        let store = KeychainPairingStore(service: "com.croutoncreations.redline.tests.\(UUID().uuidString)")
        defer { try? store.clear() }
        XCTAssertNil(try store.load())
        let firstRequest = try MobileJSON.decode(PairingRequest.self, from: #"{"base_url":"https://first.example.ts.net","pairing_token":"one","relay_url":"https://relay.example.com","desktop_key":"first-key","relay_session":"first-session"}"#)
        let first = PairingConfiguration(request: firstRequest, token: "first-device-session")
        try store.save(first)
        XCTAssertEqual(try store.load(), first)
        let nextRequest = try MobileJSON.decode(PairingRequest.self, from: #"{"base_url":"","pairing_token":"two","relay_url":"https://relay.example.com","desktop_key":"next-key","relay_session":"next-session"}"#)
        let next = PairingConfiguration(request: nextRequest, token: "next-device-session")
        try store.save(next)
        XCTAssertEqual(try store.load(), next)
        try store.clear()
        XCTAssertNil(try store.load())
        XCTAssertNoThrow(try store.clear())
    }
}
