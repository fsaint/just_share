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
        NSApp.activate(ignoringOtherApps: true)
        popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
        popover.contentViewController?.view.window?.makeKey()
        Task { await model.refresh() }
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
