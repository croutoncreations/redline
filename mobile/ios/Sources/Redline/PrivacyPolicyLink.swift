import SwiftUI

struct PrivacyPolicyLink: View {
    var body: some View {
        Link("Privacy policy", destination: URL(string: "https://croutoncreations.com/privacy/redline")!)
            .accessibilityIdentifier("privacy-policy")
    }
}
