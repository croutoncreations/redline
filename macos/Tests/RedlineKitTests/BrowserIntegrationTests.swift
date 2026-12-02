import Foundation
import Testing

@testable import RedlineKit

@Suite("Browser integration")
@MainActor
struct BrowserIntegrationTests {
  private let chromeID = String(repeating: "a", count: 32)
  private let otherID = String(repeating: "b", count: 32)

  private func fixture(_ body: (BrowserHostRegistration, UserDefaults) throws -> Void) throws {
    let root = FileManager.default.temporaryDirectory.resolvingSymlinksInPath().appending(
      path: "browser-integration-\(UUID())")
    try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
    let suite = "browser-integration-test-\(UUID())"
    let defaults = UserDefaults(suiteName: suite)!
    defer {
      try? FileManager.default.removeItem(at: root)
      defaults.removePersistentDomain(forName: suite)
    }
    // Quotes, spaces and command substitutions must survive the launcher literally.
    let helper = root.appending(path: "Redline's $(false) App/helper")
    try FileManager.default.createDirectory(
      at: helper.deletingLastPathComponent(), withIntermediateDirectories: true)
    try Data("#!/bin/sh\nprintf '%s\\n' \"$@\"\n".utf8).write(to: helper)
    try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: helper.path)
    let registration = BrowserHostRegistration(
      home: root, helper: helper, config: root.appending(path: "My ' $(false) config.yaml"))
    try body(registration, defaults)
  }
  private func object(_ url: URL) throws -> [String: Any] {
    try #require(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
  }
  private func link(_ browser: String = "chrome", id: String? = nil) throws -> BrowserSettingsLink {
    let id = id ?? chromeID
    return try #require(
      BrowserSettingsLink(
        url: URL(
          string: "redline://settings/browser-extension?browser=\(browser)&extension_id=\(id)")!))
  }

  @Test("Deep links only navigate to settings, with strictly validated browser identity")
  func links() throws {
    #expect(
      BrowserSettingsLink(url: URL(string: "redline://settings/browser-extension")!)?.binding == nil
    )
    #expect(try link().binding == BrowserBinding(browser: .chrome, extensionID: chromeID))
    #expect(try link("chromium").binding?.browser == .chromium)
    #expect(try link("firefox", id: BrowserBinding.firefoxID).binding?.browser == .firefox)
    let valid = "redline://settings/browser-extension?browser=chrome&extension_id=\(chromeID)"
    for invalid in [
      valid + "&enabled=true", valid + "&browser=firefox", valid + "&extension_id=\(chromeID)",
      valid + "#connect", valid.replacingOccurrences(of: "settings/", with: "settings:123/"),
      valid.replacingOccurrences(of: "settings/", with: "user@settings/"),
      valid.replacingOccurrences(of: "chrome&", with: "safari&"),
      valid.replacingOccurrences(of: chromeID, with: "../../../bad"),
      "https://settings/browser-extension", "redline://settings/other",
      "redline://settings/browser-extension?enabled=true",
      "redline://settings/browser-extension?browser=firefox&extension_id=unknown@elsewhere",
    ] { #expect(BrowserSettingsLink(url: URL(string: invalid)!) == nil, "Rejected \(invalid)") }
  }

  @Test("First launch and deep links never enable integration or approve extensions")
  func defaultsAndNavigation() throws {
    try fixture { registration, defaults in
      let model = BrowserIntegrationModel(defaults: defaults, registration: registration)
      model.restore()
      model.receive(try link())
      #expect(!model.settings.enabled)
      #expect(model.settings.bindings.isEmpty)
      #expect(model.extensionID == chromeID)
      model.connect()  // A disabled Connect button cannot be bypassed through the model.
      #expect(defaults.data(forKey: BrowserIntegrationModel.preferencesKey) == nil)
      #expect(!FileManager.default.fileExists(atPath: registration.launcher.path))
      #expect(!FileManager.default.fileExists(atPath: registration.manifest(for: .chrome).path))
    }
  }

  @Test("Explicit approval registers just the selected identity; incoming links cannot add another")
  func approval() throws {
    try fixture { registration, defaults in
      let model = BrowserIntegrationModel(defaults: defaults, registration: registration)
      model.receive(try link())
      model.setEnabled(true)
      #expect(!FileManager.default.fileExists(atPath: registration.manifest(for: .chrome).path))
      model.connect()
      #expect(!model.failed)
      let manifest = registration.manifest(for: .chrome)
      #expect(
        try object(manifest)["allowed_origins"] as? [String] == ["chrome-extension://\(chromeID)/"])
      #expect(try object(manifest)["path"] as? String == registration.launcher.path)
      model.receive(try link(id: otherID))
      #expect(model.settings.bindings.count == 1)
      #expect(
        try object(manifest)["allowed_origins"] as? [String] == ["chrome-extension://\(chromeID)/"])
      model.connect()
      model.connect()  // Repeating a click cannot duplicate approval.
      #expect(model.settings.bindings.count == 2)
      #expect(
        try object(manifest)["allowed_origins"] as? [String]
          == [chromeID, otherID].map { "chrome-extension://\($0)/" })
      let restored = BrowserIntegrationModel(defaults: defaults, registration: registration)
      #expect(restored.settings == model.settings)
      model.disconnect(BrowserBinding(browser: .chrome, extensionID: chromeID))
      #expect(
        try object(manifest)["allowed_origins"] as? [String] == ["chrome-extension://\(otherID)/"])
      model.setEnabled(false)
      #expect(!FileManager.default.fileExists(atPath: manifest.path))
      #expect(model.settings.bindings.count == 1)  // User can re-enable their saved approval.
      restored.setEnabled(false)
    }
  }

  @Test("All browser manifests use private permissions and the correct allowlist")
  func browsers() throws {
    try fixture { registration, defaults in
      let model = BrowserIntegrationModel(defaults: defaults, registration: registration)
      model.setEnabled(true)
      for browser in IntegrationBrowser.allCases {
        model.receive(
          try link(browser.rawValue, id: browser == .firefox ? BrowserBinding.firefoxID : chromeID))
        model.connect()
        #expect(!model.failed)
        let manifest = registration.manifest(for: browser)
        let json = try object(manifest)
        #expect(json["name"] as? String == BrowserHostRegistration.hostName)
        #expect(json["type"] as? String == "stdio")
        if browser == .firefox {
          #expect(json["allowed_extensions"] as? [String] == [BrowserBinding.firefoxID])
          #expect(json["allowed_origins"] == nil)
        } else {
          #expect(json["allowed_extensions"] == nil)
        }
        #expect(
          try FileManager.default.attributesOfItem(atPath: manifest.path)[.posixPermissions] as? Int
            == 0o600)
      }
      #expect(
        try FileManager.default.attributesOfItem(atPath: registration.launcher.path)[
          .posixPermissions] as? Int == 0o700)
      let process = Process()
      process.executableURL = registration.launcher
      process.arguments = ["chrome-extension://\(chromeID)/", "--fixture"]
      let pipe = Pipe()
      process.standardOutput = pipe
      try process.run()
      let output = pipe.fileHandleForReading.readDataToEndOfFile()
      process.waitUntilExit()
      #expect(process.terminationStatus == 0)
      #expect(
        String(decoding: output, as: UTF8.self)
          == "--config\n\(registration.config.path)\nchrome-extension://\(chromeID)/\n--fixture\n")
      model.setEnabled(false)
      for browser in IntegrationBrowser.allCases {
        #expect(!FileManager.default.fileExists(atPath: registration.manifest(for: browser).path))
      }
    }
  }

  @Test("Foreign helper registrations survive startup and disabling until explicitly replaced")
  func foreignRegistration() throws {
    try fixture { registration, defaults in
      let manifest = registration.manifest(for: .chrome)
      try FileManager.default.createDirectory(
        at: manifest.deletingLastPathComponent(), withIntermediateDirectories: true)
      let foreign = Data(#"{"name":"ai.redline.session_helper","path":"/another/helper"}"#.utf8)
      try foreign.write(to: manifest)
      let model = BrowserIntegrationModel(defaults: defaults, registration: registration)
      model.restore()
      model.setEnabled(false)
      #expect(try Data(contentsOf: manifest) == foreign)
      model.receive(try link())
      model.setEnabled(true)
      model.connect()
      #expect(!model.failed)
      #expect(try object(manifest)["path"] as? String == registration.launcher.path)
      // Another installer replaces it while Redline is closed.
      try foreign.write(to: manifest)
      let restored = BrowserIntegrationModel(defaults: defaults, registration: registration)
      restored.restore()
      #expect(restored.failed)
      #expect(try Data(contentsOf: manifest) == foreign)
      restored.setEnabled(false)
      #expect(try Data(contentsOf: manifest) == foreign)
    }
  }

  @Test("Startup repairs a moved app using its current bundled helper and chosen service config")
  func movedApp() throws {
    try fixture { registration, defaults in
      let model = BrowserIntegrationModel(defaults: defaults, registration: registration)
      model.receive(try link())
      model.setEnabled(true)
      model.connect()
      let moved = registration.helper.deletingLastPathComponent().appending(path: "Moved helper")
      try FileManager.default.copyItem(at: registration.helper, to: moved)
      let updated = BrowserHostRegistration(
        home: registration.home, helper: moved, config: registration.config)
      let restored = BrowserIntegrationModel(defaults: defaults, registration: updated)
      restored.restore()
      #expect(!restored.failed)
      #expect(try String(contentsOf: updated.launcher, encoding: .utf8).contains("Moved helper"))
    }
  }

  @Test(
    "A conflicting browser cannot block launcher repairs or be replaced by connecting another browser"
  )
  func independentBrowsers() throws {
    try fixture { registration, defaults in
      let model = BrowserIntegrationModel(defaults: defaults, registration: registration)
      model.setEnabled(true)
      model.receive(try link())
      model.connect()
      model.receive(try link("firefox", id: BrowserBinding.firefoxID))
      model.connect()
      let foreign = Data(#"{"name":"ai.redline.session_helper","path":"/another/helper"}"#.utf8)
      try foreign.write(to: registration.manifest(for: .chrome))
      let moved = registration.helper.deletingLastPathComponent().appending(path: "Updated helper")
      try FileManager.default.moveItem(at: registration.helper, to: moved)
      let updated = BrowserHostRegistration(
        home: registration.home, helper: moved, config: registration.config)
      let restored = BrowserIntegrationModel(defaults: defaults, registration: updated)
      restored.restore()
      #expect(restored.failed)  // Chrome's conflict is visible without blocking Firefox.
      let firefox = BrowserBinding(browser: .firefox, extensionID: BrowserBinding.firefoxID)
      #expect(restored.connectedBindingIDs == [firefox.id])
      #expect(try String(contentsOf: updated.launcher, encoding: .utf8).contains("Updated helper"))
      restored.receive(try link("firefox", id: BrowserBinding.firefoxID))
      restored.connect()
      #expect(try Data(contentsOf: updated.manifest(for: .chrome)) == foreign)
      #expect(updated.isRegistered(firefox))
      restored.receive(try link())
      restored.connect()
      #expect(!restored.failed)
      #expect(restored.connectedBindingIDs.count == 2)
    }
  }

  @Test("Launcher pins the app secret-store choice instead of inheriting the browser environment")
  func secretStoreEnvironment() throws {
    try fixture { registration, _ in
      let secretPath = registration.home.appending(path: "My ' secret directory").path
      try Data("#!/bin/sh\nprintf '%s' \"${REDLINE_SECRETS_DIR-unset}\"\n".utf8).write(
        to: registration.helper)
      func run(_ registrar: BrowserHostRegistration) throws -> String {
        var settings = BrowserIntegrationSettings()
        settings.enabled = true
        settings.bindings = [BrowserBinding(browser: .chrome, extensionID: chromeID)]
        try registrar.apply(settings)
        let process = Process()
        process.executableURL = registrar.launcher
        process.environment = ["REDLINE_SECRETS_DIR": "/wrong/browser/store"]
        let pipe = Pipe()
        process.standardOutput = pipe
        try process.run()
        let result = pipe.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        #expect(process.terminationStatus == 0)
        return String(decoding: result, as: UTF8.self)
      }
      #expect(try run(registration) == "unset")
      let custom = BrowserHostRegistration(
        home: registration.home, helper: registration.helper, config: registration.config,
        secretsDirectory: secretPath)
      #expect(try run(custom) == secretPath)
    }
  }

  @Test("Temporary translocated and disk-image app paths cannot be registered")
  func temporaryAppLocations() throws {
    try fixture { registration, defaults in
      for path in [
        "/Volumes/Redline/Redline.app/Contents/Resources/bin/redline-browser-host",
        "/private/var/folders/test/AppTranslocation/random/Redline.app/Contents/Resources/bin/redline-browser-host",
      ] {
        let temporary = BrowserHostRegistration(
          home: registration.home, helper: URL(fileURLWithPath: path), config: registration.config)
        let model = BrowserIntegrationModel(defaults: defaults, registration: temporary)
        model.setEnabled(true)
        model.receive(try link())
        model.connect()
        #expect(model.failed)
        #expect(model.message?.contains("Move Redline to Applications") == true)
        #expect(model.connectedBindingIDs.isEmpty)
        #expect(!FileManager.default.fileExists(atPath: registration.manifest(for: .chrome).path))
      }
    }
  }

  @Test("Missing helper and symlink destinations cannot silently register")
  func failures() throws {
    try fixture { registration, defaults in
      let model = BrowserIntegrationModel(defaults: defaults, registration: registration)
      model.receive(try link())
      model.setEnabled(true)
      try FileManager.default.removeItem(at: registration.helper)
      model.connect()
      #expect(model.failed)
      #expect(model.connectedBindingIDs.isEmpty)
      #expect(!FileManager.default.fileExists(atPath: registration.manifest(for: .chrome).path))
    }
    try fixture { registration, defaults in
      let manifest = registration.manifest(for: .chrome)
      try FileManager.default.createDirectory(
        at: manifest.deletingLastPathComponent(), withIntermediateDirectories: true)
      let other = registration.home.appending(path: "other.json")
      let data = Data("keep me".utf8)
      try data.write(to: other)
      try FileManager.default.createSymbolicLink(at: manifest, withDestinationURL: other)
      let model = BrowserIntegrationModel(defaults: defaults, registration: registration)
      model.receive(try link())
      model.setEnabled(true)
      model.connect()
      #expect(model.failed)
      #expect(try Data(contentsOf: other) == data)
    }
  }
}
