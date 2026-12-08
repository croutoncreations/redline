// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "RedlineMobileKit",
    platforms: [.iOS(.v17), .macOS(.v14)],
    products: [.library(name: "RedlineMobileKit", targets: ["RedlineMobileKit"])],
    targets: [
        .target(name: "RedlineMobileKit", resources: [.process("Fixtures")]),
        .testTarget(name: "RedlineMobileKitTests", dependencies: ["RedlineMobileKit"]),
    ]
)
