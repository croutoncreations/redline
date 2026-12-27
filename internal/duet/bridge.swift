import CryptoKit
import AppKit
import ApplicationServices

let bundle = "com.anthropic.aibo.macOS"
func stop(_ message: String) -> Never {
  FileHandle.standardError.write(Data((message + "\n").utf8))
  exit(1)
}
guard NSWorkspace.shared.urlForApplication(withBundleIdentifier: bundle) != nil else {
  stop("Install Claude Duet on this Mac.")
}
guard let app = NSRunningApplication.runningApplications(withBundleIdentifier: bundle).first else {
  stop("Open Claude Duet and keep it running.")
}
guard AXIsProcessTrusted() else { stop("Allow Redline in System Settings → Privacy & Security → Accessibility.") }
let root = AXUIElementCreateApplication(app.processIdentifier)
AXUIElementSetMessagingTimeout(root, 8)
func value(_ e: AXUIElement, _ key: String) -> AnyObject? {
  var obj: CFTypeRef?
  guard AXUIElementCopyAttributeValue(e, key as CFString, &obj) == .success else { return nil }
  return obj
}
func str(_ e: AXUIElement, _ key: String) -> String { value(e, key) as? String ?? "" }
func list(_ e: AXUIElement, _ key: String = "AXChildren") -> [AXUIElement] {
  value(e, key) as? [AXUIElement] ?? []
}
func id(_ e: AXUIElement) -> String { str(e, "AXIdentifier") }
func desc(_ e: AXUIElement) -> String { str(e, "AXDescription") }
func role(_ e: AXUIElement) -> String { str(e, "AXRole") }
func walk(_ e: AXUIElement, _ depth: Int = 0) -> [AXUIElement] {
  if depth > 24 { return [] }
  return [e] + list(e).flatMap { walk($0, depth + 1) }
}
func mainWindow() -> AXUIElement {
  guard let win = list(root, "AXWindows").first(where: { id($0) == "main" }) else {
    stop("Open Duet's main window.")
  }
  return win
}
func press(_ e: AXUIElement) {
  let result = AXUIElementPerformAction(e, "AXPress" as CFString)
  if result != .success { stop("AXPress failed: \(result.rawValue)") }
}
func pause(_ seconds: Double) { RunLoop.current.run(until: Date().addingTimeInterval(seconds)) }
func report(_ text: String) {
  print(text)
  fflush(stdout)
}
func settings() -> AXUIElement? {
  list(root, "AXWindows").first { id($0) == "com_apple_SwiftUI_Settings_window" }
}
func until<T>(_ seconds: Double = 5, _ read: () -> T?) -> T? {
  let end = Date().addingTimeInterval(seconds)
  repeat {
    if let item = read() { return item }
    pause(0.25)
  } while Date() < end
  return nil
}
let label = "Add a task and Claude starts on it"
func composer() -> AXUIElement? {
  walk(mainWindow()).first { role($0) == "AXTextArea" && desc($0) == label }
}
func openComposer() -> AXUIElement {
  if let e = composer() { return e }
  guard let add = walk(mainWindow()).first(where: { role($0) == "AXButton" && desc($0) == label })
  else { stop("Open Tasks.") }
  // A busy app can time out after opening the editor. Verify the UI before proceeding.
  let opened = AXUIElementPerformAction(add, "AXPress" as CFString)
  guard let input = until(8, { composer() }) else {
    stop("No input after Add (\(opened.rawValue)). No send.")
  }
  report("Opened composer")
  return input
}
func write(_ e: AXUIElement, _ text: String) {
  let result = AXUIElementSetAttributeValue(e, "AXValue" as CFString, text as CFString)
  guard result == .success else { stop("AXValue failed \(result.rawValue)") }
  pause(0.3)
}
func balance() -> String {
  guard let win = settings() else { stop("Leave Settings → Usage → Claude Duet usage open.") }
  // The parent Usage summary can stay stale even after its own Refresh.
  func detail() -> AXUIElement? {
    walk(win).first { role($0) == "AXSheet" && str($0, "AXTitle") == "Claude Duet usage" }
  }
  guard let source = detail() else { stop("Leave Settings → Usage → Claude Duet usage open.") }
  do {
    let sheet = source
    guard
      let button = until(
        5,
        {
          walk(sheet).first {
            role($0) == "AXButton" && desc($0) == "Refresh"
              && (value($0, "AXEnabled") as? Bool) == true
          }
        })
    else { stop("No Duet refresh button.") }
    press(button)
    // The existing value may still be on screen throughout the refresh.
    // Check for a busy cycle before reporting it, especially under Cmd-H.
    func enabled() -> Bool? { value(button, "AXEnabled") as? Bool }
    let deadline = Date().addingTimeInterval(8)
    var busy = false
    while Date() < deadline {
      if enabled() == false { busy = true }
      if busy && enabled() == true { break }
      pause(0.025)
    }
    guard busy, enabled() == true else { stop("Could not confirm Duet refresh cycle.") }
  }
  guard
    let readings = until(
      6,
      {
        let rows = walk(source).filter { role($0) == "AXStaticText" }.map { str($0, "AXValue") }
          .filter { $0.contains(" / $") && $0.contains(" used · Resets ") }
        return rows.count == 1 ? rows : nil
      })
  else { stop("Missing or ambiguous Duet credit.") }
  return readings[0]
}
func account() -> String {
  let buttons = walk(mainWindow()).filter { id($0) == "aibo-account-button" }
  guard buttons.count == 1, !str(buttons[0], "AXValue").isEmpty else { stop("Sign in to Claude Duet.") }
  return Data(SHA256.hash(data: Data(str(buttons[0], "AXValue").utf8))).base64EncodedString()
}
func submit(_ marker: String, _ prompt: String, _ expected: String) {
  let field = openComposer()
  guard let original = value(field, "AXValue") as? String, original.isEmpty else {
    stop("Cannot confirm an empty task field.")
  }

  guard let parent = value(field, "AXParent"),
    CFGetTypeID(parent) == AXUIElementGetTypeID(),
    let panelRef = value(parent as! AXUIElement, "AXParent"),
    CFGetTypeID(panelRef) == AXUIElementGetTypeID()
  else { stop("No composer panel. Verify draft.") }
  let panel = panelRef as! AXUIElement
  write(field, prompt)
  report("Prepared \(marker)")
  // Only the action group after the new-task editor. A reply can also have Send.
  func sendButtons() -> [AXUIElement] {
    let children = list(panel)
    guard let index = children.firstIndex(where: { CFEqual($0, parent) }),
      index + 1 < children.count, role(children[index + 1]) == "AXGroup"
    else { return [] }
    let controls = walk(children[index + 1])
    guard !controls.contains(where: { role($0) == "AXTextArea" }) else { return [] }
    return controls.filter {
      role($0) == "AXButton" && desc($0) == "Send" && (value($0, "AXEnabled") as? Bool) == true
    }
  }
  let buttons: [AXUIElement] =
    until(
      5,
      {
        let matches = sendButtons()
        return matches.isEmpty ? nil : matches
      }) ?? []
  guard
    buttons.count == 1 && account() == expected
      && str(field, "AXValue") == prompt
  else {
    if str(field, "AXValue") == prompt { write(field, "") }
    stop("Unsafe to send. Draft check failed.")
  }
  report("Sending once. Check Duet for \(marker) if interrupted.")
  guard account() == expected && str(field, "AXValue") == prompt else {
    stop("Stopped before Send. Verify draft.")
  }
  let confirmed = sendButtons()
  guard confirmed.count == 1 && CFEqual(confirmed[0], buttons[0]) else {
    stop("Send control changed. No submission.")
  }
  // AX can time out even when Duet accepted the task. Never retry a send.
  let result = AXUIElementPerformAction(confirmed[0], "AXPress" as CFString)
  report(
    result == .success
      ? "Send pressed" : "Uncertain send (\(result.rawValue)). Checking existing task only.")
}
func watch(_ marker: String) {
  guard marker.range(of: "^RLN-[A-F0-9]{8}$", options: .regularExpression) != nil else {
    stop("Invalid marker.")
  }
  let start = Date()
  let end = start.addingTimeInterval(86400)
  var previous = ""
  var nextRefresh = start.addingTimeInterval(45)
  while Date() < end {
    let window = mainWindow()
    guard account() == identity else { stop("Account changed. Check task in Duet.") }
    let elements = walk(window)
    if elements.contains(where: { role($0) == "AXButton" && desc($0) == "Start All" })
      && elements.contains(where: { desc($0).contains(marker) }) {
      stop("Duet proposed multiple tasks. Review them in Duet before retrying.")
    }
    let rows = elements.filter {
      role($0) == "AXButton" && desc($0).hasPrefix(marker + " ")
        && (id($0) == "AppKitAiboTasksTable.native"
          || str($0, "AXHelp") == "Opens the task’s page.")
    }
    guard rows.count <= 1 else { stop("Ambiguous task.") }
    if let row = rows.first {
      let summary = str(row, "AXValue")
      let state =
        ["Working on it", "Ready for review", "Done", "Needs input", "Failed", "Paused"].first {
          summary.hasPrefix($0)
        } ?? "Listed"
      if state != previous {
        report(marker + " " + state)
        previous = state
      }
      if ["Needs input", "Failed", "Paused"].contains(state) { stop("Review task in Duet.") }
      if ["Ready for review", "Done"].contains(state) {
        report(summary)
        return
      }
      if state == "Working on it" && app.isHidden && Date() >= nextRefresh {
        // A hidden Tasks list can lag behind the answer in the conversation.
        // Reselect only its sidebar button. Only the row can confirm completion.
        nextRefresh = Date().addingTimeInterval(90)
        let tabs = elements.filter {
          role($0) == "AXButton" && (desc($0) == "Tasks" || desc($0).hasPrefix("Tasks, "))
            && id($0) != "AppKitAiboTasksTable.native"
        }
        if tabs.count == 1 && app.isHidden && !app.isActive {
          let result = AXUIElementPerformAction(tabs[0], "AXPress" as CFString)
          report("\(marker) Tasks refresh AXPress=\(result.rawValue)")
        }
      }
    }
    if previous.isEmpty && Date().timeIntervalSince(start) > 120 { break }
    pause(3)
  }
  stop("No verified completion. Check Duet before retrying " + marker)
}

// Keep the composer and refresh actions mutually exclusive. Release this
// short lock before monitoring so normal usage polling can continue.
func withControls<T>(_ body: () -> T) -> T {
  let fd = open(NSTemporaryDirectory() + "redline-duet-controls.lock", O_CREAT | O_RDWR | O_NOFOLLOW, 0o600)
  guard fd >= 0 else { stop("Cannot lock Duet controls.") }
  defer { close(fd) }
  let deadline = Date().addingTimeInterval(6)
  while flock(fd, LOCK_EX | LOCK_NB) != 0 {
    if Date() >= deadline { stop("Duet controls busy. Wait for the next refresh.") }
    pause(0.1)
  }
  return body()
}

let args = Array(CommandLine.arguments.dropFirst())
guard walk(mainWindow()).contains(where: { desc($0) == label }) else {
  stop("Leave the Duet main window open on Tasks.")
}
let identity = account()
switch args.first {
case "watch" where args.count == 2: watch(args[1])
case "usage":
  let reading = withControls { balance() }
  guard account() == identity else { stop("Duet account changed.") }
  print(identity)
  print(reading)
case "run" where args.count == 3:
  guard identity == args[1] else { stop("Duet account changed.") }
  guard let body = String(data: FileHandle.standardInput.readDataToEndOfFile(), encoding: .utf8),
    !body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { stop("Missing prompt.") }
  let marker = args[2]
  let lock = open(NSTemporaryDirectory() + "redline-duet.lock", O_CREAT | O_RDWR | O_NOFOLLOW, 0o600)
  guard lock >= 0, flock(lock, LOCK_EX | LOCK_NB) == 0 else { stop("Another Duet run is active.") }
  defer { close(lock) }
  guard !walk(mainWindow()).contains(where: { desc($0).hasPrefix(marker) }) else {
    stop("Task already exists. Check Duet for " + marker)
  }
  withControls {
    guard account() == identity else { stop("Duet account changed.") }
    submit(marker, marker + " " + body, identity)
  }
  watch(marker)
default: stop("Expected usage or run.")
}
