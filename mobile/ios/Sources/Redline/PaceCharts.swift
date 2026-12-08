import SwiftUI
import RedlineMobileKit

/// Android's shared scale: solid allowance, a separate hatched gap, then an
/// outlined pace notch. Do not paint spare capacity as ordinary solid fill.
struct PaceArc: View {
    let remaining: Int?
    let elapsed: Int?
    let stale: Bool
    let color: Color
    let strokeWidth: CGFloat
    var body: some View {
        Canvas { context, size in
            let radius = max(0, min(size.width, size.height) / 2 - strokeWidth / 2 - 5)
            let center = CGPoint(x: size.width / 2, y: size.height / 2)
            func arc(_ from: Int, _ to: Int) -> Path {
                Path { $0.addArc(center: center, radius: radius, startAngle: .degrees(Double(from) * 3.6 - 90), endAngle: .degrees(Double(to) * 3.6 - 90), clockwise: false) }
            }
            context.stroke(arc(0, 100), with: .color(Palette.track), style: StrokeStyle(lineWidth: strokeWidth, dash: remaining == nil ? [2, 5] : []))
            guard let remaining else { return }
            let segments = PaceSegments(remaining: remaining, elapsed: elapsed, known: !stale)
            context.stroke(arc(0, segments.solidEnd), with: .color(stale ? .gray.opacity(0.55) : color), style: StrokeStyle(lineWidth: strokeWidth, dash: stale ? [3, 3] : []))
            if let range = segments.hatched {
                let tint = Palette.pace(segments.gap)
                context.stroke(arc(range.lowerBound, range.upperBound), with: .color(tint.opacity(0.22)), lineWidth: strokeWidth)
                context.stroke(arc(range.lowerBound, range.upperBound), with: .color(tint), style: StrokeStyle(lineWidth: strokeWidth, dash: [2, 3]))
            }
            if let pace = segments.pace {
                let angle = Double(pace) * .pi / 50 - .pi / 2
                let reach = strokeWidth / 2 + 3
                let notch = Path { path in
                    path.move(to: CGPoint(x: center.x + cos(angle) * (radius - reach), y: center.y + sin(angle) * (radius - reach)))
                    path.addLine(to: CGPoint(x: center.x + cos(angle) * (radius + reach), y: center.y + sin(angle) * (radius + reach)))
                }
                context.stroke(notch, with: .color(Palette.background), lineWidth: 6)
                context.stroke(notch, with: .color(.white), lineWidth: 3)
            }
        }.accessibilityHidden(true)
    }
}

struct PaceBar: View {
    let segments: PaceSegments
    let stale: Bool
    let marks: [Int]
    var body: some View {
        Canvas { context, size in
            let top: CGFloat = 8, height: CGFloat = 12
            func x(_ percent: Int) -> CGFloat { size.width * CGFloat(percent) / 100 }
            func rectangle(_ from: Int, _ to: Int) -> CGRect { CGRect(x: x(from), y: top, width: max(0, x(to) - x(from)), height: height) }
            context.fill(Path(roundedRect: rectangle(0, 100), cornerRadius: 3), with: .color(Palette.track))
            context.fill(Path(rectangle(0, segments.solidEnd)), with: .color(stale ? .gray : Palette.allowance(segments.remaining)))
            if let range = segments.hatched {
                let tint = Palette.pace(segments.gap)
                context.fill(Path(rectangle(range.lowerBound, range.upperBound)), with: .color(tint.opacity(0.22)))
                var hatch = context
                hatch.clip(to: Path(rectangle(range.lowerBound, range.upperBound)))
                var strokes = Path()
                for offset in stride(from: x(range.lowerBound) - height, through: x(range.upperBound) + height, by: 7) {
                    strokes.move(to: CGPoint(x: offset, y: top + height))
                    strokes.addLine(to: CGPoint(x: offset + height, y: top))
                }
                hatch.stroke(strokes, with: .color(tint), lineWidth: 2.5)
            }
            if !stale {
                for mark in marks {
                    let point = min(size.width - 2, max(2, x(min(100, max(0, mark)))))
                    let line = Path { p in p.move(to: CGPoint(x: point, y: top + height)); p.addLine(to: CGPoint(x: point, y: size.height)) }
                    context.stroke(line, with: .color(Palette.background), lineWidth: 5)
                    context.stroke(line, with: .color(Palette.red), lineWidth: 2.5)
                }
            }
            if let pace = segments.pace {
                // Keep 0% and 100% notches fully visible at the edges.
                let point = min(size.width - 3, max(3, x(pace)))
                let line = Path { p in p.move(to: CGPoint(x: point, y: 2)); p.addLine(to: CGPoint(x: point, y: top + height + 3)) }
                context.stroke(line, with: .color(Palette.background), lineWidth: 7)
                context.stroke(line, with: .color(.white), lineWidth: 3)
                let head = CGRect(x: point - 3.5, y: 0, width: 7, height: 5)
                context.fill(Path(roundedRect: head.insetBy(dx: -1, dy: -1), cornerRadius: 2), with: .color(Palette.background))
                context.fill(Path(roundedRect: head, cornerRadius: 1), with: .color(.white))
            }
        }.frame(height: 28).accessibilityHidden(true)
    }
}

struct PaceLegend: View {
    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Label("White tick: even pace", systemImage: "line.diagonal")
            Text("Cyan hatching: spare · Red hatching: behind")
        }.font(.caption).foregroundStyle(.secondary)
    }
}
