import AppKit
import RedlineKit
import SwiftUI

@MainActor
final class BrowserIntegrationWindowController: NSObject, NSWindowDelegate {
  let model: BrowserIntegrationModel
  private var window: NSWindow?
  var onClose: (() -> Void)?
  var isVisible: Bool { window?.isVisible == true }
  init(model: BrowserIntegrationModel) {
    self.model = model
    super.init()
  }
  func show(link: BrowserSettingsLink? = nil) {
    if let link { model.receive(link) }
    if window == nil {
      let hosting = NSHostingController(rootView: BrowserIntegrationView(model: model))
      let window = NSWindow(contentViewController: hosting)
      window.delegate = self
      window.title = "Browser Extension"
      window.styleMask = [.titled, .closable, .miniaturizable]
      window.setContentSize(NSSize(width: 540, height: 640))
      window.center()
      window.isReleasedWhenClosed = false
      self.window = window
    }
    window?.makeKeyAndOrderFront(nil)
    NSApp.activate(ignoringOtherApps: true)
  }
  func windowWillClose(_ notification: Notification) { onClose?() }
}

struct BrowserIntegrationView: View {
  @ObservedObject var model: BrowserIntegrationModel
  private let accent = Color(red: 0.94, green: 0.30, blue: 0.28)
  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 24) {
        HStack(alignment: .top, spacing: 16) {
          Image(systemName: "puzzlepiece.extension.fill")
            .font(.system(size: 28)).foregroundStyle(accent)
            .frame(width: 56, height: 56)
            .background(accent.opacity(0.12), in: RoundedRectangle(cornerRadius: 14))
          VStack(alignment: .leading, spacing: 6) {
            Text("Connect your browser").font(.system(size: 24, weight: .bold))
            Text("Keep API credit sessions up to date, with fewer steps.")
              .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
          }
        }
        VStack(alignment: .leading, spacing: 12) {
          Toggle(
            "Enable browser integration",
            isOn: Binding(get: { model.settings.enabled }, set: { model.setEnabled($0) })
          )
          .font(.headline).toggleStyle(.switch)
          Text(
            "Approved extensions can check your API credit accounts and save signed-in dashboard sessions to Redline’s secure local store."
          )
          .font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
          Label("Off by default. You can turn this off at any time.", systemImage: "lock.shield")
            .font(.caption).foregroundStyle(.secondary)
        }.padding(18).background(.quaternary.opacity(0.4), in: RoundedRectangle(cornerRadius: 12))
        VStack(alignment: .leading, spacing: 14) {
          Text("Approve an extension").font(.headline)
          Text("Open setup from the Redline extension to fill in these details automatically.")
            .foregroundStyle(.secondary).font(.callout).fixedSize(horizontal: false, vertical: true)
          if model.detailsFromLink {
            Label(
              "Details from a link. Confirm the extension ID matches the one shown in your browser before connecting.",
              systemImage: "info.circle"
            )
            .font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
          }
          Picker("Browser", selection: $model.browser) {
            ForEach(IntegrationBrowser.allCases) { Text($0.title).tag($0) }
          }.pickerStyle(.segmented)
          if model.browser != .firefox {
            TextField("Extension ID", text: $model.extensionID)
              .textFieldStyle(.roundedBorder).font(.system(.body, design: .monospaced))
              .accessibilityLabel("Extension ID")
          } else {
            Label("Redline Session Helper for Firefox", systemImage: "puzzlepiece.extension")
              .font(.callout).foregroundStyle(.secondary)
          }
          HStack {
            Text("Only approve extensions you installed and trust.").font(.caption).foregroundStyle(
              .secondary)
            Spacer()
            Button("Connect") { model.connect() }
              .buttonStyle(.borderedProminent).tint(accent)
              .disabled(!model.settings.enabled || !model.pendingBinding.isValid)
          }
        }
        if let message = model.message {
          Label(
            message, systemImage: model.failed ? "exclamationmark.triangle" : "checkmark.circle"
          )
          .foregroundStyle(model.failed ? Color.orange : Color.secondary)
          .font(.callout).fixedSize(horizontal: false, vertical: true)
        }
        if !model.settings.bindings.isEmpty {
          VStack(alignment: .leading, spacing: 12) {
            Text(
              model.settings.enabled ? "Approved extensions" : "Saved approvals · integration off"
            ).font(.headline)
            ForEach(model.settings.bindings) { binding in
              HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 4) {
                  HStack {
                    Text(binding.browser.title).fontWeight(.medium)
                    Text(
                      !model.settings.enabled
                        ? "Off"
                        : model.connectedBindingIDs.contains(binding.id)
                          ? "Connected" : "Needs setup"
                    )
                    .font(.caption).foregroundStyle(.secondary)
                  }
                  Text(binding.extensionID).font(.system(.caption, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(1).truncationMode(.middle)
                }
                Spacer()
                Button("Remove") { model.disconnect(binding) }
              }
            }
          }
        }
      }.padding(28)
    }.frame(width: 540, height: 640)
  }
}
