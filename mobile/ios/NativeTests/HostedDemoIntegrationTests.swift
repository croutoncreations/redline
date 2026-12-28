import XCTest
import RedlineMobileKit
@testable import Redline

final class HostedDemoIntegrationTests: XCTestCase {
    // The public review broker has a single slot. Never require two concurrent leases.
    func testConfiguredReviewBrokerRoundTrip() async throws {
        guard let raw = Bundle.main.object(forInfoDictionaryKey: "RedlineDemoSessionURL") as? String,
              raw == "https://redline-demo.croutonhq.com/v1/mobile/demo/session",
              let endpoint = URL(string: raw) else { throw XCTSkip("Requires a configured review build") }
        let lease = try await HostedDemoBootstrap().createSession(endpoint: endpoint)
        do {
            let pairing = try CoreService.pair(lease.pairingURL, requireRelayOnly: true)
            let service = CoreService(configuration: pairing)
            do {
                let view = try await service.usage()
                XCTAssertEqual(view.relayed, true)
                let account = try XCTUnwrap(view.providers.first { $0.id == "codex-main" })
                let queue = try await service.queue(account: account.id)
                XCTAssertEqual(queue.providerAccountId, account.id)
                let runs = try await service.runs()
                XCTAssertFalse(runs.runs.isEmpty)
                let tasks = try await service.tasks()
                let task = try XCTUnwrap(tasks.tasks.first { $0.enabled })
                try await service.setTaskEnabled(task: task.id, enabled: false)
                let changed = try await service.tasks()
                XCTAssertEqual(changed.tasks.first { $0.id == task.id }?.enabled, false)
            } catch {
                await service.close()
                throw error
            }
            await service.close()
        } catch {
            await lease.release()
            throw error
        }
        await lease.release()
    }

    func testHTTPSBrokerPairsThroughActualNoiseRelayAndIsolatesSessions() async throws {
        guard let raw = Bundle.main.object(forInfoDictionaryKey: "RedlineDemoSessionURL") as? String,
              raw.contains("redline.localhost"), let endpoint = URL(string: raw) else {
            throw XCTSkip("Run scripts/test-ios-hosted-demo.sh for the real Worker/HTTPS broker test")
        }
        let firstLease = try await HostedDemoBootstrap().createSession(endpoint: endpoint)
        let secondLease = try await HostedDemoBootstrap().createSession(endpoint: endpoint)
        let firstPairing = try CoreService.pair(firstLease.pairingURL, requireRelayOnly: true)
        let secondPairing = try CoreService.pair(secondLease.pairingURL, requireRelayOnly: true)
        XCTAssertEqual(firstPairing.baseUrl, "")
        XCTAssertNotEqual(firstPairing.token, secondPairing.token)
        let first = CoreService(configuration: firstPairing), second = CoreService(configuration: secondPairing)
        let view = try await first.usage()
        XCTAssertEqual(view.relayed, true)
        let account = try XCTUnwrap(view.providers.first { $0.id == "codex-main" })
        try await first.control(account: account.id, action: "pause")
        let paused = try await first.usage(), unaffected = try await second.usage()
        XCTAssertEqual(paused.providers.first { $0.id == account.id }?.paused, true)
        XCTAssertNotEqual(unaffected.providers.first { $0.id == account.id }?.paused, true)
        let queue = try await second.queue(account: account.id)
        XCTAssertEqual(queue.providerAccountId, account.id)
        let runs = try await second.runs()
        XCTAssertFalse(runs.runs.isEmpty)
        let tasks = try await first.tasks()
        let task = try XCTUnwrap(tasks.tasks.first { $0.enabled })
        try await first.setTaskEnabled(task: task.id, enabled: false)
        let changedTasks = try await first.tasks(), untouchedTasks = try await second.tasks()
        XCTAssertEqual(changedTasks.tasks.first { $0.id == task.id }?.enabled, false)
        XCTAssertEqual(untouchedTasks.tasks.first { $0.id == task.id }?.enabled, true)
        let run = try XCTUnwrap(runs.runs.first)
        _ = try await second.runEvents(run: run.id)
        try await second.markRunsRead(run: run.id)
        let read = try await second.runs()
        XCTAssertEqual(read.runs.first { $0.id == run.id }?.unread, false)
        await first.close(); await second.close()
        await firstLease.release(); await secondLease.release()
        do { _ = try await first.usage(); XCTFail("Released demo must not remain reachable") } catch { }
    }
}
