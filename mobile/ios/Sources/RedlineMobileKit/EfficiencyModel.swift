import Foundation
import Observation

public protocol EfficiencyService: Sendable {
    /// GET /v1/metrics/efficiency; nil when the desktop predates the endpoint (404).
    func efficiency(range: EfficiencyRange, excludeEarly: Bool) async throws -> EfficiencyReport?
}

/// The Efficiency tab's state (Android's EfficiencyViewModel). A failed refresh
/// keeps the last report with an error line; late answers for a superseded
/// range or early choice are discarded.
@MainActor @Observable
public final class EfficiencyModel {
    public private(set) var range = EfficiencyRange.last
    /// Early resets count as lost by default: that allowance was paid for.
    public private(set) var includeEarly = true
    public private(set) var loading = false
    public private(set) var report: EfficiencyReport?
    public private(set) var error: String?
    /// The desktop predates the efficiency endpoint.
    public private(set) var notSupported = false
    /// The open account's provider_account_id; nil shows the list.
    public private(set) var selectedAccount: String?
    /// The all-time report behind an open account's timeline and comparison.
    public private(set) var allTime: EfficiencyReport?
    public private(set) var allTimeLoading = false
    private let service: any EfficiencyService
    private var generation = UUID()
    private var request = UUID()
    private var allTimeRequest = UUID()
    private var active = true

    public init(service: any EfficiencyService) { self.service = service }
    /// A load over data already on screen, shown as a spinner rather than a blank.
    public var refreshing: Bool { loading && report != nil }
    /// The range the report on screen was built for, which lags [range] while loading.
    public var reportRange: EfficiencyRange { report.flatMap { EfficiencyRange(rawValue: $0.range) } ?? range }
    public func invalidate() {
        active = false; generation = UUID(); report = nil; allTime = nil; error = nil
        loading = false; allTimeLoading = false; selectedAccount = nil
    }
    public func selectRange(_ range: EfficiencyRange) async {
        if range == self.range && (report != nil || loading) { return }
        self.range = range
        await refresh()
    }
    public func setIncludeEarly(_ include: Bool) async {
        if include == includeEarly && (report != nil || loading) { return }
        // The comparison must leave out early windows exactly when the range does.
        includeEarly = include; allTime = nil; allTimeLoading = false; allTimeRequest = UUID()
        await refresh()
    }
    public func openAccount(_ id: String) async {
        selectedAccount = id
        if allTime == nil && !allTimeLoading { await loadAllTime() }
    }
    public func closeAccount() { selectedAccount = nil }
    public func refresh() async {
        guard active else { return }
        let identity = generation, current = UUID(), range = range, excludeEarly = !includeEarly
        request = current; loading = true
        let result: Result<EfficiencyReport?, any Error>
        do { result = .success(try await service.efficiency(range: range, excludeEarly: excludeEarly)) }
        catch { result = .failure(error) }
        guard identity == generation, current == request else { return }
        loading = false
        if case .failure(let failure) = result, failure is CancellationError { return }
        switch result {
        case .success(let fetched?):
            report = fetched; error = nil; notSupported = false
            // Keep an open account's comparison as fresh as its range.
            await loadAllTime()
        case .success(nil): notSupported = true; error = nil
        case .failure(let failure): notSupported = false; error = failure.localizedDescription
        }
    }
    /// A failure only costs the comparison; it never replaces the screen's error.
    private func loadAllTime() async {
        guard active, selectedAccount != nil, range != .all else { return }
        let identity = generation, current = UUID(), excludeEarly = !includeEarly
        allTimeRequest = current; allTimeLoading = true
        let fetched = try? await service.efficiency(range: .all, excludeEarly: excludeEarly)
        guard identity == generation, current == allTimeRequest else { return }
        allTimeLoading = false
        if let fetched { allTime = fetched }
    }
}
