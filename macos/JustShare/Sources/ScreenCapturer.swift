import AppKit
import JustShareCore
import ScreenCaptureKit

enum ScreenCapturer {
    struct CaptureError: LocalizedError {
        var errorDescription: String?
    }

    /// Captures a region of one screen as PNG at the screen's full pixel resolution.
    /// `selection` is in Cocoa screen coordinates. This app's own windows are left out.
    @MainActor
    static func capturePNG(selection: CGRect, screen: NSScreen) async throws -> Data {
        let frame = screen.frame
        let scale = screen.backingScaleFactor
        let number = screen.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? NSNumber

        let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
        guard let id = number?.uint32Value,
              let display = content.displays.first(where: { $0.displayID == id }) else {
            throw CaptureError(errorDescription: "that display can't be captured")
        }
        let own = content.applications.filter { $0.bundleIdentifier == Bundle.main.bundleIdentifier }
        let filter = SCContentFilter(display: display, excludingApplications: own, exceptingWindows: [])

        let local = displayLocalRect(selection: selection, screenFrame: frame)
        guard local.width >= 1, local.height >= 1 else {
            throw CaptureError(errorDescription: "the selection is empty")
        }
        let config = SCStreamConfiguration()
        config.sourceRect = local
        config.width = Int((local.width * scale).rounded())
        config.height = Int((local.height * scale).rounded())
        config.showsCursor = false
        config.captureResolution = .best

        let image = try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: config)
        guard let png = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else {
            throw CaptureError(errorDescription: "the image could not be encoded")
        }
        return png
    }
}
