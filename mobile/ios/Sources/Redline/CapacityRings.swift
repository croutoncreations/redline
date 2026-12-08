import SwiftUI
import RedlineMobileKit

// Drawing and small pieces of the ring-tile capacity layout, ported from
// Android's CapacityRings.kt. Outer ring: weekly (or monthly) allowance; inner
// ring: the 5-hour window. A white notch marks an even spend, and the gap to it
// is hatched red when behind pace and teal when there is spare capacity.

extension DynamicTypeSize {
    /// The text size relative to the default, like Android's fontScale.
    var fontScale: Double {
        switch self {
        case .xSmall: 0.82
        case .small: 0.88
        case .medium: 0.94
        case .large: 1
        case .xLarge: 1.12
        case .xxLarge: 1.24
        case .xxxLarge: 1.35
        case .accessibility1: 1.65
        case .accessibility2: 1.94
        case .accessibility3: 2.35
        case .accessibility4: 2.76
        default: 3.12
        }
    }
}

/// A fixed point size that still follows Dynamic Type, like Android's sp.
private struct ScaledFont: ViewModifier {
    @ScaledMetric private var size: CGFloat
    let weight: Font.Weight
    let design: Font.Design
    init(size: CGFloat, weight: Font.Weight, design: Font.Design) {
        _size = ScaledMetric(wrappedValue: size, relativeTo: .body); self.weight = weight; self.design = design
    }
    func body(content: Content) -> some View { content.font(.system(size: size, weight: weight, design: design)) }
}

extension View {
    func scaledFont(_ size: CGFloat, _ weight: Font.Weight = .regular, design: Font.Design = .default) -> some View {
        modifier(ScaledFont(size: size, weight: weight, design: design))
    }
}

struct Eyebrow: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View { Text(text.uppercased()).scaledFont(10, .semibold).tracking(1.4).foregroundStyle(Palette.textMuted) }
}

// MARK: Ring drawing

private let trackColor = Palette.track

private func arc(_ center: CGPoint, _ radius: CGFloat, _ from: Double, _ to: Double) -> Path {
    Path { $0.addArc(center: center, radius: radius, startAngle: .degrees(-90 + from * 3.6), endAngle: .degrees(-90 + to * 3.6), clockwise: false) }
}

private func strokeArc(_ context: GraphicsContext, _ center: CGPoint, _ radius: CGFloat, _ stroke: CGFloat, _ from: Double, _ to: Double, _ color: Color, dash: [CGFloat] = []) {
    guard to > from else { return }
    context.stroke(arc(center, radius, from, min(100, to)), with: .color(color), style: StrokeStyle(lineWidth: stroke, lineCap: .butt, dash: dash))
}

func drawTrack(_ context: GraphicsContext, _ center: CGPoint, _ radius: CGFloat, _ stroke: CGFloat) {
    context.stroke(arc(center, radius, 0, 100), with: .color(trackColor), lineWidth: stroke)
}

/// A window whose allowance is not reported: a dotted circle, never an empty track that reads as "used up".
func drawDottedRing(_ context: GraphicsContext, _ center: CGPoint, _ radius: CGFloat) {
    context.stroke(arc(center, radius, 0, 100), with: .color(Palette.textMuted.opacity(0.55)), style: StrokeStyle(lineWidth: 2, lineCap: .round, dash: [0.1, 6]))
}

/// One window as an arc of what is left, clockwise from the top, plus the pace gap
/// and the notch. Behind: the stretch from the fill's end up to the notch is hatched
/// red. Spare: the fill stops at the notch and the rest is hatched teal.
func drawWindowRing(_ context: GraphicsContext, _ window: RingWindow, _ center: CGPoint, _ radius: CGFloat, _ stroke: CGFloat) {
    drawTrack(context, center, radius, stroke)
    let left = Double(window.remainingPercent)
    if window.outOfDate {
        strokeArc(context, center, radius, stroke, 0, left, Palette.textMuted.opacity(0.4), dash: [3, 3])
        return
    }
    let fill = Palette.allowance(window.remainingPercent), pace = Double(window.paceMark)
    switch window.gap {
    case .spare:
        strokeArc(context, center, radius, stroke, 0, pace, fill)
        strokeArc(context, center, radius, stroke, pace, left, Palette.spare.opacity(0.16))
        strokeArc(context, center, radius, stroke, pace, left, Palette.spare.opacity(0.85), dash: [2, 2])
    case .behind(let points):
        strokeArc(context, center, radius, stroke, 0, left, fill)
        strokeArc(context, center, radius, stroke, left, left + Double(points), Palette.red.opacity(0.2))
        strokeArc(context, center, radius, stroke, left, left + Double(points), Palette.red, dash: [2, 2])
    default:
        strokeArc(context, center, radius, stroke, 0, left, fill)
    }
    if window.gap != .unknown {
        let angle = (-90 + pace * 3.6) * .pi / 180, reach = stroke / 2 + 2.5
        let notch = Path { path in
            path.move(to: CGPoint(x: center.x + cos(angle) * (radius - reach), y: center.y + sin(angle) * (radius - reach)))
            path.addLine(to: CGPoint(x: center.x + cos(angle) * (radius + reach), y: center.y + sin(angle) * (radius + reach)))
        }
        context.stroke(notch, with: .color(Palette.background), lineWidth: 5)
        context.stroke(notch, with: .color(Palette.textPrimary), lineWidth: 2.4)
    }
}

/// The ring's numbers grow with the text size up to 1.1x and no further, or they
/// would spill over the rings. Every number is also in the footer and the spoken sentence.
private func ringTextCap(_ typeSize: DynamicTypeSize) -> CGFloat { CGFloat(min(typeSize.fontScale, 1.1)) }

struct AccountRing: View {
    let account: ProviderUsage
    let weekly: RingWindow?
    let session: RingWindow?
    let old: Bool
    let size: CGFloat
    @Environment(\.dynamicTypeSize) private var typeSize
    var body: some View {
        ZStack {
            Canvas { context, canvas in
                let center = CGPoint(x: canvas.width / 2, y: canvas.height / 2)
                let outerStroke = size * 0.085, innerStroke = size * 0.065, between = size * 0.035
                let outer = min(canvas.width, canvas.height) / 2 - outerStroke / 2 - 3
                let inner = outer - outerStroke / 2 - between - innerStroke / 2
                if let credits = account.credits {
                    // One ring: promotional credit left, paced over the grant's life.
                    if let window = creditsWindow(credits, outOfDate: old) { drawWindowRing(context, window, center, outer, outerStroke) }
                    else { drawTrack(context, center, outer, outerStroke) }
                } else if let weekly { drawWindowRing(context, weekly, center, outer, outerStroke) }
                else if account.weeklyNotReported == true { drawDottedRing(context, center, outer) }
                else { drawTrack(context, center, outer, outerStroke) }
                if let session, account.credits == nil { drawWindowRing(context, session, center, inner, innerStroke) }
            }
            centre
        }.frame(width: size, height: size).accessibilityHidden(true)
    }
    @ViewBuilder private var centre: some View {
        let cap = ringTextCap(typeSize)
        let big = size * 0.21 * cap, small = max(9, size * 0.105 * cap)
        VStack(spacing: 0) {
            if let credits = account.credits {
                // The balance is the number that matters: dollars, big. The ring is the share of the grant left.
                let amount = creditsAmount(credits)
                Text(amount).font(.system(size: size * (amount.count > 5 ? 0.16 : 0.19) * cap, weight: .bold))
                    .foregroundStyle(credits.signedOut == true || credits.stale == true || old ? Palette.textMuted : Palette.textPrimary)
                Text(credits.signedOut == true ? "sign in" : credits.stale == true || old ? "last known" : credits.noPromo == true ? "no promo" : "\(credits.remainingPercent)% left")
                    .font(.system(size: small)).foregroundStyle(Palette.textMuted)
            } else {
                if let weekly {
                    if weekly.outOfDate { Text("was").font(.system(size: small)).foregroundStyle(Palette.textMuted) }
                    HStack(alignment: .lastTextBaseline, spacing: 0) {
                        Text("\(weekly.remainingPercent)").font(.system(size: big, weight: .bold))
                            .foregroundStyle(weekly.outOfDate ? Palette.textMuted : weekly.remainingPercent < 35 ? Palette.allowance(weekly.remainingPercent) : Palette.textPrimary)
                        Text("%").font(.system(size: small)).foregroundStyle(Palette.textMuted)
                    }
                } else if account.weeklyNotReported == true {
                    Text("\(account.shortWindowName) —").font(.system(size: size * 0.15 * cap, weight: .semibold)).foregroundStyle(Palette.textMuted)
                } else { Text("—").font(.system(size: big)).foregroundStyle(Palette.textMuted) }
                Text(sessionLine).font(.system(size: small))
                    .foregroundStyle(session.map { !$0.outOfDate && $0.remainingPercent < 35 } == true ? Palette.allowance(session!.remainingPercent) : Palette.textMuted)
            }
        }.lineLimit(1).minimumScaleFactor(0.6).frame(width: size * 0.62)
    }
    private var sessionLine: String {
        guard let session else {
            if account.sessionUnknown == true { return "5h ?" }
            return old || account.needsAttention ? "5h —" : "no 5h"
        }
        return session.notStarted ? "5h 100%" : "5h \(session.remainingPercent)%"
    }
}

/// Up to three concentric rings, outermost first, with the outer meter's number in the middle.
struct GrokRing: View {
    let heading: String
    let windows: [RingWindow]
    let size: CGFloat
    @Environment(\.dynamicTypeSize) private var typeSize
    var body: some View {
        ZStack {
            Canvas { context, canvas in
                let center = CGPoint(x: canvas.width / 2, y: canvas.height / 2)
                let stroke = size * (windows.count > 2 ? 0.045 : windows.count > 1 ? 0.06 : 0.085), gap = size * 0.025
                var radius = min(canvas.width, canvas.height) / 2 - stroke / 2 - 3
                for window in windows.prefix(3) {
                    drawWindowRing(context, window, center, radius, stroke)
                    radius -= stroke + gap
                }
            }
            if let first = windows.first {
                let cap = ringTextCap(typeSize)
                VStack(spacing: 0) {
                    HStack(alignment: .lastTextBaseline, spacing: 0) {
                        Text("\(first.remainingPercent)").font(.system(size: size * 0.19 * cap, weight: .bold))
                            .foregroundStyle(first.outOfDate ? Palette.textMuted : first.remainingPercent < 35 ? Palette.allowance(first.remainingPercent) : Palette.textPrimary)
                        Text("%").font(.system(size: size * 0.095 * cap)).foregroundStyle(Palette.textMuted)
                    }
                    Text(heading.lowercased()).font(.system(size: max(9, size * 0.095 * cap))).foregroundStyle(Palette.textMuted)
                }.lineLimit(1).minimumScaleFactor(0.6).frame(width: size * 0.6)
            }
        }.frame(width: size, height: size)
    }
}

/// ◎ for the outer (weekly) ring, ⊙ for the inner (5-hour) one.
struct WindowGlyph: View {
    let outer: Bool
    var size: CGFloat = 14
    var body: some View {
        Canvas { context, canvas in
            let r = min(canvas.width, canvas.height) / 2, c = CGPoint(x: canvas.width / 2, y: canvas.height / 2)
            func circle(_ radius: CGFloat) -> Path { Path(ellipseIn: CGRect(x: c.x - radius, y: c.y - radius, width: radius * 2, height: radius * 2)) }
            if outer { context.stroke(circle(r - 1.5), with: .color(Palette.textPrimary), lineWidth: 2.5) }
            else {
                context.stroke(circle(r - 1), with: .color(Palette.textMuted), lineWidth: 1)
                context.fill(circle(r * 0.42), with: .color(Palette.textPrimary))
            }
        }.frame(width: size, height: size).accessibilityHidden(true)
    }
}

struct HatchSwatch: View {
    let color: Color
    var body: some View {
        Canvas { context, canvas in
            context.fill(Path(CGRect(origin: .zero, size: canvas)), with: .color(color.opacity(0.2)))
            var line = Path(); line.move(to: CGPoint(x: 0, y: canvas.height / 2)); line.addLine(to: CGPoint(x: canvas.width, y: canvas.height / 2))
            context.stroke(line, with: .color(color), style: StrokeStyle(lineWidth: canvas.height, dash: [2, 2]))
        }.frame(width: 16, height: 8).accessibilityHidden(true)
    }
}

/// ◎ Weekly ⊙ 5-hour | Pace ▥ Behind ▥ Spare.
struct RingLegend: View {
    var body: some View {
        let items = Group {
            HStack(spacing: 4) { WindowGlyph(outer: true, size: 12); legend("Weekly") }
            HStack(spacing: 4) { WindowGlyph(outer: false, size: 12); legend("5-hour") }
            HStack(spacing: 4) { Rectangle().fill(Palette.textPrimary).frame(width: 2, height: 12); legend("Pace") }
            HStack(spacing: 4) { HatchSwatch(color: Palette.red); legend("Behind") }
            HStack(spacing: 4) { HatchSwatch(color: Palette.spare); legend("Spare") }
        }
        ViewThatFits {
            HStack(spacing: 10) { items }
            VStack(alignment: .leading, spacing: 6) { items }
        }
        .frame(maxWidth: .infinity).padding(.vertical, 6)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Key: outer ring weekly, inner ring 5-hour, white notch is even pace, red hatch behind pace, teal hatch spare")
    }
    private func legend(_ text: String) -> some View { Text(text).scaledFont(11).foregroundStyle(Palette.textMuted).fixedSize() }
}

// MARK: Tile pieces

/// The provider's mark, each from its owner's published file (see the note in each SVG),
/// unaltered: Claude (also Claude API credits), OpenAI's Blossom (Codex and OpenAI API
/// credits) and Grok (also Cursor, shown as Grok). A monogram covers any other provider.
struct ProviderMark: View {
    let provider: String
    private var art: String? {
        switch provider.lowercased() {
        case "claude", "anthropic-api-credits": "ProviderClaude"
        // OpenAI publishes no separate Codex mark; Codex wears OpenAI's Blossom.
        case "codex", "openai-api-credits": "ProviderOpenAI"
        case "cursor", "grok": "ProviderGrok"
        default: nil
        }
    }
    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: 7).fill(Palette.line)
            if let art {
                // OpenAI's file carries its clear space inside the artboard, so it is drawn larger.
                Image(art).resizable().scaledToFit().frame(width: art == "ProviderOpenAI" ? 24 : 15, height: art == "ProviderOpenAI" ? 24 : 15)
            } else {
                Text(providerGlyph(provider)).font(.system(size: 11, weight: .bold, design: .monospaced)).foregroundStyle(Palette.textPrimary)
            }
        }.frame(width: 24, height: 24).accessibilityHidden(true)
    }
}

/// Banked resets at a glance: "↺ 2". Amber and outlined when one lapses within a day.
struct ResetChipView: View {
    let chip: ResetChip
    var body: some View {
        let soon = chip.soonSeconds != nil
        HStack(spacing: 3) {
            Text("↺").scaledFont(11, .bold).foregroundStyle(soon ? Palette.amber : Palette.textMuted)
            Text(chip.label).scaledFont(11, .semibold).foregroundStyle(soon ? Palette.amber : Palette.textPrimary)
        }
        .lineLimit(1).fixedSize()
        .padding(.horizontal, 5).padding(.vertical, 2)
        .background(soon ? Palette.amber.opacity(0.18) : Palette.line, in: RoundedRectangle(cornerRadius: 6))
        .overlay { if soon { RoundedRectangle(cornerRadius: 6).stroke(Palette.amber.opacity(0.7), lineWidth: 1) } }
        .accessibilityHidden(true)
    }
}

struct StatusBadge: View {
    let status: TileStatus
    var size: CGFloat = 11
    var body: some View {
        // A narrow tile drops the word rather than showing a lone "…"; the tile's
        // VoiceOver sentence still says the status.
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 5) { glyph; label }
            HStack(spacing: 5) { glyph; label.frame(minWidth: 34, alignment: .leading) }
            glyph
        }
    }
    private var color: Color { Palette.tone(status.tone) }
    @ViewBuilder private var glyph: some View {
        switch status.label {
        case "Paused": Text("❚❚").font(.system(size: 8)).foregroundStyle(color)
        case "Sign in", "Out of date": Text("⚠").scaledFont(size).foregroundStyle(color)
        default:
            Circle().fill(status.tone == .good ? color : .clear).overlay(Circle().stroke(color, lineWidth: 1.5)).frame(width: 7, height: 7)
        }
    }
    private var label: some View {
        Text(status.label).scaledFont(size).foregroundStyle(color).lineLimit(1).truncationMode(.tail)
    }
}

struct TileHeader: View {
    let account: ProviderUsage
    let old: Bool
    let now: Date
    var body: some View {
        HStack(spacing: 5) {
            ProviderMark(provider: account.provider)
            if let chip = resetChip(account, stale: old, now: now) { ResetChipView(chip: chip) }
            Spacer(minLength: 4)
            // The badge yields space (ellipsis) before the reset chip is cut.
            StatusBadge(status: tileStatus(account, stale: old)).layoutPriority(-1)
        }
    }
}

/// The tile's frame: red for a broken session or one nearly out, amber for low. Waiting
/// and paused have their own badge; an amber frame on every waiting account looked on fire.
func tileBorder(_ account: ProviderUsage, old: Bool) -> Color? {
    let lowest = tightestRemaining(account, stale: old)
    if account.needsAttention || tileStatus(account, stale: old).tone == .danger { return Palette.red.opacity(0.55) }
    if let lowest, lowest < 15 { return Palette.red.opacity(0.55) }
    if let lowest, lowest < attentionRemaining { return Palette.amber.opacity(0.35) }
    return nil
}

struct TileFrame<Content: View>: View {
    let border: Color?
    /// Out-of-date and signed-out tiles get a dashed edge: the shape says "not live" before any word does.
    let dashed: Bool
    @ViewBuilder let content: Content
    var body: some View {
        content
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(border == nil ? Palette.panel : Palette.tileAlert, in: RoundedRectangle(cornerRadius: 18))
            .overlay {
                if dashed { RoundedRectangle(cornerRadius: 18).stroke(Palette.textMuted.opacity(0.5), style: StrokeStyle(lineWidth: 1, dash: [5, 4])) }
                else { RoundedRectangle(cornerRadius: 18).stroke(border ?? Palette.line, lineWidth: 1) }
            }
            .contentShape(RoundedRectangle(cornerRadius: 18))
    }
}

struct DetailCard<Content: View>: View {
    var border: Color = Palette.line
    @ViewBuilder let content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 0) { content }
            .padding(16).frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.panel, in: RoundedRectangle(cornerRadius: 18))
            .overlay(RoundedRectangle(cornerRadius: 18).stroke(border, lineWidth: 1))
    }
}

struct KeyValue: View {
    let key: String
    let value: String
    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Text(key).foregroundStyle(Palette.textMuted).fixedSize()
                Spacer(minLength: 0)
                Text(value).foregroundStyle(Palette.textPrimary).multilineTextAlignment(.trailing)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(key).foregroundStyle(Palette.textMuted)
                Text(value).foregroundStyle(Palette.textPrimary)
            }
        }
        .scaledFont(13).padding(.top, 8).accessibilityElement(children: .combine)
    }
}

/// A full-width bar on the shared 0–100 scale, with notch, gap and scheduler marks.
struct DetailMeter: View {
    let label: String
    let window: RingWindow
    /// Scheduler lines: percent and whether armed. Not drawn out of date.
    var marks: [(percent: Int, armed: Bool)] = []
    var resetsAt: String?
    /// true: weekly ring glyph; false: 5-hour glyph; nil: on neither ring (model pools).
    var glyph: Bool?
    var indent = true
    var body: some View {
        let absolute = window.outOfDate || window.notStarted ? "" : formatResetAt(resetsAt)
        let reset = window.outOfDate ? "Last known · out of date"
            : window.notStarted ? "Starts on first use · resets 5h after"
            : window.resetsInSeconds > 0 ? "Resets in \(formatCountdown(window.resetsInSeconds))" + (absolute.isEmpty ? "" : " · \(absolute)")
            : "No reset time reported"
        let gapWords = window.gap != .unknown ? window.gap.words : window.outOfDate ? "" : "pace unknown"
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .firstTextBaseline, spacing: 0) {
                if let glyph { WindowGlyph(outer: glyph).padding(.trailing, 8) }
                else if indent { Color.clear.frame(width: 22, height: 1) }
                Text(label).scaledFont(15).foregroundStyle(Palette.textPrimary).lineLimit(1)
                Spacer(minLength: 6)
                Text((window.outOfDate ? "was " : "") + "\(window.remainingPercent)%").scaledFont(18, .bold)
                    .foregroundStyle(window.outOfDate ? Palette.textMuted : Palette.allowance(window.remainingPercent))
                Text(" left").scaledFont(12).foregroundStyle(Palette.textMuted)
            }
            DetailBar(window: window, marks: marks).padding(.top, 8)
            Text("\(100 - window.remainingPercent)% used").scaledFont(11).foregroundStyle(Palette.textMuted).padding(.top, 4)
            ViewThatFits(in: .horizontal) {
                HStack(alignment: .firstTextBaseline) {
                    Text(reset).foregroundStyle(Palette.textMuted)
                    Spacer(minLength: 6)
                    Text(gapWords.components(separatedBy: " · ")[0]).fontWeight(.medium).foregroundStyle(Palette.gap(window.gap))
                }
                VStack(alignment: .leading, spacing: 2) {
                    Text(reset).foregroundStyle(Palette.textMuted)
                    Text(gapWords.components(separatedBy: " · ")[0]).fontWeight(.medium).foregroundStyle(Palette.gap(window.gap))
                }
            }.scaledFont(12)
            if case .spare = window.gap, let spare = window.gap.words.components(separatedBy: " · ").last {
                Text(spare).scaledFont(11).foregroundStyle(Palette.spare.opacity(0.8)).frame(maxWidth: .infinity, alignment: .trailing)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(windowSentence(label, window) + ". \(reset)")
    }
}

struct DetailBar: View {
    let window: RingWindow
    let marks: [(percent: Int, armed: Bool)]
    var body: some View {
        Canvas { context, size in
            let barHeight: CGFloat = 9, top: CGFloat = 3, mid = top + barHeight / 2
            func x(_ p: Double) -> CGFloat { size.width * p / 100 }
            context.fill(Path(roundedRect: CGRect(x: 0, y: top, width: size.width, height: barHeight), cornerRadius: 2), with: .color(trackColor))
            for q in [25.0, 50, 75] {
                context.stroke(Path { $0.move(to: CGPoint(x: x(q), y: top)); $0.addLine(to: CGPoint(x: x(q), y: top + barHeight)) }, with: .color(Palette.background.opacity(0.6)), lineWidth: 1)
            }
            func segment(_ from: Double, _ to: Double, _ color: Color, dash: Bool = false) {
                guard to > from else { return }
                let to = min(100, to)
                if dash {
                    context.stroke(Path { $0.move(to: CGPoint(x: x(from), y: mid)); $0.addLine(to: CGPoint(x: x(to), y: mid)) }, with: .color(color), style: StrokeStyle(lineWidth: barHeight, dash: [2, 2]))
                } else { context.fill(Path(CGRect(x: x(from), y: top, width: x(to) - x(from), height: barHeight)), with: .color(color)) }
            }
            let left = Double(window.remainingPercent)
            if window.outOfDate { segment(0, left, Palette.textMuted.opacity(0.4)); return }
            let pace = Double(window.paceMark), fill = Palette.allowance(window.remainingPercent)
            switch window.gap {
            case .spare: segment(0, pace, fill); segment(pace, left, Palette.spare.opacity(0.16)); segment(pace, left, Palette.spare.opacity(0.85), dash: true)
            case .behind(let points): segment(0, left, fill); segment(left, left + Double(points), Palette.red.opacity(0.2)); segment(left, left + Double(points), Palette.red, dash: true)
            default: segment(0, left, fill)
            }
            for mark in marks {
                let px = x(Double(min(100, max(0, mark.percent))))
                context.stroke(Path { $0.move(to: CGPoint(x: px, y: top + barHeight)); $0.addLine(to: CGPoint(x: px, y: size.height)) }, with: .color(Palette.red.opacity(mark.armed ? 1 : 0.4)), lineWidth: 2)
            }
            if window.gap != .unknown {
                let px = min(size.width - 2, max(2, x(pace)))
                let line = Path { $0.move(to: CGPoint(x: px, y: 0)); $0.addLine(to: CGPoint(x: px, y: top + barHeight + 3)) }
                context.stroke(line, with: .color(Palette.background), lineWidth: 5)
                context.stroke(line, with: .color(Palette.textPrimary), lineWidth: 2.5)
            }
        }.frame(height: 20).accessibilityHidden(true)
    }
}

/// A meter with no reading: a dotted line, never an empty bar that reads as "used up".
struct MissingMeter: View {
    let label: String
    let note: String
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack { Text(label).foregroundStyle(Palette.textPrimary); Spacer(); Text("—").foregroundStyle(Palette.textMuted) }.scaledFont(15)
            Canvas { context, size in
                context.stroke(Path { $0.move(to: CGPoint(x: 0, y: size.height / 2)); $0.addLine(to: CGPoint(x: size.width, y: size.height / 2)) },
                               with: .color(Palette.textMuted.opacity(0.5)), style: StrokeStyle(lineWidth: 2, lineCap: .round, dash: [0.1, 6]))
            }.frame(height: 8).padding(.top, 4)
            Text(note).scaledFont(12).foregroundStyle(Palette.textMuted)
        }.accessibilityElement(children: .combine)
    }
}

struct PillButtonStyle: ButtonStyle {
    var emphasised = false
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaledFont(14, .semibold).foregroundStyle(emphasised ? Palette.red : Palette.textPrimary)
            .padding(.horizontal, 18).frame(minHeight: 44)
            .background(emphasised ? Palette.accentSoft : .clear, in: Capsule())
            .overlay(Capsule().stroke(emphasised ? Palette.red.opacity(0.6) : Palette.line, lineWidth: 1))
            .opacity(configuration.isPressed ? 0.6 : 1)
    }
}
