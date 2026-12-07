// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Iosmedia",
    platforms: [.iOS(.v17)],
    products: [.library(name: "Iosmedia", type: .dynamic, targets: ["Iosmedia"])],
    dependencies: [],
    targets: [
        .target(
            name: "Iosmedia",
            linkerSettings: [
                .linkedFramework("AVFoundation"),
                .linkedFramework("CoreMedia"),
                .linkedFramework("MediaPlayer"),
                .linkedFramework("QuartzCore"),
                .linkedFramework("UIKit"),
            ]
        ),
    ],
    swiftLanguageModes: [.v5]
)
