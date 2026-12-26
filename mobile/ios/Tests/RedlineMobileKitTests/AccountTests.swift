import XCTest
@testable import RedlineMobileKit

final class AccountTests: XCTestCase {
    func testCardIDProposalIsBoundedAndRejectsUnsafeIdentifiers() {
        XCTAssertEqual(AccountForm.suggestedID(card: "CLAUDE@ab12cd34"), "claude-ab12cd34")
        XCTAssertTrue(AccountForm.validID("claude-ab12cd34"))
        for id in ["", "../outside", "-leading", "has space", "https://host", String(repeating: "a", count: 64)] { XCTAssertFalse(AccountForm.validID(id)) }
    }
    func testAccountChangesApplyLiveAndStayIsolatedFromOtherDemos() async throws {
        let first = DemoService(), second = DemoService()
        let renamed = try await first.changeAccount(.rename(id: "studio", label: "My studio"))
        XCTAssertEqual(renamed.accounts.first { $0.id == "studio" }?.label, "My studio")
        XCTAssertFalse(renamed.restartRequired)
        let other = try await second.accounts(), usage = try await first.usage()
        XCTAssertEqual(other.accounts.first { $0.id == "studio" }?.label, "Studio")
        XCTAssertEqual(usage.providers.first { $0.id == "studio" }?.label, "My studio")
        let disabled = try await first.changeAccount(.setDisabled(id: "studio", disabled: true))
        XCTAssertEqual(disabled.accounts.first { $0.id == "studio" }?.disabled, true)
        let withoutStudio = try await first.usage()
        XCTAssertFalse(withoutStudio.providers.contains { $0.id == "studio" })
        _ = try await first.changeAccount(.setDisabled(id: "studio", disabled: false))
        let restored = try await first.usage()
        XCTAssertEqual(restored.providers.first { $0.id == "studio" }?.label, "My studio")
        do { _ = try await first.changeAccount(.remove(id: "studio")); XCTFail("Account used by profiles was removed") } catch {}
        do { _ = try await first.changeAccount(.rename(id: "nightly", label: "Wrong")); XCTFail("Config-file account edited") } catch {}
    }
    func testLinkingCustomIDPreventsDuplicateCardAndCanBeUndone() async throws {
        let demo = DemoService()
        let found = try await demo.discoverAccounts(provider: .claude)
        XCTAssertEqual(found.cards.first?.isLinked, true)
        _ = try await demo.changeAccount(.add(id: "my-example", provider: .claude, label: "Example", card: "claude@new-example"))
        let usage = try await demo.usage()
        XCTAssertEqual(usage.providers.first { $0.id == "my-example" }?.label, "Example")
        let linked = try await demo.discoverAccounts(provider: .claude)
        XCTAssertEqual(linked.cards.last?.linkedAccount, "my-example")
        do { _ = try await demo.changeAccount(.add(id: "second-id", provider: .claude, label: "Duplicate", card: "claude@new-example")); XCTFail("Duplicate card linked") } catch {}
        let removed = try await demo.changeAccount(.remove(id: "my-example"))
        XCTAssertFalse(removed.accounts.contains { $0.id == "my-example" })
        XCTAssertFalse(removed.restartRequired)
        let updated = try await demo.usage()
        XCTAssertFalse(updated.providers.contains { $0.id == "my-example" })
    }
}
