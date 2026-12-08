import SwiftUI
import RedlineMobileKit

enum Palette {
    // Match Android Theme.kt: healthy allowance and spare capacity are distinct.
    static let background = Color(red: 13/255, green: 15/255, blue: 18/255)
    static let panel = Color(red: 21/255, green: 25/255, blue: 29/255)
    static let line = Color(red: 42/255, green: 48/255, blue: 54/255)
    static let track = Color(red: 36/255, green: 42/255, blue: 48/255)
    static let red = Color(red: 240/255, green: 82/255, blue: 77/255)
    static let good = Color(red: 114/255, green: 217/255, blue: 164/255)
    static let spare = Color(red: 98/255, green: 201/255, blue: 208/255)
    static let amber = Color(red: 239/255, green: 189/255, blue: 98/255)
    // Efficiency (Android Theme.kt): usage split and allowance lost at reset.
    static let usedByYou = Color(red: 93/255, green: 143/255, blue: 191/255)
    static let usedByYouText = Color(red: 142/255, green: 197/255, blue: 255/255)
    static let usedTotal = Color(red: 125/255, green: 135/255, blue: 144/255)
    static let lostText = Color(red: 255/255, green: 139/255, blue: 134/255)
    static let lostHatch = Color(red: 168/255, green: 50/255, blue: 47/255)
    static let muted = Color(red: 145/255, green: 152/255, blue: 158/255)
    static let heroTop = Color(red: 22/255, green: 36/255, blue: 30/255)
    static let heroBottom = Color(red: 20/255, green: 26/255, blue: 23/255)
    static let heroLine = Color(red: 43/255, green: 74/255, blue: 59/255)
    static func allowance(_ percent: Int?) -> Color {
        guard let percent else { return .secondary }
        return percent < 15 ? red : percent < 35 ? amber : good
    }
    static func pace(_ gap: PaceGap) -> Color {
        switch gap { case .behind: red; case .spare: spare; default: .secondary }
    }
}

struct Panel<Content: View>: View {
    @ViewBuilder let content: Content
    var body: some View {
        content.padding(16).frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.panel, in: RoundedRectangle(cornerRadius: 20))
            .overlay(RoundedRectangle(cornerRadius: 20).stroke(Palette.line, lineWidth: 1))
    }
}

struct ErrorNotice: View {
    let message: String
    let retry: () -> Void
    var body: some View {
        Panel {
            VStack(alignment: .leading, spacing: 10) {
                Label(message, systemImage: "wifi.exclamationmark").font(.subheadline).foregroundStyle(Palette.amber)
                Button("Try again", action: retry).buttonStyle(.bordered)
            }
        }
    }
}

struct RingView: View {
    let remaining: Int?
    let elapsed: Int?
    var inner: Int?
    var innerElapsed: Int?
    var stale = false
    var label = "Wk"
    var isCredits = false
    var body: some View {
        GeometryReader { geometry in
            let side = min(geometry.size.width, geometry.size.height)
            ZStack {
                ring(remaining, elapsed: elapsed, color: Palette.allowance(remaining), width: 9)
                if let inner {
                    ring(inner, elapsed: innerElapsed, color: Palette.allowance(inner), width: 6).padding(side * 0.12)
                }
                VStack(spacing: 2) {
                    if isCredits { Text("API").font(.system(.title2, design: .rounded, weight: .bold)) }
                    else {
                        Text(remaining.map { "\($0)%" } ?? "—")
                            .font(.system(.title, design: .rounded, weight: .bold)).minimumScaleFactor(0.6).lineLimit(1)
                    }
                    Text(stale ? "last known" : isCredits ? "credits" : label).font(.caption2).foregroundStyle(.secondary)
                    if let inner { Text("\(inner)% · 5h").font(.caption2).foregroundStyle(Palette.allowance(inner)) }
                }.padding(side * 0.22)
            }.opacity(stale ? 0.48 : 1)
        }.aspectRatio(1, contentMode: .fit).accessibilityHidden(true)
    }
    private func ring(_ value: Int?, elapsed: Int?, color: Color, width: CGFloat) -> some View {
        PaceArc(remaining: value, elapsed: elapsed, stale: stale, color: color, strokeWidth: width)
    }

}

struct UsageMeter: View {
    let label: String
    let percent: Int
    var elapsed: Int?
    var stale = false
    var marks: [Int] = []
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(label).font(.subheadline)
                Spacer()
                Text("\(stale ? "Was " : "")\(percent)%").font(.subheadline.monospacedDigit().weight(.semibold))
            }
            let segments = PaceSegments(remaining: percent, elapsed: elapsed, known: !stale)
            PaceBar(segments: segments, stale: stale, marks: marks)
            HStack {
                Text("\(100 - segments.remaining)% used")
                Spacer()
                if let pace = segments.pace { Text("Even pace: \(pace)% left") }
            }.font(.caption).foregroundStyle(.secondary)
            if !stale { Text(segments.gap.label).font(.caption).foregroundStyle(Palette.pace(segments.gap)) }
        }.accessibilityElement(children: .combine)
    }
}
