import AppKit
import JustShareCore
import KeyboardShortcuts

/// The three gestures: copy to Just Share, paste the link, screenshot a region.
@MainActor
final class Gestures {
    private let model: AppModel
    private var busy = false

    init(model: AppModel) {
        self.model = model
    }

    func register() {
        KeyboardShortcuts.onKeyUp(for: .copyToJustShare) { [weak self] in
            Task { @MainActor in await self?.exclusive { await $0.copySelection() } }
        }
        KeyboardShortcuts.onKeyUp(for: .pasteLink) { [weak self] in
            Task { @MainActor in await self?.exclusive { await $0.pasteLink() } }
        }
        KeyboardShortcuts.onKeyUp(for: .screenshotRegion) { [weak self] in
            Task { @MainActor in await self?.exclusive { await $0.screenshot() } }
        }
        NSLog("JustShare: hotkeys registered")
    }

    /// One gesture at a time: they share the system pasteboard and the screen.
    private func exclusive(_ body: (Gestures) async -> Void) async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        await body(self)
    }

    // MARK: - Copy to Just Share

    func copySelection() async {
        guard Permissions.ensureAccessibility() else {
            HUD.show("Allow Just Share in Accessibility settings, then try again")
            return
        }
        let pb = NSPasteboard.general
        let snapshot = PasteboardSnapshot(pb)
        let before = pb.changeCount

        await KeyPoster.waitForModifiersReleased()
        KeyPoster.postCommand(KeyPoster.c)

        let deadline = Date().addingTimeInterval(0.8)
        while pb.changeCount == before, Date() < deadline {
            try? await Task.sleep(nanoseconds: 25_000_000)
        }
        guard pb.changeCount != before else {
            HUD.show("Nothing selected")
            return
        }
        // Some apps add the richer flavours a moment after the first one.
        try? await Task.sleep(nanoseconds: 80_000_000)

        let result: CaptureResult
        do {
            result = try PasteboardCapture.read(pb, since: before, tempDir: model.capturesDir)
        } catch {
            snapshot.restore(to: pb)
            HUD.show(error.localizedDescription)
            return
        }
        snapshot.restore(to: pb)

        if result.captures.isEmpty {
            HUD.show(result.skippedFolders > 0 ? "Folders: use the js CLI" : "Nothing selected")
            return
        }
        model.share(result.captures)
    }

    // MARK: - Paste link

    func pasteLink() async {
        guard let url = model.stack.currentURL else {
            HUD.show("Nothing to paste")
            return
        }
        guard Permissions.ensureAccessibility() else {
            HUD.show("Allow Just Share in Accessibility settings, then try again")
            return
        }
        let pb = NSPasteboard.general
        let snapshot = PasteboardSnapshot(pb)
        pb.clearContents()
        pb.setString(url, forType: .string)
        // Tells clipboard managers not to keep this entry.
        pb.setString("", forType: NSPasteboard.PasteboardType("org.nspasteboard.TransientType"))

        await KeyPoster.waitForModifiersReleased()
        KeyPoster.postCommand(KeyPoster.v)
        // The target app reads the pasteboard when it handles the ⌘V, a little after we post it.
        try? await Task.sleep(nanoseconds: 400_000_000)
        snapshot.restore(to: pb)
    }

    // MARK: - Screenshot

    func screenshot() async {
        guard Permissions.ensureScreenRecording() else {
            HUD.show("Allow Just Share in Screen Recording settings, then relaunch it")
            return
        }
        guard let selection = await RegionSelector.select() else { return }
        // Let the overlay leave the screen before the capture.
        try? await Task.sleep(nanoseconds: 60_000_000)
        do {
            let png = try await ScreenCapturer.capturePNG(selection: selection.rect, screen: selection.screen)
            let formatter = DateFormatter()
            formatter.dateFormat = "yyyy-MM-dd HH.mm.ss"
            let name = "Screenshot \(formatter.string(from: Date())).png"
            let file = try PasteboardCapture.tempFile(in: model.capturesDir, name: name)
            try png.write(to: file)
            model.share([Capture(path: file.path, title: name, kind: "image", isTemp: true)])
        } catch {
            HUD.show("Screenshot failed: \(error.localizedDescription)")
        }
    }
}
