import AppKit
import JustShareCore

/// Glue between the gestures, the `js` runner and the stack.
@MainActor
final class AppModel: ObservableObject {
    let stack: StackStore
    let runner: JSRunner?
    let supportDir: URL
    /// Temp files waiting to be uploaded live here, so a failed upload can be retried.
    let capturesDir: URL
    private let thumbsDir: URL

    /// The last error from `js ls`: no token, server unreachable. Nil when the server answered.
    @Published var setupError: String?

    init() {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        supportDir = base.appendingPathComponent("JustShare", isDirectory: true)
        capturesDir = supportDir.appendingPathComponent("captures", isDirectory: true)
        thumbsDir = supportDir.appendingPathComponent("thumbs", isDirectory: true)
        for dir in [supportDir, capturesDir, thumbsDir] {
            try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        }
        stack = StackStore(fileURL: supportDir.appendingPathComponent("stack.json"))
        runner = JSRunner.locate().map { JSRunner(binary: $0) }
        if runner == nil {
            setupError = "The js command line tool was not found."
        }
    }

    // MARK: - Sharing

    func share(_ captures: [Capture]) {
        guard !captures.isEmpty else { return }
        for capture in captures {
            let thumb = capture.kind == "image"
                ? Thumbnailer.make(for: capture.path, in: thumbsDir) : nil
            let id = stack.add(title: capture.title, kind: capture.kind, sourcePath: capture.path,
                               isTemp: capture.isTemp, thumbnailPath: thumb)
            upload(id)
        }
        HUD.show(captures.count == 1 ? "Copied to Just Share" : "Copied \(captures.count) items to Just Share")
    }

    func retry(_ id: UUID) {
        guard let item = stack.item(id), let path = item.sourcePath else { return }
        guard FileManager.default.fileExists(atPath: path) else {
            stack.fail(id, message: "The file is gone")
            return
        }
        stack.resetForRetry(id)
        upload(id)
    }

    private func upload(_ id: UUID) {
        guard let item = stack.item(id), let path = item.sourcePath else { return }
        guard let runner else {
            stack.fail(id, message: "js not found")
            return
        }
        let events = AsyncStream<ProgressEvent>.makeStream()
        // One consumer applies the events in the order js printed them.
        let consumer = Task { @MainActor in
            for await event in events.stream where event.phase != "error" {
                self.stack.apply(event, to: id)
            }
        }
        Task { @MainActor in
            do {
                let url = try await runner.put(path: path, title: item.title) { events.continuation.yield($0) }
                events.continuation.finish()
                await consumer.value
                self.stack.finish(id, url: url)
                if item.isTemp { self.removeTemp(path) }
                self.stack.clearSource(id)
                HUD.show("Link ready ✓")
                await self.refresh()
            } catch {
                events.continuation.finish()
                await consumer.value
                let message = (error as? JSError)?.message ?? error.localizedDescription
                self.stack.fail(id, message: message)
                HUD.show(message)
            }
        }
    }

    // MARK: - Per-item actions

    func copyLink(_ id: UUID) {
        guard let url = stack.item(id)?.url else { return }
        let pb = NSPasteboard.general
        pb.clearContents()
        pb.setString(url, forType: .string)
        HUD.show("Link copied")
    }

    func open(_ id: UUID) {
        guard let s = stack.item(id)?.url, let url = URL(string: s) else { return }
        NSWorkspace.shared.open(url)
    }

    func expire(_ id: UUID) {
        guard let runner, let slug = stack.item(id)?.slug else { return }
        Task { @MainActor in
            do {
                try await runner.expire(slug)
                self.forget(id)
                HUD.show("Expired")
            } catch {
                HUD.show((error as? JSError)?.message ?? error.localizedDescription)
            }
        }
    }

    func delete(_ id: UUID) {
        guard let item = stack.item(id) else { return }
        guard let runner, let slug = item.slug else {
            forget(id)
            return
        }
        Task { @MainActor in
            do {
                try await runner.remove(slug)
                self.forget(id)
                HUD.show("Deleted")
            } catch {
                HUD.show((error as? JSError)?.message ?? error.localizedDescription)
            }
        }
    }

    /// Reads the server's list into the stack, so CLI shares appear and view counts are current.
    func refresh() async {
        guard let runner else { return }
        do {
            let limit = StackStore.capacity
            let list = try await runner.list(limit: limit)
            stack.merge(remote: list, complete: list.count < limit)
            setupError = nil
        } catch {
            setupError = (error as? JSError)?.message ?? error.localizedDescription
        }
    }

    func saveToken(_ token: String, server: String) async -> String? {
        guard let runner else { return "js not found" }
        do {
            try await runner.setToken(token, server: server)
            await refresh()
            return setupError
        } catch {
            return (error as? JSError)?.message ?? error.localizedDescription
        }
    }

    // MARK: - Files

    /// Removes an item from the stack with its temp file and thumbnail.
    private func forget(_ id: UUID) {
        if let item = stack.item(id) {
            if item.isTemp, let path = item.sourcePath { removeTemp(path) }
            if let thumb = item.thumbnailPath { try? FileManager.default.removeItem(atPath: thumb) }
        }
        stack.remove(id)
    }

    /// Temp captures sit alone in a directory named by a UUID. Remove the directory, but only inside capturesDir.
    private func removeTemp(_ path: String) {
        let dir = URL(fileURLWithPath: path).deletingLastPathComponent().standardizedFileURL
        guard dir.deletingLastPathComponent().path == capturesDir.standardizedFileURL.path else { return }
        try? FileManager.default.removeItem(at: dir)
    }
}
