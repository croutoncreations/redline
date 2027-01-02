import XCTest
import RedlineMobileKit
@testable import Redline

final class DesktopIntegrationTests: XCTestCase {
    func testRealPairedAccountChangesAreAppliedInDisposableAccountsFile() async throws {
        let data: Data
        do { (data, _) = try await URLSession.shared.data(from: URL(string: "http://127.0.0.1:17446/fixture/pairing")!) }
        catch { throw XCTSkip("Run the synthetic desktop fixture") }
        struct Code: Decodable { let pairing_url: String }
        let core = CoreService(configuration: try CoreService.pair(JSONDecoder().decode(Code.self, from: data).pairing_url))
        let id = "ios-managed-fixture"
        let added = try await core.changeAccount(.add(id: id, provider: .codex, label: "iOS fixture", card: "codex@e5f6a7b8"))
        XCTAssertFalse(added.restartRequired)
        XCTAssertEqual(added.accounts.first { $0.id == id }?.editable, true)
        XCTAssertEqual(added.accounts.first { $0.id == id }?.running, true)
        let renamed = try await core.changeAccount(.rename(id: id, label: "Updated iOS fixture"))
        XCTAssertEqual(renamed.accounts.first { $0.id == id }?.label, "Updated iOS fixture")
        let disabled = try await core.changeAccount(.setDisabled(id: id, disabled: true))
        XCTAssertEqual(disabled.accounts.first { $0.id == id }?.disabled, true)
        XCTAssertEqual(disabled.accounts.first { $0.id == id }?.running, false)
        let enabled = try await core.changeAccount(.setDisabled(id: id, disabled: false))
        XCTAssertEqual(enabled.accounts.first { $0.id == id }?.running, true)
        let removed = try await core.changeAccount(.remove(id: id))
        XCTAssertFalse(removed.accounts.contains { $0.id == id })
        await core.close()
    }
    func testRealCorePairsWithSyntheticDesktopAndFetchesUsageQueueAndRuns() async throws {
        let url = URL(string: "http://127.0.0.1:17446/fixture/pairing")!
        let data: Data
        do { (data, _) = try await URLSession.shared.data(from: url) }
        catch { throw XCTSkip("Start go run ./tests/ios/fixture to exercise the real desktop API") }
        struct Response: Decodable { let pairing_url: String }
        let raw = try JSONDecoder().decode(Response.self, from: data).pairing_url
        let configuration = try CoreService.pair(raw)
        XCTAssertFalse(configuration.token.isEmpty)
        let core = CoreService(configuration: configuration)
        let resets = try await core.resets()
        XCTAssertNotNil(resets, "The phone must be allowed to read the desktop's resets")
        // This disposable desktop has no push transport. Registering a token
        // must not be reported to the phone as proof of alert delivery.
        let delivery = try await core.registerPush(token: "synthetic-device-token", sandbox: true)
        XCTAssertTrue(["notifications_disabled", "push_unavailable"].contains(delivery))
        try await core.unregisterPush()
        let usage = try await core.usage()
        XCTAssertFalse(usage.providers.isEmpty)
        let account = try XCTUnwrap(usage.providers.first { $0.id == "codex-main" })
        let queue = try await core.queue(account: account.id)
        XCTAssertEqual(queue.providerAccountId, account.id)
        let runs = try await core.runs()
        XCTAssertFalse(runs.runs.isEmpty)
        let tasks = try await core.tasks()
        let task = try XCTUnwrap(tasks.tasks.first)
        try await core.setTaskEnabled(task: task.id, enabled: false)
        let disabled = try await core.tasks()
        XCTAssertEqual(disabled.tasks.first { $0.id == task.id }?.enabled, false)
        try await core.setTaskEnabled(task: task.id, enabled: true)
        let enabled = try await core.tasks()
        XCTAssertEqual(enabled.tasks.first { $0.id == task.id }?.enabled, true)
        let run = try XCTUnwrap(runs.runs.first)
        _ = try await core.runEvents(run: run.id)
        try await core.markRunsRead(run: run.id)
        let read = try await core.runs()
        XCTAssertEqual(read.runs.first { $0.id == run.id }?.unread, false)
        try await core.markRunsRead(run: nil)
        let allRead = try await core.runs()
        XCTAssertTrue(allRead.runs.allSatisfy { $0.unread == false })
        let firesales = try await core.firesales()
        XCTAssertFalse(try XCTUnwrap(firesales).eligible.isEmpty)
        await core.close()
        // The real server must reject reuse, including through the native bridge.
        XCTAssertThrowsError(try CoreService.pair(raw))
    }
}
