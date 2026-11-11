import CoreGraphics

/// Converts a selection in Cocoa screen coordinates (y grows upwards) into a rect local to the
/// screen it was drawn on, with a top-left origin, in points. That is what ScreenCaptureKit's
/// `sourceRect` expects. `screenFrame` is that screen's `NSScreen.frame`.
public func displayLocalRect(selection: CGRect, screenFrame: CGRect) -> CGRect {
    let clipped = selection.standardized.intersection(screenFrame)
    guard !clipped.isNull else { return .zero }
    return CGRect(x: clipped.minX - screenFrame.minX,
                  y: screenFrame.maxY - clipped.maxY,
                  width: clipped.width,
                  height: clipped.height)
}
