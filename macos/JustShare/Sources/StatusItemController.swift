import AppKit
import Combine
import JustShareCore
import SwiftUI

/// The menu bar icon, its popover with the stack, and drops onto the icon.
@MainActor
final class StatusItemController: NSObject, NSWindowDelegate, NSDraggingDestination {
    private let model: AppModel
    private let statusItem: NSStatusItem
    private let popover = NSPopover()
    private var cancellables: Set<AnyCancellable> = []
    private let settings: SettingsWindowController
    /// Screen y of the popover's top edge when it opened; see `popoverResized`.
    private var popoverTop: CGFloat = 0

    init(model: AppModel) {
        self.model = model
        settings = SettingsWindowController(model: model)
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        super.init()

        popover.behavior = .transient
        popover.animates = false
        let root = StackView(model: model, stack: model.stack,
                             openSettings: { [weak self] in self?.openSettings() })
        popover.contentViewController = NSHostingController(rootView: root)

        if let button = statusItem.button {
            button.target = self
            button.action = #selector(toggle)
            // Drops onto the icon arrive at the status item's window, which forwards them to its delegate.
            button.window?.registerForDraggedTypes([.fileURL, .png, .tiff])
            button.window?.delegate = self
        }
        setIcon(uploading: false)

        model.stack.$items
            .map { $0.contains(where: \.isInFlight) }
            .removeDuplicates()
            .sink { [weak self] in self?.setIcon(uploading: $0) }
            .store(in: &cancellables)
    }

    private func setIcon(uploading: Bool) {
        let name = uploading ? "arrow.up.circle" : "link"
        let image = NSImage(systemSymbolName: name, accessibilityDescription: "Just Share")
        image?.isTemplate = true
        statusItem.button?.image = image
    }

    @objc private func toggle() {
        if popover.isShown {
            popover.performClose(nil)
            return
        }
        guard let button = statusItem.button else { return }
        // The hosting view does not lay out while the popover is closed, so its size is stale by
        // the time it opens. Measure it first, or the popover is placed for the old height and
        // then grows upward past the top of the screen.
        if let view = popover.contentViewController?.view {
            view.layoutSubtreeIfNeeded()
            popover.contentSize = view.fittingSize
        }
        NSApp.activate(ignoringOtherApps: true)
        popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
        popover.contentViewController?.view.window?.makeKey()
        pinTop()
        Task { await model.refresh() }
    }

    /// The stack can grow while the popover is open (the refresh adds rows), and the popover's
    /// window grows upward from its bottom edge. Hold its top edge instead.
    private func pinTop() {
        NotificationCenter.default.removeObserver(self, name: NSWindow.didResizeNotification, object: nil)
        guard let window = popover.contentViewController?.view.window else { return }
        popoverTop = window.frame.maxY
        NotificationCenter.default.addObserver(self, selector: #selector(popoverResized(_:)),
                                               name: NSWindow.didResizeNotification, object: window)
    }

    @objc private func popoverResized(_ note: Notification) {
        guard let window = note.object as? NSWindow, popover.isShown else { return }
        let frame = window.frame
        if abs(frame.maxY - popoverTop) > 0.5 {
            window.setFrameOrigin(NSPoint(x: frame.minX, y: popoverTop - frame.height))
        }
    }

    private func openSettings() {
        popover.performClose(nil)
        settings.show()
    }

    // MARK: - Drops onto the icon

    func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation { .copy }

    func draggingUpdated(_ sender: NSDraggingInfo) -> NSDragOperation { .copy }

    func prepareForDragOperation(_ sender: NSDraggingInfo) -> Bool { true }

    func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        do {
            let result = try PasteboardCapture.read(sender.draggingPasteboard, tempDir: model.capturesDir)
            if result.skippedFolders > 0 { HUD.show("Folders: use the js CLI") }
            model.share(result.captures)
            return !result.captures.isEmpty
        } catch {
            HUD.show(error.localizedDescription)
            return false
        }
    }
}
