import Foundation
import Observation
import RedlineMobileKit

@MainActor @Observable
final class AccountsModel {
    var data: AccountsView?
    var discovery: AccountDiscovery?
    var loading = false
    var discovering = false
    var busy = false
    var error: String?
    var discoveryError: String?
    var onApplied: (() -> Void)?
    private let service: any AccountService
    private var generation = UUID()
    private var request = UUID()
    private var discoveryRequest = UUID()
    private var active = true
    init(service: any AccountService) { self.service = service }
    func invalidate() {
        active = false; generation = UUID(); data = nil; discovery = nil
        loading = false; discovering = false; busy = false; error = nil; discoveryError = nil
    }
    func refresh() async {
        guard active, !busy else { return }
        let identity = generation, current = UUID()
        request = current; loading = true
        defer { if identity == generation && current == request { loading = false } }
        do {
            let result = try await service.accounts()
            guard !Task.isCancelled, identity == generation, current == request else { return }
            data = result; error = nil
        } catch {
            guard !Task.isCancelled, identity == generation, current == request else { return }
            self.error = error.localizedDescription
        }
    }
    func discover(_ provider: AccountProvider) async {
        guard active, !busy else { return }
        let identity = generation, current = UUID()
        discoveryRequest = current; discovery = nil; discoveryError = nil; discovering = true
        defer { if identity == generation && current == discoveryRequest { discovering = false } }
        do {
            let result = try await service.discoverAccounts(provider: provider)
            guard !Task.isCancelled, identity == generation, current == discoveryRequest else { return }
            discovery = result
        } catch {
            guard !Task.isCancelled, identity == generation, current == discoveryRequest else { return }
            discoveryError = error.localizedDescription
        }
    }
    func closeDiscovery() { discoveryRequest = UUID(); discovery = nil; discovering = false; discoveryError = nil }
    @discardableResult
    func change(_ change: AccountChange) async -> Bool {
        guard active, !busy, !loading, error == nil else { return false }
        let identity = generation
        request = UUID(); busy = true
        defer { if identity == generation { busy = false } }
        do {
            let result = try await service.changeAccount(change)
            guard !Task.isCancelled, identity == generation else { return false }
            data = result; error = nil; closeDiscovery()
            if !result.restartRequired { onApplied?() }
            return true
        } catch {
            guard identity == generation else { return false }
            self.error = error.localizedDescription
            return false
        }
    }
}
