import Foundation
import Testing
@testable import RedlineKit

@Test func providerRecoveryRecognizesAuthenticationFailuresWithoutMislabelingOutages() {
    #expect(ProviderRecovery.isAuthenticationError("Claude credentials are invalid"))
    #expect(ProviderRecovery.isAuthenticationError("HTTP 401 unauthorized"))
    #expect(!ProviderRecovery.isAuthenticationError("Usage request failed (HTTP 502). Try again later."))
    #expect(!ProviderRecovery.isAuthenticationError(nil))
}

@Test func providerRecoveryUsesSupportedCLIAuthenticationCommands() {
    #expect(ProviderRecovery.loginCommand(for: "claude") == "claude auth login")
    #expect(ProviderRecovery.loginCommand(for: "codex") == "codex login")
    #expect(ProviderRecovery.loginCommand(for: "hermes") == nil)
}

@Test func linkedResultTextDetectsBareWebLinks() {
    let text = LinkedResultText.make(
        "Draft PR opened: https://github.com/croutoncreations/redline/pull/12"
    )
    let links = text.runs.compactMap(\.link)
    #expect(links == [URL(string: "https://github.com/croutoncreations/redline/pull/12")!])
}

// Summaries are written by the agent, so only web addresses may be clickable,
// as in the web dashboard. Any other scheme would open an app or a local file.
@Test func linkedResultTextLeavesNonWebLinksAsPlainText() {
    let text = LinkedResultText.make(
        "See shortcuts://run-shortcut?name=x and file:///Applications/Calculator.app "
            + "or vscode://file/tmp/x, mail someone@example.com, then http://example.com/ok"
    )
    let links = text.runs.compactMap(\.link)
    #expect(links == [URL(string: "http://example.com/ok")!])
}

@Test func runArtifactsOnlyOpenWebAddresses() throws {
    func webURL(_ url: String) throws -> URL? {
        let json = try JSONSerialization.data(withJSONObject: ["type": "link", "label": "Link", "url": url])
        return try JSONDecoder().decode(RunArtifactSummary.self, from: json).webURL
    }
    #expect(try webURL("https://github.com/o/r/pull/1") == URL(string: "https://github.com/o/r/pull/1"))
    #expect(try webURL("HTTP://example.com") == URL(string: "HTTP://example.com"))
    for unsafe in ["shortcuts://run-shortcut?name=x", "file:///tmp/x.command", "mailto:a@example.com", "example.com", ""] {
        #expect(try webURL(unsafe) == nil, "\(unsafe)")
    }
}
