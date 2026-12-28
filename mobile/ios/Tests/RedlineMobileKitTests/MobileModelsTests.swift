import Foundation
import XCTest
@testable import RedlineMobileKit

final class MobileModelsTests: XCTestCase {
    func testDemosOnlyOfferManageableSources() async throws {
        XCTAssertEqual(AccountProvider.allCases.map(\.rawValue), ["codex"])
        for scenario in [DemoService.Scenario.overview, .attention, .fleet] {
            let view = try await DemoService(scenario: scenario).usage()
            XCTAssertFalse(view.providers.contains { ["claude", "anthropic-api-credits", "duet"].contains($0.provider) })
            XCTAssertTrue(view.providers.contains { $0.provider == "codex" && $0.resetCredits?.available == 3 })
        }
    }

    func testProductionShapedDemoCoversWindowsCreditsAndUsageOnly() async throws {
        let view = try await DemoService().usage()
        XCTAssertEqual(view.providers.count, 6)
        let studio = try XCTUnwrap(view.providers.first { $0.id == "studio" })
        XCTAssertEqual(studio.session?.remainingPercent, 54)
        XCTAssertEqual(studio.resetCredits?.expiries?.count, 3)
        let build = try XCTUnwrap(view.providers.first { $0.id == "build" })
        XCTAssertEqual(build.longWindowName, "Monthly allowance")
        XCTAssertEqual(build.shortWindowName, "Mo")
        XCTAssertNil(view.providers.first { $0.id == "research" }?.session)
        XCTAssertEqual(view.providers.first { $0.id == "api" }?.credits?.headline, "$142.50 left")
        XCTAssertEqual(view.cursor?.groups?.count, 3)
        XCTAssertEqual(view.cursor.map(cursorTiles)?.map(\.title), ["Grok models", "Grok Bot"], "On-demand spend has no limit and no tile")
    }

    func testMissingOptionalFieldsAreNotInvented() throws {
        let view = try MobileJSON.decode(UsageView.self, from: #"{"providers":[{"id":"team","provider":"codex","label":"Team","weekly_not_reported":true}],"new_field":"ignored"}"#)
        XCTAssertNil(view.providers[0].weekly)
        XCTAssertNil(view.providers[0].session)
        XCTAssertEqual(view.providers[0].weeklyNotReported, true)
        XCTAssertEqual(tileStatus(view.providers[0]).label, "No usage yet")
        XCTAssertFalse(view.providers[0].needsAttention)
    }

    func testPaceMatchesAndroidThresholdsAndUnknownRules() {
        XCTAssertEqual(PaceGap.calculate(remaining: 60, elapsed: 50), .onPace)
        XCTAssertEqual(PaceGap.calculate(remaining: 65, elapsed: 50), .spare(15))
        XCTAssertEqual(PaceGap.calculate(remaining: 44, elapsed: 50), .behind(6))
        XCTAssertEqual(PaceGap.calculate(remaining: 45, elapsed: 50), .onPace)
        XCTAssertEqual(PaceGap.calculate(remaining: 46, elapsed: 50), .onPace)
        XCTAssertEqual(PaceGap.calculate(remaining: 5, elapsed: 100), .onPace)
        XCTAssertEqual(PaceGap.calculate(remaining: 30, elapsed: 0), .unknown)
        XCTAssertEqual(PaceGap.calculate(remaining: 30, elapsed: nil), .unknown)
        XCTAssertEqual(PaceGap.calculate(remaining: 30, elapsed: 50, known: false), .unknown)
    }

    func testPairingPersistsRoutesAtomicallyAndDiscardsLegacyEntitlement() throws {
        let request = try MobileJSON.decode(PairingRequest.self, from: #"{"base_url":"","pairing_token":"one-time","relay_url":"https://relay.example.com","desktop_key":"pinned","relay_session":"session","entitlement_token":"never-retain"}"#)
        XCTAssertTrue(request.hasRelay)
        let pairing = PairingConfiguration(request: request, token: "scoped-session")
        let data = try JSONEncoder().encode(pairing)
        XCTAssertEqual(try JSONDecoder().decode(PairingConfiguration.self, from: data), pairing)
        XCTAssertFalse(String(decoding: data, as: UTF8.self).contains("never-retain"))
        XCTAssertEqual(pairing.baseUrl, "")
        XCTAssertEqual(pairing.displayHost, "Paired Mac via relay")
    }

    func testDemoMutationsStayWithinTheirSession() async throws {
        let first = DemoService(), second = DemoService()
        await first.control(account: "studio", action: "pause")
        let paused = try await first.usage(), untouched = try await second.usage()
        XCTAssertEqual(paused.providers[0].paused, true)
        XCTAssertEqual(untouched.providers[0].paused, false)
        let held = try await first.queue(account: "studio")
        XCTAssertFalse(held.dispatchAvailable)
        let result = try await second.dispatch(task: "docs")
        XCTAssertTrue(result.started)
        let runs = try await second.runs()
        XCTAssertEqual(runs.runs.count, 3)
        let otherRuns = try await first.runs()
        XCTAssertEqual(otherRuns.runs.count, 2)
    }

    func testHeldAndRefusedDispatchAreNotReportedAsStarted() throws {
        let held = try MobileJSON.decode(DispatchResult.self, from: #"{"started":false,"refused":false,"reason":"Reserve protected"}"#)
        let refused = try MobileJSON.decode(DispatchResult.self, from: #"{"started":false,"refused":true,"reason":"Disabled"}"#)
        XCTAssertEqual(held.title, "Held by scheduler")
        XCTAssertEqual(refused.title, "Run refused")
    }

    func testCountdownUsesAbsoluteTimeAfterSuspensionAndDoesNotPredictRefill() throws {
        let window = try MobileJSON.decode(AllowanceWindow.self, from: #"{"remaining_percent":80,"resets_at":"2026-12-03T12:00:00Z","resets_in_seconds":7200}"#)
        let after = try XCTUnwrap(DisplayTime.date("2026-12-03T12:01:00Z"))
        XCTAssertEqual(DisplayTime.remaining(window, now: after), "Awaiting reset update")
        let unopened = try MobileJSON.decode(AllowanceWindow.self, from: #"{"remaining_percent":100,"not_started":true}"#)
        XCTAssertEqual(DisplayTime.remaining(unopened), "Starts on first use")
    }

    func testHostedDemoRefusalsPointToVisibleOfflineAction() {
        XCTAssertNoThrow(try HostedDemoBootstrap.validateStatus(201))
        for status in [302, 429, 503] {
            XCTAssertThrowsError(try HostedDemoBootstrap.validateStatus(status)) { error in
                XCTAssertTrue(error.localizedDescription.contains("Explore demo"))
                XCTAssertEqual(error.localizedDescription.contains("network"), status == 429)
            }
        }
    }

    func testHostedDemoRejectsInsecureBootstrapBeforeSendingAnything() async {
        do {
            _ = try await HostedDemoBootstrap().pairingURL(endpoint: URL(string: "http://example.com/session")!)
            XCTFail("HTTP bootstrap must be rejected")
        } catch HostedDemoBootstrap.BootstrapError.insecureEndpoint { }
        catch { XCTFail("Unexpected error: \(error)") }
    }
}
