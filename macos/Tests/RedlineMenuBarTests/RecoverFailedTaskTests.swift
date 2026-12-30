import Foundation
import RedlineKit
import Testing
@testable import RedlineMenuBar

private final class RecoverStub: URLProtocol, @unchecked Sendable {
    /// Answers for one test: retry's status (nil drops the connection) and
    /// whether the service advertises the combined request.
    nonisolated(unsafe) static var retryStatus: Int?
    nonisolated(unsafe) static var combined = true
    nonisolated(unsafe) static var requests: [String] = []

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        let path = request.url!.path
        Self.requests.append("\(path) \(Self.body(of: request))".trimmingCharacters(in: .whitespaces))
        var status = 200
        let body: String
        switch path {
        case "/v1/health":
            body = Self.combined ? #"{"status":"ok","resume_retry":"v1"}"# : #"{"status":"ok"}"#
        case "/v1/dashboard":
            body = #"{"health":{"status":"healthy","window":"24h","active_runs":0,"dispatch_errors":0},"scheduler":{"enabled":true,"running":false}}"#
        case "/v1/providers/work/resume":
            body = #"{"provider_account_id":"work","paused":false}"#
        default:
            guard let retryStatus = Self.retryStatus else {
                client?.urlProtocol(self, didFailWithError: URLError(.networkConnectionLost))
                return
            }
            status = retryStatus
            body = #"{"id":"job","name":"Job","priority":50,"state":"queued","provider_account_id":"work","dispatch_tier":"behind"}"#
        }
        let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    /// URLSession hands a protocol the body as a stream.
    private static func body(of request: URLRequest) -> String {
        guard let stream = request.httpBodyStream else { return "" }
        stream.open()
        defer { stream.close() }
        var buffer = [UInt8](repeating: 0, count: 1024)
        let count = stream.read(&buffer, maxLength: buffer.count)
        return String(decoding: buffer.prefix(max(count, 0)), as: UTF8.self)
    }
}

@MainActor @Suite(.serialized) struct RecoverFailedTaskTests {
    private let combinedRetry = #"/v1/tasks/job/retry {"resume_account":"work"}"#

    private func recover(resuming account: String?, retryStatus: Int?, combined: Bool = true) async -> PopoverViewModel {
        RecoverStub.retryStatus = retryStatus
        RecoverStub.combined = combined
        RecoverStub.requests = []
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [RecoverStub.self]
        let model = PopoverViewModel(
            client: RedlineAPIClient(baseURL: URL(string: "http://127.0.0.1:7436")!, session: URLSession(configuration: configuration)),
            defaults: UserDefaults(suiteName: "redline-recover-test-\(UUID().uuidString)")!
        )
        await model.recoverFailedTask("job", resuming: account)
        return model
    }

    @Test func resumesAndRetriesInOneRequest() async {
        let model = await recover(resuming: "work", retryStatus: 200)
        #expect(RecoverStub.requests == ["/v1/health", combinedRetry, "/v1/dashboard"])
        #expect(model.actionError == nil)
    }

    @Test func retriesAloneWhenNothingIsPaused() async {
        _ = await recover(resuming: nil, retryStatus: 200)
        #expect(RecoverStub.requests == ["/v1/tasks/job/retry {}", "/v1/dashboard"])
    }

    @Test func refusedRetryReloadsAndSaysNothingChanged() async {
        let model = await recover(resuming: "work", retryStatus: 409)
        #expect(RecoverStub.requests == ["/v1/health", combinedRetry, "/v1/dashboard"])
        #expect(model.actionError?.hasPrefix("Nothing was changed.") == true)
        #expect(model.snapshot != nil)
    }

    @Test(arguments: [nil, 500]) func unconfirmedRetryDoesNotClaimNothingChanged(status: Int?) async {
        let model = await recover(resuming: "work", retryStatus: status)
        #expect(model.actionError?.contains("may have resumed for all jobs on work") == true)
    }

    @Test func olderServiceGetsSeparateRequests() async {
        let model = await recover(resuming: "work", retryStatus: 200, combined: false)
        #expect(RecoverStub.requests == [
            "/v1/health", "/v1/providers/work/resume {}", "/v1/tasks/job/retry {}", "/v1/dashboard",
        ])
        #expect(model.actionError == nil)
    }

    @Test func olderServiceReportsTheResumeWhenRetryFails() async {
        let model = await recover(resuming: "work", retryStatus: 409, combined: false)
        #expect(model.actionError?.hasPrefix("Scheduling resumed for all jobs on work") == true)
    }
}
