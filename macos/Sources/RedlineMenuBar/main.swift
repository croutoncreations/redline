import AppKit
import RedlineKit

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    private var menuBarController: MenuBarController?
    private var installationCoordinator: AppInstallationCoordinator?
    private var browserIntegration: BrowserIntegrationWindowController?
    private var pendingBrowserSettingsLink: BrowserSettingsLink?
    private var firstRunSetupDeferred = false
    private var installationFailure: String?

    func applicationDidFinishLaunching(_ notification: Notification) {
        let apiURL = URL(string: ProcessInfo.processInfo.environment["REDLINE_API_URL"] ?? "http://127.0.0.1:7436")!
        let bootstrapClient = RedlineAPIClient(baseURL: apiURL)
        let installation: AppInstallationCoordinator?
        do {
            installation = try AppInstallationCoordinator(client: bootstrapClient)
        } catch {
            installation = nil
            installationFailure = error.localizedDescription
        }
        installationCoordinator = installation
        let configURL = installation?.configURL ?? standardConfigURL
        if let helper = Bundle.main.resourceURL?.appending(path: "bin/redline-browser-host") {
            let model = BrowserIntegrationModel(registration: BrowserHostRegistration(
                home: FileManager.default.homeDirectoryForCurrentUser, helper: helper, config: configURL,
                secretsDirectory: ProcessInfo.processInfo.environment["REDLINE_SECRETS_DIR"]
            ))
            model.restore()
            let browserIntegration = BrowserIntegrationWindowController(model: model)
            browserIntegration.onClose = { [weak self] in
                Task { @MainActor in
                    guard let self, self.firstRunSetupDeferred else { return }
                    self.firstRunSetupDeferred = false
                    self.presentFirstRunSetup()
                }
            }
            self.browserIntegration = browserIntegration
            if model.failed { browserIntegration.show() }
            if let link = pendingBrowserSettingsLink {
                browserIntegration.show(link: link)
                pendingBrowserSettingsLink = nil
            }
        }
        let apiToken: String
        do {
            apiToken = try APICredentialStore.loadOrCreateToken(for: configURL)
        } catch {
            installationFailure = "Could not create the protected local API credential: \(error.localizedDescription)"
            presentInstallationFailure()
            return
        }
        let client = RedlineAPIClient(baseURL: apiURL, token: apiToken)
        installation?.updateClient(client)
        let supervisor = ServiceSupervisor(
            client: client,
            launchConfiguration: launchConfiguration(apiURL: apiURL, configURL: configURL)
        )
        let controller = MenuBarController(
            apiURL: apiURL,
            apiToken: apiToken,
            supervisor: supervisor,
            installationIssue: { [weak installation] in
                installation?.refreshInstallationIssue()
            },
            showAppSetup: { [weak self, weak installation] in
                if let installation { installation.presentSetup() }
                else { self?.presentInstallationFailure() }
            },
            showBrowserExtensionSettings: { [weak self] in self?.browserIntegration?.show() }
        )
        installation?.onMigrationCompleted = { [weak controller] in
            await controller?.reconnectAfterServiceMigration()
        }
        menuBarController = controller
        controller.start()
        Task {
            try? await Task.sleep(for: .milliseconds(900))
            if installation == nil { presentInstallationFailure(); return }
            if self.browserIntegration?.isVisible == true {
                self.firstRunSetupDeferred = true
                return
            }
            presentFirstRunSetup()
        }
        if ProcessInfo.processInfo.arguments.contains("--show-dashboard") {
            Task {
                try? await Task.sleep(for: .milliseconds(500))
                controller.showDashboard()
            }
        }
        if ProcessInfo.processInfo.arguments.contains("--show-popover") {
            Task {
                try? await Task.sleep(for: .milliseconds(700))
                controller.showPopover()
            }
        }
        if ProcessInfo.processInfo.arguments.contains("--show-popover-preview") {
            Task {
                try? await Task.sleep(for: .milliseconds(700))
                controller.showPopoverPreview()
            }
        }
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        guard let link = urls.compactMap({ BrowserSettingsLink(url: $0) }).last else { return }
        if let browserIntegration { browserIntegration.show(link: link) }
        else { pendingBrowserSettingsLink = link }
    }

    func applicationWillTerminate(_ notification: Notification) {
        menuBarController?.stop()
    }

    func applicationShouldHandleReopen(
        _ sender: NSApplication,
        hasVisibleWindows flag: Bool
    ) -> Bool {
        if !flag {
            menuBarController?.showDashboard()
        }
        return true
    }

    private func presentFirstRunSetup() {
        if let installationCoordinator {
            if installationCoordinator.presentFirstRunIfNeeded() { menuBarController?.showDashboard() }
        } else { presentInstallationFailure() }
    }

    private var standardConfigURL: URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appending(path: "Library/Application Support/Redline/redline.yaml")
    }

    private func launchConfiguration(apiURL: URL, configURL: URL) -> ServiceLaunchConfiguration? {
        guard let executableURL = Bundle.main.resourceURL?.appending(path: "bin/redline"),
              FileManager.default.isExecutableFile(atPath: executableURL.path) else {
            return nil
        }
        return try? ServiceLaunchConfiguration.validated(
            executableURL: executableURL,
            configURL: configURL,
            apiURL: apiURL
        )
    }

    private func presentInstallationFailure() {
        guard let installationFailure else { return }
        let alert = NSAlert()
        alert.messageText = "Redline setup could not finish"
        alert.informativeText = installationFailure
        alert.alertStyle = .warning
        alert.addButton(withTitle: "OK")
        NSApplication.shared.activate(ignoringOtherApps: true)
        alert.runModal()
    }
}

let application = NSApplication.shared
let delegate = AppDelegate()
application.delegate = delegate
application.setActivationPolicy(.accessory)
application.run()
