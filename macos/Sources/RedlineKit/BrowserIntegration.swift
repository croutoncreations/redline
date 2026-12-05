import Combine
import Foundation

public enum IntegrationBrowser: String, CaseIterable, Codable, Identifiable, Sendable {
  case chrome, chromium, firefox
  public var id: String { rawValue }
  public var title: String {
    switch self {
    case .chrome: "Chrome"
    case .chromium: "Chromium"
    case .firefox: "Firefox"
    }
  }
  public var manifestDirectory: String {
    switch self {
    case .chrome: "Library/Application Support/Google/Chrome/NativeMessagingHosts"
    case .chromium: "Library/Application Support/Chromium/NativeMessagingHosts"
    case .firefox: "Library/Application Support/Mozilla/NativeMessagingHosts"
    }
  }
}

public struct BrowserBinding: Codable, Equatable, Identifiable, Sendable {
  public static let firefoxID = "redline-session-helper@redline.local"
  public let browser: IntegrationBrowser
  public let extensionID: String
  public var id: String { "\(browser.rawValue):\(extensionID)" }
  public var isValid: Bool {
    if browser == .firefox { return extensionID == Self.firefoxID }
    return extensionID.count == 32 && extensionID.utf8.allSatisfy { (97...112).contains($0) }
  }
  public init(browser: IntegrationBrowser, extensionID: String) {
    self.browser = browser
    self.extensionID = extensionID
  }
}

/// Navigation only: accepting a URL never changes approval or enabled state.
public struct BrowserSettingsLink: Equatable, Sendable {
  public let binding: BrowserBinding?
  public init?(url: URL) {
    guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
      parts.scheme == "redline", parts.host == "settings", parts.path == "/browser-extension",
      parts.user == nil, parts.password == nil, parts.port == nil, parts.fragment == nil
    else { return nil }
    let query = parts.queryItems ?? []
    if query.isEmpty {
      binding = nil
      return
    }
    guard query.count == 2,
      query.filter({ $0.name == "browser" }).count == 1,
      query.filter({ $0.name == "extension_id" }).count == 1,
      let browserName = query.first(where: { $0.name == "browser" })?.value,
      let browser = IntegrationBrowser(rawValue: browserName),
      let extensionID = query.first(where: { $0.name == "extension_id" })?.value
    else { return nil }
    let candidate = BrowserBinding(browser: browser, extensionID: extensionID)
    guard candidate.isValid else { return nil }
    binding = candidate
  }
}

public struct BrowserIntegrationSettings: Codable, Equatable, Sendable {
  public var enabled = false
  public var bindings: [BrowserBinding] = []
  public init() {}
}

/// Installs browser allowlists without a shell command or a running HTTP server.
/// Paths come from the app installation, never a deep link or browser message.
public struct BrowserHostRegistration: Sendable {
  public static let hostName = "ai.redline.session_helper"
  public let home: URL
  public let helper: URL
  public let config: URL
  public let secretsDirectory: String?
  public var launcher: URL {
    home.appending(path: "Library/Application Support/Redline/Browser Integration/launch")
  }
  public init(home: URL, helper: URL, config: URL, secretsDirectory: String? = nil) {
    self.home = home
    self.helper = helper
    self.config = config
    let directory = secretsDirectory?.trimmingCharacters(in: .whitespacesAndNewlines)
    self.secretsDirectory = directory?.isEmpty == false ? directory : nil
  }
  public func manifest(for browser: IntegrationBrowser) -> URL {
    home.appending(path: browser.manifestDirectory).appending(path: Self.hostName + ".json")
  }
  public func apply(
    _ settings: BrowserIntegrationSettings,
    replacingExistingFor browserToReplace: IntegrationBrowser? = nil
  ) throws {
    let fm = FileManager.default
    let bindings = settings.enabled ? settings.bindings : []
    guard bindings.allSatisfy(\.isValid) else {
      throw failure("An extension ID is invalid. Reconnect it from the extension’s setup page.")
    }
    if !bindings.isEmpty {
      guard !helper.pathComponents.contains("AppTranslocation"), !helper.path.hasPrefix("/Volumes/")
      else {
        throw failure("Move Redline to Applications and reopen it before connecting your browser.")
      }
      guard fm.isExecutableFile(atPath: helper.path) else {
        throw failure(
          "The bundled helper is missing. Install the latest Redline app and try again.")
      }
      try privateDirectory(launcher.deletingLastPathComponent())
      try privateWrite(Data(launcherScript.utf8), to: launcher, mode: 0o700)
    }
    var failures: [String] = []
    for browser in IntegrationBrowser.allCases {
      do {
        let destination = manifest(for: browser)
        let ids = Array(Set(bindings.filter { $0.browser == browser }.map(\.extensionID))).sorted()
        if ids.isEmpty {
          // Never remove a separately installed helper owned by another setup.
          if owns(destination) { try fm.removeItem(at: destination) }
          continue
        }
        try rejectSymlink(destination)
        if fm.fileExists(atPath: destination.path), !owns(destination), browserToReplace != browser
        {
          throw failure(
            "\(browser.title) already has another Redline helper. Select \(browser.title) and click Connect to replace it."
          )
        }
        var object: [String: Any] = [
          "name": Self.hostName, "description": "Redline Session Helper", "path": launcher.path,
          "type": "stdio",
        ]
        if browser == .firefox {
          object["allowed_extensions"] = ids
        } else {
          object["allowed_origins"] = ids.map { "chrome-extension://\($0)/" }
        }
        try privateDirectory(destination.deletingLastPathComponent())
        try privateWrite(
          JSONSerialization.data(withJSONObject: object, options: [.prettyPrinted, .sortedKeys]),
          to: destination, mode: 0o600)
      } catch { failures.append(error.localizedDescription) }
    }
    if !failures.isEmpty { throw failure(failures.joined(separator: "\n")) }
  }
  private var launcherScript: String {
    func quote(_ value: String) -> String {
      "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }
    let environment =
      secretsDirectory.map { "export REDLINE_SECRETS_DIR=\(quote($0))\n" }
      ?? "unset REDLINE_SECRETS_DIR\n"
    return
      "#!/bin/sh\n\(environment)exec \(quote(helper.path)) --config \(quote(config.path)) \"$@\"\n"
  }
  public func isRegistered(_ binding: BrowserBinding) -> Bool {
    let destination = manifest(for: binding.browser)
    guard owns(destination), FileManager.default.isExecutableFile(atPath: helper.path),
      FileManager.default.isExecutableFile(atPath: launcher.path),
      (try? String(contentsOf: launcher, encoding: .utf8)) == launcherScript,
      let data = try? Data(contentsOf: destination),
      let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
    else { return false }
    if binding.browser == .firefox {
      return (object["allowed_extensions"] as? [String])?.contains(binding.extensionID) == true
    }
    return (object["allowed_origins"] as? [String])?.contains(
      "chrome-extension://\(binding.extensionID)/") == true
  }
  private func owns(_ destination: URL) -> Bool {
    do { try rejectSymlink(destination) } catch { return false }
    guard (try? destination.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink) != true,
      let data = try? Data(contentsOf: destination),
      let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
    else { return false }
    return object["name"] as? String == Self.hostName && object["path"] as? String == launcher.path
  }
  private func rejectSymlink(_ url: URL) throws {
    // The app supplies the trusted home. Reject links underneath it, while
    // allowing macOS system aliases above it (for example /var → /private/var).
    var candidate = url
    while candidate.path != home.path && candidate.path != "/" {
      if (try? candidate.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink) == true {
        throw failure("Cannot install the helper through a symbolic link: \(candidate.path)")
      }
      candidate.deleteLastPathComponent()
    }
  }
  private func privateDirectory(_ url: URL) throws {
    try rejectSymlink(url)
    try FileManager.default.createDirectory(
      at: url, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
  }
  private func privateWrite(_ data: Data, to url: URL, mode: Int) throws {
    try rejectSymlink(url)
    try data.write(to: url, options: .atomic)
    try FileManager.default.setAttributes([.posixPermissions: mode], ofItemAtPath: url.path)
  }
  private func failure(_ message: String) -> NSError {
    NSError(
      domain: "ai.redline.browser-integration", code: 1,
      userInfo: [NSLocalizedDescriptionKey: message])
  }
}

@MainActor
public final class BrowserIntegrationModel: ObservableObject {
  public static let preferencesKey = "ai.redline.mac.browserIntegration"
  @Published public private(set) var settings: BrowserIntegrationSettings
  @Published public private(set) var connectedBindingIDs: Set<String> = []
  @Published public private(set) var detailsFromLink = false
  @Published public var browser: IntegrationBrowser = .chrome
  @Published public var extensionID = ""
  @Published public private(set) var message: String?
  @Published public private(set) var failed = false
  private let defaults: UserDefaults
  private let registration: BrowserHostRegistration
  public var pendingBinding: BrowserBinding {
    BrowserBinding(
      browser: browser,
      extensionID: browser == .firefox
        ? BrowserBinding.firefoxID : extensionID.trimmingCharacters(in: .whitespacesAndNewlines))
  }
  public init(defaults: UserDefaults = .standard, registration: BrowserHostRegistration) {
    self.defaults = defaults
    self.registration = registration
    let saved = defaults.data(forKey: Self.preferencesKey).flatMap {
      try? JSONDecoder().decode(BrowserIntegrationSettings.self, from: $0)
    }
    settings =
      saved.flatMap { $0.bindings.allSatisfy(\.isValid) ? $0 : nil } ?? BrowserIntegrationSettings()
  }
  public func restore() { apply() }
  public func receive(_ link: BrowserSettingsLink) {
    if let binding = link.binding {
      browser = binding.browser
      extensionID = binding.extensionID
      detailsFromLink = true
    }
    message = nil
    failed = false
  }
  public func setEnabled(_ enabled: Bool) {
    settings.enabled = enabled
    persist()
    apply()
    if !failed {
      message =
        enabled
        ? (settings.bindings.isEmpty
          ? "Choose Connect to approve this extension." : "Browser integration is on.")
        : "Browser integration is off."
    }
  }
  public func connect() {
    guard settings.enabled, pendingBinding.isValid else { return }
    if !settings.bindings.contains(pendingBinding) { settings.bindings.append(pendingBinding) }
    persist()
    apply(replacingExistingFor: pendingBinding.browser)
    if !failed { message = "Connected. Return to the extension and choose Check sessions." }
  }
  public func disconnect(_ binding: BrowserBinding) {
    settings.bindings.removeAll { $0 == binding }
    persist()
    apply()
  }
  private func persist() {
    if let data = try? JSONEncoder().encode(settings) {
      defaults.set(data, forKey: Self.preferencesKey)
    }
  }
  private func apply(replacingExistingFor browserToReplace: IntegrationBrowser? = nil) {
    defer {
      connectedBindingIDs =
        settings.enabled
        ? Set(settings.bindings.filter { registration.isRegistered($0) }.map(\.id)) : []
    }
    do {
      try registration.apply(settings, replacingExistingFor: browserToReplace)
      failed = false
      message = nil
    } catch {
      failed = true
      message = error.localizedDescription
    }
  }
}
