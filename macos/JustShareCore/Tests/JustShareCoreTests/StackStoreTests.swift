import XCTest
@testable import JustShareCore

@MainActor
final class StackStoreTests: XCTestCase {
    private func add(_ store: StackStore, _ title: String) -> UUID {
        store.add(title: title, kind: "image", sourcePath: "/tmp/\(title)", isTemp: true, thumbnailPath: nil)
    }

    private func remote(_ slug: String, views: Int = 0, daysAgo: Double = 1, status: String = "active") -> RemoteShare {
        RemoteShare(slug: slug, url: "http://localhost:8790/\(slug)", kind: "markdown", title: slug,
                    status: status, viewCount: views, createdAt: Date().addingTimeInterval(-86400 * daysAgo))
    }

    func testNewestBecomesCurrent() {
        let store = StackStore(fileURL: nil)
        _ = add(store, "a")
        let b = add(store, "b")
        XCTAssertEqual(store.currentID, b)
        XCTAssertEqual(store.items.map(\.title), ["b", "a"])
    }

    func testSelectMakesCurrent() {
        let store = StackStore(fileURL: nil)
        let a = add(store, "a")
        _ = add(store, "b")
        store.select(a)
        XCTAssertEqual(store.currentID, a)
        store.select(UUID())
        XCTAssertEqual(store.currentID, a)
    }

    func testCapOfTwenty() {
        let store = StackStore(fileURL: nil)
        for i in 0..<25 {
            let id = add(store, "item\(i)")
            store.apply(ProgressEvent(phase: "done", url: "http://x/\(i)", slug: "s\(i)"), to: id)
        }
        XCTAssertEqual(store.items.count, 20)
        XCTAssertEqual(store.items.first?.title, "item24")
        XCTAssertEqual(store.items.last?.title, "item5")
    }

    func testCreatedEventMakesURLAvailableBeforeDone() {
        let store = StackStore(fileURL: nil)
        let id = add(store, "a")
        XCTAssertNil(store.currentURL)
        store.apply(ProgressEvent(phase: "created", url: "http://x/abc", slug: "abc"), to: id)
        XCTAssertEqual(store.currentURL, "http://x/abc")
        XCTAssertEqual(store.item(id)?.state, .uploading(0))
        store.apply(ProgressEvent(phase: "upload", bytes: 50, total: 100), to: id)
        XCTAssertEqual(store.item(id)?.state, .uploading(0.5))
        store.apply(ProgressEvent(phase: "upload", bytes: 20, total: 100), to: id)
        XCTAssertEqual(store.item(id)?.state, .uploading(0.5), "progress never goes backwards")
        store.apply(ProgressEvent(phase: "done", url: "http://x/abc", slug: "abc"), to: id)
        XCTAssertEqual(store.item(id)?.state, .done)
    }

    func testCurrentURLNilWhenEmptyOrFailedBeforeCreated() {
        let store = StackStore(fileURL: nil)
        XCTAssertNil(store.currentURL)
        let id = add(store, "a")
        store.fail(id, message: "no API token")
        XCTAssertNil(store.currentURL)
        XCTAssertEqual(store.item(id)?.state, .failed("no API token"))
    }

    func testFailedItemKeepsSourceForRetry() {
        let store = StackStore(fileURL: nil)
        let id = add(store, "a")
        store.apply(ProgressEvent(phase: "error", error: "connection refused"), to: id)
        XCTAssertEqual(store.item(id)?.state, .failed("connection refused"))
        XCTAssertEqual(store.item(id)?.sourcePath, "/tmp/a")
        store.resetForRetry(id)
        XCTAssertEqual(store.item(id)?.state, .preparing)
    }

    func testMergeAddsCLISharesAndUpdatesViews() {
        let store = StackStore(fileURL: nil)
        let id = add(store, "a")
        store.apply(ProgressEvent(phase: "done", url: "http://x/mine", slug: "mine"), to: id)
        store.merge(remote: [remote("mine", views: 7, daysAgo: 0), remote("fromcli", views: 2),
                             remote("gone", status: "expired")])
        XCTAssertEqual(store.items.map(\.slug), ["mine", "fromcli"])
        XCTAssertEqual(store.item(id)?.views, 7)
        XCTAssertEqual(store.items[1].state, .done)
        XCTAssertEqual(store.items[1].views, 2)
        store.merge(remote: [remote("mine", views: 8, daysAgo: 0), remote("fromcli", views: 2)])
        XCTAssertEqual(store.items.count, 2, "merging twice adds nothing twice")
    }

    func testMergeKeepsCurrent() {
        let store = StackStore(fileURL: nil)
        let a = add(store, "a")
        _ = add(store, "b")
        store.select(a)
        store.merge(remote: [remote("fromcli")])
        XCTAssertEqual(store.currentID, a)
    }

    func testCompleteMergeDropsSharesDeletedElsewhere() {
        let store = StackStore(fileURL: nil)
        let a = add(store, "a")
        store.apply(ProgressEvent(phase: "done", url: "http://x/a", slug: "a"), to: a)
        let b = add(store, "b")
        store.apply(ProgressEvent(phase: "created", url: "http://x/b", slug: "b"), to: b)
        store.select(a)
        store.merge(remote: [], complete: true)
        XCTAssertEqual(store.items.map(\.id), [b], "uploads in flight are never dropped")
        XCTAssertEqual(store.currentID, b)
    }

    func testPersistenceRoundTripMarksInFlightInterrupted() throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("stack-\(UUID().uuidString).json")
        defer { try? FileManager.default.removeItem(at: file) }
        let store = StackStore(fileURL: file)
        let a = add(store, "a")
        store.apply(ProgressEvent(phase: "done", url: "http://x/a", slug: "a"), to: a)
        let b = add(store, "b")
        store.apply(ProgressEvent(phase: "upload", bytes: 1, total: 4), to: b)
        store.select(a)

        let loaded = StackStore(fileURL: file)
        XCTAssertEqual(loaded.items.map(\.title), ["b", "a"])
        XCTAssertEqual(loaded.item(a)?.state, .done)
        XCTAssertEqual(loaded.item(b)?.state, .failed("Interrupted"))
        XCTAssertEqual(loaded.currentID, a)
        XCTAssertEqual(loaded.currentURL, "http://x/a")
    }
}
