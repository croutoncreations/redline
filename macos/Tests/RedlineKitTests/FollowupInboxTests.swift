import Foundation
import Testing
@testable import RedlineKit

private final class FollowupStubURLProtocol: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) static var handler: ((URLRequest) throws -> (HTTPURLResponse, Data))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        do {
            let (response, data) = try Self.handler!(request)
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }
    override func stopLoading() {}
}

private func summary(unread: Int, unreadHigh: Int = 0) -> FollowupSummary {
    FollowupSummary(open: unread, unread: unread, unreadHigh: unreadHigh, snoozed: 0, bySeverity: [:])
}

private let summaryJSON = #"{"open":4,"unread":3,"unread_high":1,"snoozed":1,"by_severity":{"critical":0,"high":1,"medium":2,"low":1}}"#

@Test func followupSummaryDecodesServiceShape() throws {
    let decoded = try JSONDecoder().decode(FollowupSummary.self, from: Data(summaryJSON.utf8))
    #expect(decoded.open == 4)
    #expect(decoded.unread == 3)
    #expect(decoded.unreadHigh == 1)
    #expect(decoded.snoozed == 1)
    #expect(decoded.bySeverity["high"] == 1)
    #expect(decoded.bySeverity["medium"] == 2)
}

@Test func followupSummaryToleratesMissingSeverityMap() throws {
    let decoded = try JSONDecoder().decode(
        FollowupSummary.self,
        from: Data(#"{"open":0,"unread":0,"unread_high":0,"snoozed":0}"#.utf8)
    )
    #expect(decoded.unread == 0)
    #expect(decoded.bySeverity.isEmpty)
}

@Test func apiClientFetchesFollowupSummaryAndMarksAllRead() async throws {
    let configuration = URLSessionConfiguration.ephemeral
    configuration.protocolClasses = [FollowupStubURLProtocol.self]
    let client = RedlineAPIClient(
        baseURL: URL(string: "http://127.0.0.1:7436")!,
        token: "local-token",
        session: URLSession(configuration: configuration)
    )
    nonisolated(unsafe) var captured: [(method: String, url: String, body: Data?)] = []
    FollowupStubURLProtocol.handler = { request in
        let body = request.httpBody ?? request.httpBodyStream.map { stream -> Data in
            stream.open()
            defer { stream.close() }
            var data = Data()
            var buffer = [UInt8](repeating: 0, count: 1024)
            while stream.hasBytesAvailable {
                let count = stream.read(&buffer, maxLength: buffer.count)
                if count <= 0 { break }
                data.append(buffer, count: count)
            }
            return data
        }
        captured.append((request.httpMethod ?? "", request.url!.absoluteString, body))
        let answer = request.httpMethod == "POST"
            ? #"{"open":4,"unread":0,"unread_high":0,"snoozed":1,"by_severity":{"high":1}}"#
            : summaryJSON
        return (HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!, Data(answer.utf8))
    }
    defer { FollowupStubURLProtocol.handler = nil }

    let fetched = try await client.followupSummary()
    #expect(fetched.unread == 3)
    let afterRead = try await client.markAllFollowupsRead()
    #expect(afterRead.unread == 0)

    #expect(captured.map(\.method) == ["GET", "POST"])
    #expect(captured.map(\.url) == [
        "http://127.0.0.1:7436/v1/followups/summary",
        "http://127.0.0.1:7436/v1/followups/read",
    ])
    let sent = try #require(captured[1].body)
    let json = try JSONSerialization.jsonObject(with: sent) as? [String: Any]
    #expect(json?["all"] as? Bool == true)
}

@Test func inboxRowShowsUnreadCountOnlyWhenThereIsSomethingUnread() {
    #expect(FollowupInbox.rowTitle(summary(unread: 3)) == "Inbox (3)")
    #expect(FollowupInbox.rowTitle(summary(unread: 1)) == "Inbox (1)")
    #expect(FollowupInbox.rowTitle(summary(unread: 0)) == "Inbox")
}

@Test func inboxRowDetailNamesUnreadHighItems() {
    #expect(FollowupInbox.rowDetail(summary(unread: 3, unreadHigh: 1)) == "1 high · Open")
    #expect(FollowupInbox.rowDetail(summary(unread: 3)) == "Open")
    #expect(FollowupInbox.rowDetail(summary(unread: 0)) == "Open")
}

@Test func markAllReadIsOfferedOnlyWhileSomethingIsUnread() {
    #expect(FollowupInbox.offersMarkAllRead(summary(unread: 2)))
    #expect(!FollowupInbox.offersMarkAllRead(summary(unread: 0)))
    #expect(!FollowupInbox.offersMarkAllRead(nil))
}

@Test func gaugeDotShowsOnlyForUnreadHighOrCriticalItems() {
    #expect(FollowupInbox.showsGaugeDot(summary(unread: 2, unreadHigh: 1)))
    #expect(!FollowupInbox.showsGaugeDot(summary(unread: 5, unreadHigh: 0)))
    #expect(!FollowupInbox.showsGaugeDot(nil))
}

@Test func inboxRowIsHiddenWhenNothingIsOpen() {
    #expect(FollowupInbox.showsRow(FollowupSummary(open: 2, unread: 0, unreadHigh: 0, snoozed: 0, bySeverity: [:])))
    #expect(!FollowupInbox.showsRow(FollowupSummary(open: 0, unread: 0, unreadHigh: 0, snoozed: 3, bySeverity: [:])))
    #expect(!FollowupInbox.showsRow(nil))
}
