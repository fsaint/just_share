// swift-tools-version:5.9
import PackageDescription

let package = Package(
    name: "JustShareCore",
    platforms: [.macOS(.v14)],
    products: [.library(name: "JustShareCore", targets: ["JustShareCore"])],
    targets: [
        .target(name: "JustShareCore"),
        .testTarget(name: "JustShareCoreTests", dependencies: ["JustShareCore"]),
    ]
)
