import Foundation

/// Shared geometry for bars and rings. The solid allowance and the hatched
/// pace gap must use the same 0–100 scale and Android's tolerance rules.
public struct PaceSegments: Equatable, Sendable {
    public let remaining: Int
    public let pace: Int?
    public let solidEnd: Int
    public let hatched: ClosedRange<Int>?
    public let gap: PaceGap
    public init(remaining: Int, elapsed: Int?, known: Bool = true) {
        self.remaining = min(100, max(0, remaining))
        let elapsed = elapsed.map { min(100, max(0, $0)) }
        gap = PaceGap.calculate(remaining: self.remaining, elapsed: elapsed, known: known)
        pace = gap == .unknown ? nil : elapsed.map { 100 - $0 }
        switch gap {
        case .spare:
            solidEnd = pace ?? self.remaining
            hatched = solidEnd...self.remaining
        case .behind:
            solidEnd = self.remaining
            hatched = self.remaining...(pace ?? self.remaining)
        default:
            solidEnd = self.remaining
            hatched = nil
        }
    }
}
