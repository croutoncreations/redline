import AppKit
import Foundation
import RedlineKit
import SwiftUI
import Testing

@testable import RedlineMenuBar

@MainActor
struct BrowserIntegrationViewTests {
  @Test("Renders disabled, pending approval, and connected settings with isolated state")
  func settingsStates() throws {
    let root = FileManager.default.temporaryDirectory.resolvingSymlinksInPath().appending(
      path: "browser-settings-view-\(UUID())")
    try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
    let suite = "browser-settings-view-\(UUID())"
    let defaults = UserDefaults(suiteName: suite)!
    defer {
      try? FileManager.default.removeItem(at: root)
      defaults.removePersistentDomain(forName: suite)
    }
    let helper = root.appending(path: "helper")
    try Data("#!/bin/sh\nexit 0\n".utf8).write(to: helper)
    try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: helper.path)
    let model = BrowserIntegrationModel(
      defaults: defaults,
      registration: BrowserHostRegistration(
        home: root, helper: helper, config: root.appending(path: "redline.yaml")))
    let id = String(repeating: "a", count: 32)
    model.receive(
      try #require(
        BrowserSettingsLink(
          url: URL(
            string: "redline://settings/browser-extension?browser=chrome&extension_id=\(id)")!)))
    #expect(!model.settings.enabled)
    for state in ["off", "approve", "connected"] {
      if state == "approve" { model.setEnabled(true) }
      if state == "connected" { model.connect() }
      let host = NSHostingView(rootView: BrowserIntegrationView(model: model))
      host.appearance = NSAppearance(named: .darkAqua)
      #expect(host.fittingSize.width == 540)
      #expect(host.fittingSize.height == 640)
      if let directory = ProcessInfo.processInfo.environment["REDLINE_BROWSER_SCREENSHOTS"] {
        host.frame = NSRect(origin: .zero, size: host.fittingSize)
        let window = NSWindow(
          contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        window.appearance = host.appearance
        window.contentView = host
        host.layoutSubtreeIfNeeded()
        host.display()
        let rep = try #require(host.bitmapImageRepForCachingDisplay(in: host.bounds))
        host.cacheDisplay(in: host.bounds, to: rep)
        let data = try #require(rep.representation(using: .png, properties: [:]))
        try FileManager.default.createDirectory(
          atPath: directory, withIntermediateDirectories: true)
        try data.write(to: URL(fileURLWithPath: directory).appending(path: "settings-\(state).png"))
      }
    }
    #expect(!model.failed)
    #expect(model.settings.bindings.count == 1)
  }
}
