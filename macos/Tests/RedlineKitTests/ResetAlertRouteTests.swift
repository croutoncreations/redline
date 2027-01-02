import Foundation
import Testing
@testable import RedlineKit

@Test(arguments: [
    ("reset.announced", ["key": "announcement:1/2"], "#Resets/announcement%3A1%2F2"),
    ("reset.announced", [:], "#Resets/"),
    ("reset.expiring", [:], "#Resets/banked"),
    ("firesale.started", ["announcement_key": "announcement:1"], "#Resets/announcement%3A1"),
    ("firesale.started", ["trigger": "manual"], nil),
    ("run.failed", [:], nil),
] as [(String, [String: String], String?)])
func alertOpensTheResetItIsAbout(type: String, data: [String: String], route: String?) throws {
    let json = try JSONSerialization.data(withJSONObject: ["id": 1, "event_type": type, "payload": ["data": data]] as [String: Any])
    #expect(try JSONDecoder().decode(NotificationDelivery.self, from: json).dashboardRoute == route)
}
