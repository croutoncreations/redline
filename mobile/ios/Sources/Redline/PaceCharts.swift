import SwiftUI
import RedlineMobileKit

/// The classic layout's bar: solid allowance, a separate hatched gap, then an
/// outlined pace notch. Do not paint spare capacity as ordinary solid fill.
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
