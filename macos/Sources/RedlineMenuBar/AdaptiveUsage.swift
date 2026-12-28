import RedlineKit
import SwiftUI

enum UsageLayout {
    case gauges, bars, grid

    init(count: Int) {
        self = count > 2 ? .grid : count == 2 ? .bars : .gauges
    }
}

private enum Ink {
    static let mint = Color(red: 0.45, green: 0.85, blue: 0.64)
    static let amber = Color(red: 0.94, green: 0.74, blue: 0.38)
    static let coral = Color(red: 1, green: 0.44, blue: 0.42)
    static let aqua = Color(red: 0.38, green: 0.79, blue: 0.82)

    static func level(_ percent: Int) -> Color {
        percent < 15 ? coral : percent < 35 ? amber : mint
    }
}

/// The same percentage paths drive the linear and circular variants.
struct UsageTrack: View {
    let meter: TrayMeter
    var bar = false
    var width: CGFloat = 7

    var body: some View {
        Canvas(rendersAsynchronously: false) { context, size in
            let center = CGPoint(x: size.width / 2, y: size.height / 2)
            let radius = max(0, (size.width - width - 3) / 2)
            func draw(_ start: Int, _ end: Int, _ color: Color, striped: Bool = false) {
                guard end > start else { return }
                var path = Path()
                if bar {
                    path.move(to: CGPoint(x: size.width * CGFloat(start) / 100, y: center.y))
                    path.addLine(to: CGPoint(x: size.width * CGFloat(end) / 100, y: center.y))
                } else {
                    path.addArc(center: center, radius: radius, startAngle: .degrees(Double(start) * 3.6 - 90),
                                endAngle: .degrees(Double(end) * 3.6 - 90), clockwise: false)
                }
                context.stroke(path, with: .color(color), style: StrokeStyle(lineWidth: width, dash: striped ? [2, 2] : []))
            }
            draw(0, 100, .primary.opacity(0.14))
            guard let left = meter.percent else { return }
            let gap = meter.gap ?? 0
            draw(0, gap >= 15 ? left - gap : left, Ink.level(left))
            guard let mark = meter.mark else { return }
            if gap >= 15 { draw(mark, left, Ink.aqua, striped: true) }
            if gap < -5 { draw(left, mark, Ink.coral, striped: true) }
            let angle = Double(mark) * .pi / 50
            func point(_ r: CGFloat) -> CGPoint {
                if bar { return CGPoint(x: size.width * CGFloat(mark) / 100, y: center.y + r - radius) }
                return CGPoint(x: center.x + sin(angle) * r, y: center.y - cos(angle) * r)
            }
            var notch = Path()
            notch.move(to: point(radius - width / 2 - 1))
            notch.addLine(to: point(radius + width / 2 + 1))
            context.stroke(notch, with: .color(.primary), lineWidth: 2)
        }
        .accessibilityHidden(true)
    }
}

struct UsageTile: View {
    let account: ProviderSummary
    let layout: UsageLayout
    let row: AccountTrayRow
    let long: TrayMeter
    let short: TrayMeter
    let badge: TrayResetBadge?
    @State private var hovering = false

    init(_ account: ProviderSummary, layout: UsageLayout, now: Date) {
        self.account = account
        self.layout = layout
        let row = AccountTrayRow(account: account, now: now)
        self.row = row
        long = TrayMeter(row.weekly, account.snapshot?.weekly, label: account.accountWindowLabel, period: 604800, now: now)
        short = TrayMeter(row.session, account.snapshot?.short, label: "5-hour", period: 18000, now: now)
        badge = TrayResetBadge(account.snapshot, status: row.status, now: now)
    }

    private var ringProvider: String { account.provider.lowercased() == "cursor" ? "grok" : account.provider }
    private var ringName: String { ringProvider == "grok" ? "Grok" : account.displayName }
    private var compact: Bool { layout == .grid }
    private var state: (String, Color) {
        if row.paused && row.status == .stale { return ("Paused · stale", .orange) }
        if row.status.needsAttention { return (row.status == .error ? "Unavailable" : row.status.word, .orange) }
        if row.paused { return ("Paused", .secondary) }
        if let lowest = [long.percent, short.percent].compactMap({ $0 }).min(), lowest < 15 {
            return lowest == 0 ? ("Depleted", .red) : ("Low", .orange)
        }
        if row.compactState == "No scheduler decision yet" { return ("Monitoring", .secondary) }
        return (row.compactState, row.dispatching ? .green : .secondary)
    }

    private var status: some View {
        HStack(spacing: 4) {
            Circle().fill(state.1).frame(width: 6, height: 6)
            Text(state.0).font(.system(size: 11, weight: .medium))
        }.lineLimit(1).fixedSize(horizontal: true, vertical: false)
    }

    private func number(_ meter: TrayMeter, size: CGFloat) -> some View {
        Text(meter.window.outOfDate ? "—" : meter.window.value)
            .font(.system(size: size, weight: .semibold, design: .rounded))
            .foregroundStyle((meter.percent ?? 100) < 35 ? Ink.level(meter.percent ?? 100) : Color.primary)
            .monospacedDigit()
    }

    private func gauge(_ meter: TrayMeter) -> some View {
        VStack(spacing: 5) {
            ZStack {
                UsageTrack(meter: meter, width: 10)
                VStack(spacing: 1) {
                    number(meter, size: 29)
                    Text(meter.label).foregroundStyle(.secondary)
                }
            }.frame(width: 126, height: 126)
            let gap = meter.gap ?? 0
            let pace = meter.pace == "On pace" ? "On pace · " + meter.signedGap + " pts" : meter.pace
            Text(pace).foregroundStyle(gap >= 15 ? Color.teal : gap < -5 ? .red : .primary)
            let reset = meter.window.reset
            Text(meter.window.outOfDate ? "Last reading" :
                    meter.percent == nil || reset == "first use" || reset.isEmpty ? reset : "Resets in " + reset)
                .foregroundStyle(.secondary)
        }.frame(maxWidth: .infinity)
    }

    private func line(_ meter: TrayMeter) -> some View {
        HStack(spacing: 5) {
            Text(meter.label).frame(width: 52, alignment: .leading)
            number(meter, size: 13).frame(width: 40)
            UsageTrack(meter: meter, bar: true).frame(height: 12)
            Text(meter.resetText).frame(width: 72, alignment: .trailing)
            paceNumber(meter).frame(width: 32, alignment: .trailing)
        }.foregroundStyle(.secondary)
    }

    private func paceNumber(_ meter: TrayMeter) -> some View {
        let gap = meter.gap ?? 0
        return Text(meter.signedGap)
            .font(.system(size: 11, weight: .semibold, design: .monospaced))
            .foregroundStyle(gap >= 15 ? Color.teal : gap < -5 ? .red : .secondary)
            .help("Percentage points relative to even pace")
    }

    private func resetRow(_ label: String, _ meter: TrayMeter) -> some View {
        HStack(spacing: 3) {
            Text(label).fontWeight(.semibold).foregroundStyle(.secondary).frame(width: 18, alignment: .leading)
            Text(meter.resetText).monospacedDigit().minimumScaleFactor(0.88)
            Spacer(minLength: 0)
            if meter.gap != nil { paceNumber(meter) }
        }
    }

    private var resetFooter: some View {
        VStack(spacing: 2) {
            Divider().padding(.bottom, 2)
            HStack {
                Text("Resets in")
                Spacer()
                Text("Pace")
            }.font(.system(size: 10, weight: .medium)).foregroundStyle(.secondary)
            resetRow(long.label == "Monthly" ? "Mo" : "Wk", long)
            if row.showsSession { resetRow("5h", short) }
        }
    }

    @ViewBuilder private var balance: some View {
        if let badge {
            let noun = badge.count == 1 ? "banked reset" : "banked resets"
            let suffix = badge.stale ? "last known" : badge.soon ? "· " + (badge.expiry ?? "") : "banked"
            HStack(spacing: 4) {
                Image(systemName: "arrow.counterclockwise")
                Text("\(badge.count) " + (compact ? suffix : noun))
                if !compact {
                    Spacer()
                    if badge.stale { Text("Last known") }
                    else if let expiry = badge.expiry {
                        Text((badge.count == 1 ? "Expires in " : "Next expires in ") + expiry)
                    }
                }
            }
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(badge.soon ? Color.orange : .secondary)
            .padding(.horizontal, 6).padding(.vertical, 3)
            .background((badge.soon ? Color.orange : .secondary).opacity(0.13), in: RoundedRectangle(cornerRadius: 6))
        }
    }

    var body: some View {
        VStack(spacing: compact ? 4 : 10) {
            HStack(spacing: 5) {
                Image(nsImage: ProviderArtwork.image(for: ringProvider, template: ringProvider != "claude", size: 16))
                    .resizable().frame(width: 16, height: 16)
                Text(row.title).font(.system(size: compact ? 12 : 14, weight: .semibold))
                    .truncationMode(.middle).layoutPriority(1)
                if !compact {
                    Text([ringName, row.plan].compactMap { $0 }.joined(separator: " · ")).foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                    status
                }
            }
            switch layout {
            case .gauges:
                HStack {
                    gauge(long)
                    if row.showsSession {
                        Divider().frame(height: 142)
                        gauge(short)
                    }
                }
            case .bars:
                line(long)
                if row.showsSession { line(short) }
            case .grid:
                ZStack {
                    UsageTrack(meter: long)
                    if row.showsSession { UsageTrack(meter: short).padding(10) }
                    VStack(spacing: 0) {
                        number(long, size: 17)
                        if row.showsSession {
                            number(short, size: 11)
                        } else {
                            Text(long.label).font(.system(size: 10)).foregroundStyle(.secondary)
                        }
                    }
                }.frame(width: 88, height: 88)
                status
            }
            if compact {
                ZStack {
                    Color.clear
                    balance
                }.frame(height: 19)
                resetFooter
            } else {
                balance
            }
        }
        .font(.system(size: 11))
        .lineLimit(1)
        .padding(compact ? 8 : 12)
        .frame(maxWidth: .infinity)
        .background(Color.primary.opacity(hovering ? 0.105 : 0.05), in: RoundedRectangle(cornerRadius: 12))
        .overlay(RoundedRectangle(cornerRadius: 12).stroke(Color.primary.opacity(0.1)))
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
        .help(row.spoken + " Pace is the difference from even spend in percentage points.")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([ringName, row.spoken, long.gap == nil ? "" : long.label + " pace " + long.signedGap + " points", short.gap == nil ? "" : "5-hour pace " + short.signedGap + " points"].filter { !$0.isEmpty }.joined(separator: ". "))
    }
}

struct UsageKey: View {
    private func stripes(_ tint: Color) -> some View {
        HStack(spacing: 2) {
            ForEach(0..<3) { _ in Rectangle().fill(tint).frame(width: 2, height: 8) }
        }.rotationEffect(.degrees(20))
    }

    var body: some View {
        HStack(spacing: 5) {
            Rectangle().frame(width: 2, height: 10)
            Text("Even pace")
            stripes(.teal)
            Text("Spare")
            stripes(.red)
            Text("Behind pace")
            Image(systemName: "arrow.counterclockwise")
            Text("Banked resets")
        }.font(.system(size: 10)).foregroundStyle(.secondary).frame(maxWidth: .infinity)
    }
}
