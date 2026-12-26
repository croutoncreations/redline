import RedlineKit
import SwiftUI

extension View {
    /// The list's own highlight replaces the system focus ring.
    @ViewBuilder func focusEffectDisabledIfAvailable() -> some View {
        if #available(macOS 14.0, *) { self.focusEffectDisabled() } else { self }
    }

    /// Return and Space toggle the highlighted row on macOS 14+ (on 13 a
    /// hidden Return shortcut does it).
    @ViewBuilder func onKeyPressIfAvailable(_ action: @escaping () -> Void) -> some View {
        if #available(macOS 14.0, *) {
            self.onKeyPress(keys: [.return, .space]) { _ in
                action()
                return .handled
            }
        } else {
            self
        }
    }
}

struct AccountTrayDetailView: View {
    let row: AccountTrayRow
    let pausing: Bool
    let setPaused: (Bool) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Divider().padding(.bottom, 3)
            HStack {
                // The full name, which the compact row may shorten.
                Text(row.title)
                    .font(.system(size: 11, weight: .semibold))
                    .fixedSize(horizontal: false, vertical: true)
                Spacer()
                Button {
                    setPaused(!row.paused)
                } label: {
                    if pausing {
                        ProgressView().controlSize(.mini)
                    } else {
                        Label(row.paused ? "Resume scheduling" : "Pause scheduling",
                              systemImage: row.paused ? "play.fill" : "pause.fill")
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .disabled(pausing)
                .padding(.top, 3)
                .accessibilityLabel("\(row.paused ? "Resume" : "Pause") scheduling for \(row.title)")
            }
            ForEach(Array(row.details.enumerated()), id: \.offset) { _, detail in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(detail.label)
                        .font(.system(size: 10))
                        .foregroundStyle(.secondary)
                        .frame(width: 84, alignment: .leading)
                    Text(detail.value)
                        .font(.system(size: 10, design: detail.label == "Account" ? .monospaced : .default))
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                    Spacer(minLength: 0)
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(detail.label): \(AccountTrayRow.spoken(detail.value))")
            }
        }
        .padding(.horizontal, 10)
        .padding(.bottom, 9)
    }
}
