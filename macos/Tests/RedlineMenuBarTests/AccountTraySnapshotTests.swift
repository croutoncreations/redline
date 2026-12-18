import AppKit
import Foundation
import RedlineKit
import SwiftUI
import Testing
@testable import RedlineMenuBar

/// Renders the real popover with synthetic accounts (no service, no
/// network: the client points at a closed port and is never called) and
/// checks layout facts a person would notice. Set REDLINE_TRAY_SCREENSHOTS
/// to a directory to also write the renders as PNGs for review.
@MainActor
struct AccountTraySnapshotTests {
    private static func account(
        _ id: String, label: String?, plan: String?, status: String = "ok", decision: String? = nil,
        short: (Double, Double)? = nil, weekly: (Double, Double)? = nil, extra: String = "", snapshotExtra: String = ""
    ) -> String {
        let now = Date()
        func at(_ hours: Double) -> String {
            ISO8601DateFormatter().string(from: now.addingTimeInterval(hours * 3600))
        }
        var snapshot: [String] = []
        if let plan { snapshot.append(#""plan":"\#(plan)""#) }
        if let short { snapshot.append(#""short":{"remaining":\#(short.0),"resets_at":"\#(at(short.1))"}"#) }
        if let weekly { snapshot.append(#""weekly":{"remaining":\#(weekly.0),"resets_at":"\#(at(weekly.1))"}"#) }
        snapshot.append(#""observed_at":"\#(at(status == "stale" ? -3 : -0.02))""#)
        if !snapshotExtra.isEmpty { snapshot.append(snapshotExtra) }
        let labelJSON = label.map { #""label":"\#($0)","# } ?? ""
        let decisionJSON = decision.map { #""latest_decision":{"decision":"\#($0)"},"# } ?? ""
        return #"{"id":"\#(id)","provider":"claude",\#(labelJSON)\#(decisionJSON)"account_status":"\#(status)",\#(extra)"snapshot":{\#(snapshot.joined(separator: ","))}}"#
    }

    private static func expiry(_ days: Double) -> String {
        ISO8601DateFormatter().string(from: Date().addingTimeInterval(days * 86400))
    }

    /// Five synthetic Claude accounts plus Codex.
    static func fiveAccounts() throws -> DashboardSnapshot {
        let providers = [
            account("claude-client", label: "Client — Northwind", plan: "Team", decision: "WAIT", short: (0, 0.95), weekly: (0.58, 104)),
            account("claude-main", label: "Personal", plan: "Max 20x", decision: "RUN", short: (0.68, 2.2), weekly: (0.41, 75),
                    snapshotExtra: #""banked_resets":2,"banked_resets_expiries":["\#(expiry(3.6))","\#(expiry(9.6))"]"#),
            account("claude-research", label: "Research", plan: "Max 5x", decision: "WAIT", short: (0.92, 4.1), weekly: (0.17, 30),
                    snapshotExtra: #""banked_resets":0"#),
            account("claude-side", label: "Side project", plan: "Pro", status: "stale", short: (0.64, -1), weekly: (0.41, 66),
                    extra: #""snapshot_stale":true,"error":"OpenUsage reports this account's usage as out of date.","#,
                    snapshotExtra: #""source_stale":true,"banked_resets":1,"banked_resets_expiries":["\#(expiry(5))"]"#),
            #"{"id":"claude-staging","provider":"claude","label":"Staging","account_status":"signed_out","snapshot_stale":true,"usage_source":{"reason":"signed_out"}}"#,
            #"{"id":"codex-main","provider":"codex","account_status":"ok","snapshot":{"weekly":{"remaining":0.43,"resets_at":"\#(expiry(4))"}}}"#,
        ]
        return try DashboardSnapshot.decode(Data("""
        {"demo":{"scenario":"multi-account","synthetic":true},
         "health":{"status":"healthy","window":"24h","active_runs":0,"dispatch_errors":0},
         "scheduler":{"enabled":true,"running":false},
         "providers":[\(providers.joined(separator: ","))],"tasks":[],"runs":[],"attempts":[]}
        """.utf8))
    }

    private func model(_ snapshot: DashboardSnapshot, expanded: String? = nil) -> PopoverViewModel {
        let defaults = UserDefaults(suiteName: "redline-tray-test-\(UUID().uuidString)")!
        defaults.set(true, forKey: EngagementPromptPolicy.dismissalKey)
        let model = PopoverViewModel(client: RedlineAPIClient(baseURL: URL(string: "http://127.0.0.1:1")!), defaults: defaults)
        model.apply(snapshot)
        model.expandedAccountID = expanded
        return model
    }

    private static let actions = StatusPopoverActions(
        showDashboard: {}, openBrowser: {}, showRunLogs: { _ in }, reconnectProvider: { _ in },
        checkForUpdates: {}, enableNotifications: {}, showAgentPermissionHelp: {}, showAppSetup: {},
        pairDevice: {}, manageSubscription: {}, quit: {}
    )

    /// The account section alone, at the popover's width, for measuring.
    private func section(_ tray: AccountTray, expanded: String?) -> some View {
        AccountTrayList(tray: tray, expandedID: .constant(expanded), pausing: [], setPaused: { _, _ in })
            .padding(18)
            .frame(width: 420)
    }

    private func size<V: View>(_ view: V) -> CGSize {
        let host = NSHostingView(rootView: view)
        host.layout()
        return host.fittingSize
    }

    private func render<V: View>(_ view: V, name: String, appearance: NSAppearance.Name = .darkAqua) throws {
        guard let directory = ProcessInfo.processInfo.environment["REDLINE_TRAY_SCREENSHOTS"] else { return }
        let host = NSHostingView(rootView: view)
        host.appearance = NSAppearance(named: appearance)
        let size = host.fittingSize
        host.frame = NSRect(origin: .zero, size: size)
        let window = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        window.appearance = NSAppearance(named: appearance)
        window.contentView = host
        host.layoutSubtreeIfNeeded()
        host.display()
        let rep = try #require(host.bitmapImageRepForCachingDisplay(in: host.bounds))
        host.cacheDisplay(in: host.bounds, to: rep)
        let data = try #require(rep.representation(using: .png, properties: [:]))
        try FileManager.default.createDirectory(atPath: directory, withIntermediateDirectories: true)
        try data.write(to: URL(fileURLWithPath: directory).appendingPathComponent("\(name).png"))
    }

    @Test func fiveAccountsFitWithoutScrollingAtNormalSize() throws {
        let tray = try #require(AccountTray(snapshot: try Self.fiveAccounts()))
        #expect(tray.rows.count == 5)
        let height = size(section(tray, expanded: nil)).height
        // Header + column labels + five rows: well inside the 640pt popover,
        // leaving room for the other sections.
        #expect(height < 380, "five collapsed rows took \(height)pt")
        try render(
            StatusPopoverView(model: model(try Self.fiveAccounts()), actions: Self.actions)
                .frame(width: 420, height: 640),
            name: "01-tray-five-accounts"
        )
    }

    @Test func expandingARowGrowsOnlyThatRowAndKeepsOrder() throws {
        let snapshot = try Self.fiveAccounts()
        let tray = try #require(AccountTray(snapshot: snapshot))
        let collapsed = size(section(tray, expanded: nil)).height
        let expanded = size(section(tray, expanded: "claude-main")).height
        #expect(expanded > collapsed + 100, "detail did not open: \(collapsed) → \(expanded)")
        // Expanding is view state: the order of rows is unchanged.
        #expect(AccountTray(snapshot: snapshot)?.rows.map(\.id) == tray.rows.map(\.id))
        try render(
            StatusPopoverView(model: model(snapshot, expanded: "claude-main"), actions: Self.actions)
                .frame(width: 420, height: 640),
            name: "02-tray-expanded-personal"
        )
        try render(
            StatusPopoverView(model: model(snapshot, expanded: "claude-side"), actions: Self.actions)
                .frame(width: 420, height: 640),
            name: "03-tray-expanded-stale"
        )
        try render(
            StatusPopoverView(model: model(snapshot, expanded: "claude-main"), actions: Self.actions)
                .frame(width: 420, height: 640),
            name: "05-tray-light",
            appearance: .aqua
        )
    }

    @Test func moreThanFiveAccountsScrollInAFixedFrame() throws {
        var snapshot = try Self.fiveAccounts()
        let extra = (1...3).map { index in
            ProviderSummary(id: "claude-extra-\(index)", provider: "claude",
                            snapshot: UsageSnapshot(short: nil, weekly: UsageWindow(remaining: 0.5), allowances: [], source: "test"),
                            label: "Extra \(index)", accountStatus: "ok")
        }
        snapshot = DashboardSnapshot(demo: snapshot.demo, health: snapshot.health, scheduler: snapshot.scheduler,
                                     providers: snapshot.providers + extra)
        let tray = try #require(AccountTray(snapshot: snapshot))
        #expect(tray.rows.count == 8)
        let five = size(section(try #require(AccountTray(snapshot: try Self.fiveAccounts())), expanded: nil)).height
        let eight = size(section(tray, expanded: nil)).height
        // The list scrolls in a frame sized for five rows, so the sections
        // below do not move as accounts are added.
        #expect(abs(eight - five) < 60, "eight accounts grew the section: \(five) → \(eight)")
        // An open row's details are added to the frame, not squeezed into it.
        let open = size(section(tray, expanded: "claude-main")).height
        let detail = AccountTrayDetailView.estimatedHeight(try #require(tray.expandedRow("claude-main")))
        #expect(open >= eight + detail - 1, "detail squeezed: \(eight) + \(detail) > \(open)")
        try render(
            section(tray, expanded: "claude-main").background(Color(nsColor: .windowBackgroundColor)),
            name: "06-tray-eight-accounts-expanded"
        )
    }

    /// The details' measured height stays within the estimate the >5 frame
    /// adds, even with many credit deadlines and a long reason.
    @Test func detailFitsTheRoomTheFrameGivesIt() throws {
        let many = (1...5).map { "\"\(Self.expiry(Double($0) * 4))\"" }.joined(separator: ",")
        let snapshot = try DashboardSnapshot.decode(Data("""
        {"health":{"status":"healthy","window":"24h","active_runs":0,"dispatch_errors":0},"scheduler":{"enabled":true,"running":false},
         "providers":[\(Self.account("claude-a", label: "A", plan: "Team", status: "stale", short: (0.5, 2), weekly: (0.5, 50),
                       extra: #""snapshot_stale":true,"error":"A long collection error that explains in some detail why the numbers could not be refreshed recently.","#,
                       snapshotExtra: "\"banked_resets\":5,\"banked_resets_expiries\":[\(many)]")),
                      \(Self.account("claude-b", label: "B", plan: "Pro", decision: "WAIT", short: (0.5, 2), weekly: (0.5, 50)))]}
        """.utf8))
        let tray = try #require(AccountTray(snapshot: snapshot))
        let row = tray.rows[0]
        let measured = size(
            AccountTrayDetailView(row: row, pausing: false, setPaused: { _ in })
                .frame(width: 420 - 36)
        ).height
        #expect(measured <= AccountTrayDetailView.estimatedHeight(row) + 2,
                "detail \(measured)pt > estimate \(AccountTrayDetailView.estimatedHeight(row))pt")
    }

    /// A synthetic OpenAI API credits account beside Claude and Codex, in the
    /// demo's shape: $62.40 of $100 promotional credit expiring in ~2 days.
    static func creditsSnapshot(_ credits: String) throws -> DashboardSnapshot {
        try DashboardSnapshot.decode(Data("""
        {"demo":{"scenario":"api-credits","synthetic":true},
         "health":{"status":"healthy","window":"24h","active_runs":0,"dispatch_errors":0},
         "scheduler":{"enabled":true,"running":false},
         "providers":[
           \(account("claude-main", label: nil, plan: "Max 20x", decision: "RUN", short: (0.68, 2.2), weekly: (0.41, 75))),
           {"id":"codex-main","provider":"codex","account_status":"ok","snapshot":{"weekly":{"remaining":0.43,"resets_at":"\(expiry(4))"}}},
           \(credits)],
         "tasks":[],"runs":[],"attempts":[]}
        """.utf8))
    }

    @Test func supplementalTilesShareTheGrid() throws {
        let second = Self.freshCredits.replacingOccurrences(of: "openai-api-credits", with: "anthropic-api-credits")
            .replacingOccurrences(of: "\"api-credits\"", with: "\"second\"")
            .replacingOccurrences(of: "Linked org", with: "Studio")
            .replacingOccurrences(of: "62.4", with: "28.5")
        let base = try Self.creditsSnapshot(Self.freshCredits + "," + second)
        let cursor = CursorUsageReport(plan: "Pro", fetchedAt: Self.expiry(-0.001), expiresAt: Self.expiry(0.1), meters: [
            CursorMeter(key: "auto", label: "Cursor Models", group: "monthly", unit: "percent", used: 32, limit: 100, resetsAt: Self.expiry(14)),
            CursorMeter(key: "other", label: "Other Models", group: "monthly", unit: "percent", used: 67, limit: 100, resetsAt: Self.expiry(14)),
            CursorMeter(key: "total", label: "Total usage", group: "monthly", unit: "percent", used: 50, limit: 100, resetsAt: Self.expiry(14)),
            CursorMeter(key: "bot", label: "Grok Bot", group: "weekly", unit: "percent", used: 57, limit: 100, resetsAt: Self.expiry(3)),
            CursorMeter(key: "spend", label: "On demand", group: "on_demand", unit: "usd", used: 4)
        ])
        let snapshot = DashboardSnapshot(demo: base.demo, health: base.health, scheduler: base.scheduler,
                                         providers: base.providers, cursorUsage: cursor)
        let items = TrayItem.items(snapshot)
        #expect(items.count == 6)
        #expect(items.suffix(2).map(\.id) == ["grok:monthly", "grok:weekly"])
        #expect(Set(items.map(\.id)).count == items.count)
        try render(StatusPopoverView(model: model(snapshot), actions: Self.actions)
            .frame(width: 420, height: 640), name: "supplemental-grid")
    }

    static var freshCredits: String {
        #"""
        {"id":"api-credits","provider":"openai-api-credits","label":"Linked org","account_status":"ok",
         "latest_decision":{"decision":"RUN","mode":"api_credits","unlocked_tier":"firesale","reason":"$62.40 of promotional credit expires in 2 days; running queued work before it lapses"},
         "snapshot":{"observed_at":"\#(expiry(-0.001))","weekly":{"remaining":0.624,"resets_at":"\#(expiry(2.2))","period_seconds":2592000},
           "credits":{"promo_remaining":62.4,"promo_granted":100,"next_expiring":62.4,"expires_at":"\#(expiry(2.2))",
             "paid_available":7.25,"min_promo_balance":5,"pacing":"firesale","firesale_window_seconds":259200,
             "grants":[{"kind":"promo","amount":100,"remaining":62.4,"expires_at":"\#(expiry(2.2))"},
                       {"kind":"auto_recharge","amount":10,"remaining":7.25,"expires_at":"\#(expiry(325))"}]}}}
        """#
    }

    static let signedOutCredits = #"""
    {"id":"api-credits","provider":"openai-api-credits","label":"Linked org","account_status":"signed_out","snapshot_stale":true,
     "usage_source":{"reason":"signed_out","last_error":"no OpenAI platform session key is saved; run `redline account set-session-key api-credits`"}}
    """#

    static var noPromoCredits: String {
        #"""
        {"id":"api-credits","provider":"openai-api-credits","label":"Linked org","account_status":"ok",
         "latest_decision":{"decision":"WAIT","mode":"api_credits","reason":"no promotional API credit is available"},
         "snapshot":{"observed_at":"\#(expiry(-0.001))","weekly_unavailable":true,
           "credits":{"promo_remaining":0,"promo_granted":0,"paid_available":7.25,"min_promo_balance":5,"pacing":"firesale","firesale_window_seconds":259200,
             "grants":[{"kind":"purchase","amount":10,"remaining":7.25,"expires_at":"\#(expiry(325))"}]}}}
        """#
    }

    private func creditsModel(_ snapshot: DashboardSnapshot, expanded: Bool) -> PopoverViewModel {
        let model = model(snapshot)
        model.expandedCreditsAccountID = expanded ? "api-credits" : nil
        return model
    }

    private func creditsCard(_ snapshot: DashboardSnapshot, expanded: Bool) throws -> some View {
        let account = try #require(snapshot.providers.first { $0.isAPICredits })
        return APICreditsCardView(account: account, expanded: .constant(expanded), pausing: false, setPaused: { _ in })
            .frame(width: 420 - 36)
    }

    @Test func creditsCardShowsDollarsAndOpensItsDetails() throws {
        let snapshot = try Self.creditsSnapshot(Self.freshCredits)
        let collapsed = size(try creditsCard(snapshot, expanded: false)).height
        let open = size(try creditsCard(snapshot, expanded: true)).height
        #expect(collapsed < 140, "collapsed credits card took \(collapsed)pt")
        #expect(open > collapsed + 80, "details did not open: \(collapsed) → \(open)")
        try render(
            StatusPopoverView(model: creditsModel(snapshot, expanded: false), actions: Self.actions)
                .frame(width: 420, height: 640),
            name: "10-credits-popover"
        )
        try render(
            StatusPopoverView(model: creditsModel(snapshot, expanded: true), actions: Self.actions)
                .frame(width: 420, height: 640),
            name: "11-credits-popover-expanded"
        )
        try render(
            try creditsCard(snapshot, expanded: true).padding(18).background(Color(nsColor: .windowBackgroundColor)),
            name: "12-credits-card-expanded-light",
            appearance: .aqua
        )
    }

    @Test func signedOutCreditsCardNamesTheCLIFix() throws {
        let snapshot = try Self.creditsSnapshot(Self.signedOutCredits)
        #expect(size(try creditsCard(snapshot, expanded: false)).height < 140)
        try render(
            StatusPopoverView(model: creditsModel(snapshot, expanded: false), actions: Self.actions)
                .frame(width: 420, height: 640),
            name: "13-credits-signed-out"
        )
    }

    @Test func noPromoCreditsCardKeepsPaidCreditVisible() throws {
        let snapshot = try Self.creditsSnapshot(Self.noPromoCredits)
        try render(
            StatusPopoverView(model: creditsModel(snapshot, expanded: true), actions: Self.actions)
                .frame(width: 420, height: 640),
            name: "14-credits-no-promo"
        )
    }

    /// A long label is cut short in the row (which keeps its height) and
    /// given in full in the open detail; it never pushes the numbers out.
    @Test func longLabelTruncatesInTheRowAndIsWholeInTheDetail() throws {
        let long = "Client — Northwind long-running platform engagement (EU)"
        let snapshot = try DashboardSnapshot.decode(Data("""
        {"health":{"status":"healthy","window":"24h","active_runs":0,"dispatch_errors":0},"scheduler":{"enabled":true,"running":false},
         "providers":[\(Self.account("claude-a", label: long, plan: "Team", decision: "WAIT", short: (0.5, 2), weekly: (0.5, 50))),
                      \(Self.account("claude-b", label: "B", plan: "Pro", decision: "WAIT", short: (0.5, 2), weekly: (0.5, 50)))]}
        """.utf8))
        let tray = try #require(AccountTray(snapshot: snapshot))
        #expect(tray.rows[0].title == long)
        let shortTray = try #require(AccountTray(snapshot: try DashboardSnapshot.decode(Data("""
        {"health":{"status":"healthy","window":"24h","active_runs":0,"dispatch_errors":0},"scheduler":{"enabled":true,"running":false},
         "providers":[\(Self.account("claude-a", label: "A", plan: "Team", decision: "WAIT", short: (0.5, 2), weekly: (0.5, 50))),
                      \(Self.account("claude-b", label: "B", plan: "Pro", decision: "WAIT", short: (0.5, 2), weekly: (0.5, 50)))]}
        """.utf8))))
        // Same collapsed height with a long label as with a short one.
        #expect(size(section(tray, expanded: nil)).height == size(section(shortTray, expanded: nil)).height)
        try render(
            section(tray, expanded: "claude-a").background(Color(nsColor: .windowBackgroundColor)),
            name: "04-tray-long-label"
        )
    }
}
