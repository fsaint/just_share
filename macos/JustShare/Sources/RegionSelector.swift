import AppKit
import Carbon.HIToolbox

/// The crosshair overlay: drag a rectangle on one screen. Esc or a tiny drag cancels.
@MainActor
final class RegionSelector {
    struct Selection {
        /// Cocoa screen coordinates (origin at the bottom-left of the primary screen).
        var rect: CGRect
        var screen: NSScreen
    }

    private static var active: RegionSelector?

    private var windows: [OverlayWindow] = []
    private var continuation: CheckedContinuation<Selection?, Never>?

    static func select() async -> Selection? {
        guard active == nil else { return nil }
        let selector = RegionSelector()
        active = selector
        let result = await selector.run()
        active = nil
        return result
    }

    private func run() async -> Selection? {
        await withCheckedContinuation { cont in
            continuation = cont
            for screen in NSScreen.screens {
                let window = OverlayWindow(screen: screen)
                let view = SelectionView(frame: CGRect(origin: .zero, size: screen.frame.size))
                view.onFinish = { [weak self] rect in
                    guard let rect, let w = view.window else {
                        self?.finish(nil)
                        return
                    }
                    self?.finish(Selection(rect: w.convertToScreen(rect), screen: screen))
                }
                window.contentView = view
                windows.append(window)
            }
            NSApp.activate(ignoringOtherApps: true)
            for window in windows {
                window.makeKeyAndOrderFront(nil)
            }
            // The window under the mouse takes the keyboard, so Esc works where the user is looking.
            let mouse = NSEvent.mouseLocation
            (windows.first { $0.frame.contains(mouse) } ?? windows.first)?.makeKey()
            NSCursor.crosshair.set()
        }
    }

    private func finish(_ selection: Selection?) {
        guard let continuation else { return }
        self.continuation = nil
        for window in windows {
            window.orderOut(nil)
        }
        windows = []
        NSCursor.arrow.set()
        continuation.resume(returning: selection)
    }
}

private final class OverlayWindow: NSWindow {
    init(screen: NSScreen) {
        super.init(contentRect: screen.frame, styleMask: .borderless, backing: .buffered, defer: false)
        setFrame(screen.frame, display: false)
        isOpaque = false
        backgroundColor = .clear
        hasShadow = false
        level = .screenSaver
        ignoresMouseEvents = false
        isReleasedWhenClosed = false
        acceptsMouseMovedEvents = true
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary]
    }

    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { true }
}

private final class SelectionView: NSView {
    /// Called once with the selection in window coordinates, or nil when cancelled.
    var onFinish: ((CGRect?) -> Void)?
    private var start: CGPoint?
    private var current: CGPoint?

    override var acceptsFirstResponder: Bool { true }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        window?.makeFirstResponder(self)
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.activeAlways, .mouseMoved, .cursorUpdate, .inVisibleRect],
                                       owner: self, userInfo: nil))
    }

    override func resetCursorRects() {
        addCursorRect(bounds, cursor: .crosshair)
    }

    override func cursorUpdate(with event: NSEvent) {
        NSCursor.crosshair.set()
    }

    override func mouseMoved(with event: NSEvent) {
        NSCursor.crosshair.set()
    }

    private var selection: CGRect? {
        guard let start, let current else { return nil }
        return CGRect(x: min(start.x, current.x), y: min(start.y, current.y),
                      width: abs(current.x - start.x), height: abs(current.y - start.y))
    }

    override func draw(_ dirtyRect: NSRect) {
        NSColor.black.withAlphaComponent(0.28).setFill()
        bounds.fill()
        guard let selection, selection.width > 0, selection.height > 0 else { return }
        // Punch the selection out of the dim layer, then outline it.
        NSGraphicsContext.current?.compositingOperation = .copy
        NSColor.clear.setFill()
        selection.fill()
        NSGraphicsContext.current?.compositingOperation = .sourceOver
        NSColor.white.setStroke()
        let outline = NSBezierPath(rect: selection.insetBy(dx: -0.5, dy: -0.5))
        outline.lineWidth = 1
        outline.stroke()

        let label = "\(Int(selection.width)) × \(Int(selection.height))" as NSString
        let attrs: [NSAttributedString.Key: Any] = [
            .font: NSFont.monospacedDigitSystemFont(ofSize: 11, weight: .medium),
            .foregroundColor: NSColor.white,
        ]
        let size = label.size(withAttributes: attrs)
        var origin = CGPoint(x: selection.minX, y: selection.minY - size.height - 6)
        if origin.y < 4 { origin.y = selection.minY + 6 }
        let box = CGRect(origin: origin, size: size).insetBy(dx: -5, dy: -2)
        NSColor.black.withAlphaComponent(0.7).setFill()
        NSBezierPath(roundedRect: box, xRadius: 4, yRadius: 4).fill()
        label.draw(at: origin, withAttributes: attrs)
    }

    override func mouseDown(with event: NSEvent) {
        start = convert(event.locationInWindow, from: nil)
        current = start
        needsDisplay = true
    }

    override func mouseDragged(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        current = CGPoint(x: min(max(p.x, bounds.minX), bounds.maxX), y: min(max(p.y, bounds.minY), bounds.maxY))
        needsDisplay = true
    }

    override func mouseUp(with event: NSEvent) {
        let rect = selection
        start = nil
        current = nil
        if let rect, rect.width >= 4, rect.height >= 4 {
            onFinish?(convert(rect, to: nil))
        } else {
            onFinish?(nil)
        }
    }

    override func rightMouseDown(with event: NSEvent) {
        onFinish?(nil)
    }

    override func keyDown(with event: NSEvent) {
        if Int(event.keyCode) == kVK_Escape {
            onFinish?(nil)
        }
    }
}
