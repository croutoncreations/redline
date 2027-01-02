import XCTest
@testable import RedlineMobileKit

private actor ResetsSource: ResetsService {
    var raw: String?
    var fetchError: (any Error)?
    var actionError: (any Error)?
    private(set) var reads = 0
    init(_ raw: String?) { self.raw = raw }
    func set(raw: String?) { self.raw = raw }
    func fail(fetch: (any Error)? = nil, action: (any Error)? = nil) { fetchError = fetch; actionError = action }
    func resets() throws -> ResetsView? {
        reads += 1
        if let fetchError { throw fetchError }
        return try raw.map { try MobileJSON.decode(ResetsView.self, from: $0) }
    }
    func announcementFiresale(key: String, start: Bool) throws { if let actionError { throw actionError } }
}
private struct Refused: LocalizedError { var errorDescription: String? { "refused" } }

@MainActor
final class ResetsTests: XCTestCase {
    private func page(notice: String = "a:1", url: String = "https://x.com/a/status/1") -> String {
        #"{"generated_at":"2026-07-20T12:00:00Z","monitoring":true,"announced":{"pending":[{"key":"k","provider":"codex","product":"Codex","status":"promised","quote_original":false,"author":"a","url":"\#(url)","feeds":["codex-reset","unknown"],"source_urls":["https://evil.example"],"expected_by":"2026-07-22T12:00:00.5Z","first_seen_at":"2026-07-20T11:00:00Z","effect":{"affects_schedule":false},"can_start_firesale":true}],"recent":[]},"banked":{"available":[],"recent":[]},"notices":[{"id":"\#(notice)","section":"announced","text":"Codex reset expected by","at":"2099-07-22T12:00:00Z"}]}"#
    }

    func testAlertsOpenTheirReset() {
        func target(_ event: String, _ data: [String: String] = [:]) -> String? {
            NotificationDelivery(id: 1, title: "", message: "", eventType: event, data: data, createdAt: nil).resetsTarget
        }
        XCTAssertEqual(target("reset.announced", ["key": "announcement:1"]), "announcement:1")
        XCTAssertEqual(target("reset.expiring"), "banked")
        XCTAssertEqual(target("firesale.started", ["announcement_key": "announcement:1"]), "announcement:1")
        XCTAssertNil(target("firesale.started", ["trigger": "manual"]))
        XCTAssertNil(target("run.failed"))
    }

    func testDismissalSurvivesRelaunchUntilTheDeadlineMoves() async throws {
        let defaults = try XCTUnwrap(UserDefaults(suiteName: UUID().uuidString))
        let source = ResetsSource(page())
        let model = ResetsModel(service: source, defaults: defaults)
        await model.refresh()
        XCTAssertNotNil(model.bannerText())
        model.dismissNotices()
        XCTAssertNil(model.bannerText())
        let relaunched = ResetsModel(service: source, defaults: defaults)
        await relaunched.refresh()
        XCTAssertNil(relaunched.bannerText())
        relaunched.forgetDismissals()
        XCTAssertNotNil(relaunched.bannerText())
        XCTAssertNil(defaults.stringArray(forKey: "dismissedResets"))
        relaunched.dismissNotices()
        await source.set(raw: page(notice: "a:2"))
        await relaunched.refresh()
        XCTAssertNotNil(relaunched.bannerText())
    }

    func testOnlyPostsAndKnownTrackersAreLinked() async {
        for (url, allowed) in [("https://x.com/a/status/1", true), ("http://x.com/a/status/1", false), ("https://x.com.evil.example/a/status/1", false),
                               ("https://user@x.com/a/status/1", false), ("javascript:alert(1)", false), ("https://x.com/intent/post", false)] {
            let model = ResetsModel(service: ResetsSource(page(url: url)))
            await model.refresh()
            XCTAssertEqual(model.view?.announced.pending.first?.post != nil, allowed, url)
            XCTAssertEqual(model.view?.announced.pending.first?.trackers, [.codexReset])
        }
    }

    func testFailuresKeepThePageAndOlderDesktopsAreNamed() async throws {
        let source = ResetsSource(page())
        let model = ResetsModel(service: source)
        await model.refresh()
        let reset = try XCTUnwrap(model.view?.announced.pending.first)
        await source.fail(action: Refused())
        await model.firesale(reset, .start)
        XCTAssertEqual(model.error, "refused")
        XCTAssertFalse(model.working)
        await source.fail(fetch: Refused())
        await model.refresh()
        XCTAssertNotNil(model.view)
        await source.fail()
        await source.set(raw: nil)
        await model.refresh()
        XCTAssertTrue(model.notSupported)
        XCTAssertNil(model.error)
    }

    func testFrequentUsageReadingsDoNotRereadResets() async throws {
        let source = ResetsSource(page())
        let model = ResetsModel(service: source)
        func usage(_ due: String) throws -> UsageView {
            try MobileJSON.decode(UsageView.self, from: #"{"providers":[{"id":"c","provider":"codex","label":"Codex","pending_reset":{"kind":"PROMISED","expected_by":"\#(due)"}}]}"#)
        }
        for _ in 0..<3 { await model.refresh(for: try usage("2026-07-22T12:00:00Z")) }
        var reads = await source.reads
        XCTAssertEqual(reads, 1)
        await model.refresh(for: try usage("2026-07-23T12:00:00Z"))
        reads = await source.reads
        XCTAssertEqual(reads, 2)
        // A failed read must not count as having seen the change.
        await source.fail(fetch: Refused())
        await model.refresh(for: try usage("2026-07-24T12:00:00Z"))
        await source.fail()
        await model.refresh(for: try usage("2026-07-24T12:00:00Z"))
        reads = await source.reads
        XCTAssertEqual(reads, 4)
        await model.refresh(for: try usage("2026-07-23T12:00:00Z"))
        await model.refresh(for: try usage("2026-07-23T12:00:00Z"), now: Date().addingTimeInterval(301))
        reads = await source.reads
        XCTAssertEqual(reads, 6)
    }

    func testPageAdmitsWhatItDoesNotKnow() async throws {
        let failed = #"{"monitoring":true,"check_failed":true,"announced":{"pending":[],"recent":[]},"banked":{"available":[],"recent":[],"limited":true},"notices":[]}"#
        let view = try MobileJSON.decode(ResetsView.self, from: failed)
        XCTAssertEqual(view.emptyPending.title, "Could not check for announcements")
        XCTAssertEqual(view.banked.limited, true)
        let pending = try MobileJSON.decode(ResetsView.self, from: page())
        XCTAssertTrue(pending.outdated(now: try XCTUnwrap(DisplayTime.date("2026-07-22T11:00:00Z"))).isEmpty)
        // A passed deadline is reread once, however often the clock ticks.
        let source = ResetsSource(page())
        let model = ResetsModel(service: source)
        await model.refresh()
        let late = try XCTUnwrap(DisplayTime.date("2026-07-22T12:00:01Z"))
        await source.fail(fetch: Refused())
        await model.refreshIfOutdated(now: late)
        await source.fail()
        for _ in 0..<3 { await model.refreshIfOutdated(now: late) }
        let reads = await source.reads
        XCTAssertEqual(reads, 3)
    }

    func testDemoFiresaleStartsAndStops() async throws {
        let model = ResetsModel(service: DemoService())
        await model.refresh()
        let reset = try XCTUnwrap(model.view?.announced.pending.first)
        XCTAssertEqual(reset.firesaleOperation, .start)
        await model.firesale(reset, .start)
        XCTAssertEqual(model.view?.announced.pending.first?.firesaleOperation, .stop)
        XCTAssertEqual(model.view?.banked.held, 3)
    }
}
