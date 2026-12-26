import SwiftUI

struct PrivacyPolicyLink: View {
    var body: some View {
        Link("Privacy policy", destination: URL(string: "https://croutonhq.com/redline/privacy")!)
            .accessibilityIdentifier("privacy-policy")
    }
}
