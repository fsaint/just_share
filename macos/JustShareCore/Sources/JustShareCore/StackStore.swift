import Combine
import Foundation

/// One entry of the parallel clipboard.
public struct StackItem: Identifiable, Codable, Equatable {
    public enum State: Codable, Equatable {
        case preparing
        case uploading(Double)
        case done
        case failed(String)
    }

    public var id: UUID
    public var title: String
    public var kind: String
    public var url: String?
    public var slug: String?
    public var state: State
    /// The file being uploaded. Kept until the upload is done, so a failure can be retried.
    public var sourcePath: String?
    /// True when sourcePath is a temp file the app wrote and should delete.
    public var isTemp: Bool
    public var thumbnailPath: String?
    public var thumbnailURL: String?
    public var views: Int
    public var createdAt: Date

    public var isInFlight: Bool {
        switch state {
        case .preparing, .uploading: return true
        case .done, .failed: return false
        }
    }
}

/// The stack: the most recent items, newest first, and which one ⌃⌘V pastes.
@MainActor
public final class StackStore: ObservableObject {
    public static let capacity = 20

    @Published public private(set) var items: [StackItem] = []
    @Published public private(set) var currentID: UUID?

    private let fileURL: URL?

    private struct Saved: Codable {
        var items: [StackItem]
        var currentID: UUID?
    }

    /// fileURL nil keeps the stack in memory only.
    public init(fileURL: URL?) {
        self.fileURL = fileURL
        guard let fileURL, let data = try? Data(contentsOf: fileURL),
              let saved = try? JSONDecoder().decode(Saved.self, from: data) else { return }
        items = saved.items.map { item in
            var item = item
            if item.isInFlight { item.state = .failed("Interrupted") }
            return item
        }
        currentID = saved.currentID.flatMap { id in items.contains { $0.id == id } ? id : nil } ?? items.first?.id
    }

    public var current: StackItem? { items.first { $0.id == currentID } }

    /// The link ⌃⌘V pastes. Nil when the stack is empty or the current item never got a URL.
    public var currentURL: String? { current?.url }

    public func item(_ id: UUID) -> StackItem? { items.first { $0.id == id } }

    @discardableResult
    public func add(title: String, kind: String, sourcePath: String, isTemp: Bool, thumbnailPath: String?) -> UUID {
        let item = StackItem(id: UUID(), title: title, kind: kind, url: nil, slug: nil, state: .preparing,
                             sourcePath: sourcePath, isTemp: isTemp, thumbnailPath: thumbnailPath,
                             thumbnailURL: nil, views: 0, createdAt: Date())
        items.insert(item, at: 0)
        currentID = item.id
        trim()
        save()
        return item.id
    }

    public func apply(_ event: ProgressEvent, to id: UUID) {
        update(id) { item in
            switch event.phase {
            case "created":
                item.url = event.url ?? item.url
                item.slug = event.slug ?? item.slug
                if case .preparing = item.state { item.state = .uploading(0) }
            case "upload":
                guard let total = event.total, total > 0 else { return }
                let fraction = min(1, max(0, Double(event.bytes ?? 0) / Double(total)))
                if case .uploading(let previous) = item.state, previous > fraction { return }
                item.state = .uploading(fraction)
            case "finalize":
                item.state = .uploading(1)
            case "done":
                item.url = event.url ?? item.url
                item.slug = event.slug ?? item.slug
                item.state = .done
            case "error":
                item.state = .failed(event.error ?? "Upload failed")
            default:
                break
            }
        }
    }

    public func fail(_ id: UUID, message: String) {
        update(id) { $0.state = .failed(message) }
    }

    /// Marks an upload finished. Used when `js` returns without a `done` event having been seen.
    public func finish(_ id: UUID, url: String) {
        update(id) { item in
            item.url = url
            item.state = .done
        }
    }

    /// Forgets the temp source of a finished item.
    public func clearSource(_ id: UUID) {
        update(id) { item in
            item.sourcePath = nil
            item.isTemp = false
        }
    }

    public func resetForRetry(_ id: UUID) {
        update(id) { $0.state = .preparing }
    }

    public func select(_ id: UUID) {
        guard items.contains(where: { $0.id == id }) else { return }
        currentID = id
        save()
    }

    public func remove(_ id: UUID) {
        items.removeAll { $0.id == id }
        if currentID == id { currentID = items.first?.id }
        save()
    }

    /// Folds in the server's list, so shares made with the CLI appear and view counts stay fresh.
    /// `complete` says the list holds every share the server has (it wasn't cut by a limit).
    public func merge(remote: [RemoteShare], complete: Bool = false) {
        var result = items
        let remoteBySlug = Dictionary(remote.map { ($0.slug, $0) }, uniquingKeysWith: { a, _ in a })
        for i in result.indices {
            guard let slug = result[i].slug, let r = remoteBySlug[slug] else { continue }
            result[i].views = r.viewCount
            result[i].thumbnailURL = r.thumbnailURL
            if result[i].state == .done, result[i].title != r.title { result[i].title = r.title }
        }
        // Shares expired elsewhere leave the stack. So do shares the server no longer lists at all.
        result.removeAll { item in
            guard item.state == .done, let slug = item.slug else { return false }
            if let r = remoteBySlug[slug] { return r.status != "active" }
            return complete
        }
        let known = Set(result.compactMap(\.slug))
        for r in remote where !known.contains(r.slug) && r.status == "active" {
            result.append(StackItem(id: UUID(), title: r.title, kind: r.kind, url: r.url, slug: r.slug,
                                    state: .done, sourcePath: nil, isTemp: false, thumbnailPath: nil,
                                    thumbnailURL: r.thumbnailURL, views: r.viewCount, createdAt: r.createdAt))
        }
        result.sort { $0.createdAt > $1.createdAt }
        items = result
        trim()
        if !items.contains(where: { $0.id == currentID }) { currentID = items.first?.id }
        save()
    }

    // MARK: - Private

    private func update(_ id: UUID, _ change: (inout StackItem) -> Void) {
        guard let i = items.firstIndex(where: { $0.id == id }) else { return }
        var item = items[i]
        change(&item)
        guard item != items[i] else { return }
        items[i] = item
        save()
    }

    private func trim() {
        guard items.count > Self.capacity else { return }
        // In-flight uploads and the current item are never the ones dropped.
        var extra = items.count - Self.capacity
        for item in items.reversed() where extra > 0 {
            if item.isInFlight || item.id == currentID { continue }
            items.removeAll { $0.id == item.id }
            extra -= 1
        }
    }

    private func save() {
        guard let fileURL else { return }
        try? FileManager.default.createDirectory(at: fileURL.deletingLastPathComponent(),
                                                 withIntermediateDirectories: true)
        if let data = try? JSONEncoder().encode(Saved(items: items, currentID: currentID)) {
            try? data.write(to: fileURL, options: .atomic)
        }
    }
}
