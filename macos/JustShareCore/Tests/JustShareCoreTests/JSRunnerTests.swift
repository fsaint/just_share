import XCTest
@testable import JustShareCore

final class JSRunnerTests: XCTestCase {
    private var dir: URL!

    override func setUpWithError() throws {
        dir = FileManager.default.temporaryDirectory.appendingPathComponent("jsrunner-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: dir)
    }

    /// Writes a fake `js` that runs the given shell body.
    private func fakeJS(_ body: String) throws -> JSRunner {
        let url = dir.appendingPathComponent("js")
        try Data("#!/bin/sh\n\(body)\n".utf8).write(to: url)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
        return JSRunner(binary: url)
    }

    private final class Collector: @unchecked Sendable {
        private let lock = NSLock()
        private var _events: [ProgressEvent] = []
        func add(_ e: ProgressEvent) { lock.lock(); _events.append(e); lock.unlock() }
        var events: [ProgressEvent] { lock.lock(); defer { lock.unlock() }; return _events }
    }

    func testPutStreamsEventsInOrder() async throws {
        let argsFile = dir.appendingPathComponent("args").path
        let runner = try fakeJS("""
        printf '%s\\n' "$@" > '\(argsFile)'
        echo '{"phase":"hash","path":"a.png","total":10}'
        echo '{"phase":"created","url":"http://localhost:8790/abc12345","slug":"abc12345"}'
        echo 'noise that is not json'
        echo '{"phase":"upload","path":"a.png","bytes":10,"total":10}'
        echo '{"phase":"finalize","slug":"abc12345"}'
        echo '{"phase":"done","url":"http://localhost:8790/abc12345","slug":"abc12345"}'
        """)
        let seen = Collector()
        let url = try await runner.put(path: "/tmp/a.png", title: "My shot") { seen.add($0) }
        XCTAssertEqual(url, "http://localhost:8790/abc12345")
        XCTAssertEqual(seen.events.map(\.phase), ["hash", "created", "upload", "finalize", "done"])
        let args = try String(contentsOfFile: argsFile, encoding: .utf8).split(separator: "\n").map(String.init)
        XCTAssertEqual(args, ["put", "/tmp/a.png", "--progress=ndjson", "--no-copy", "--title", "My shot"])
    }

    func testPutFailureSurfacesErrorEvent() async throws {
        let runner = try fakeJS("""
        echo '{"phase":"error","error":"no API token"}'
        echo 'Error: no API token' >&2
        exit 1
        """)
        do {
            _ = try await runner.put(path: "/tmp/a.png", title: nil) { _ in }
            XCTFail("expected an error")
        } catch let e as JSError {
            XCTAssertEqual(e, JSError("no API token"))
        }
    }

    func testPutFailureAfterCreatedStillThrows() async throws {
        let runner = try fakeJS("""
        echo '{"phase":"created","url":"http://x/abc","slug":"abc"}'
        echo '{"phase":"error","error":"connection refused"}'
        exit 1
        """)
        do {
            _ = try await runner.put(path: "/tmp/a.png", title: nil) { _ in }
            XCTFail("expected an error")
        } catch let e as JSError {
            XCTAssertEqual(e.message, "connection refused")
        }
    }

    func testMissingBinaryThrows() async {
        let runner = JSRunner(binary: dir.appendingPathComponent("nope"))
        do {
            _ = try await runner.list()
            XCTFail("expected an error")
        } catch let e as JSError {
            XCTAssertTrue(e.message.contains("js not found"), e.message)
        } catch {
            XCTFail("unexpected \(error)")
        }
    }

    func testListDecodesManifests() async throws {
        let json = #"""
        [{"slug":"k7Qz2mPa","url":"http://localhost:8790/k7Qz2mPa","kind":"image","title":"shot.png","version":1,"created_at":"2026-11-10T09:44:12.123456789-03:00","expires_at":null,"view_count":3,"status":"active","owner":{"display_name":"Felipe"},"files":[],"text_url":"","media":{"width":null,"height":null,"duration_s":null,"thumbnail_url":"http://localhost:8790/k7Qz2mPa/thumb.jpg"}},
         {"slug":"zzzzzzzz","url":"http://localhost:8790/zzzzzzzz","kind":"markdown","title":"notes","version":1,"created_at":"2026-11-09T08:00:00Z","expires_at":null,"view_count":0,"status":"active","owner":{"display_name":"Felipe"},"files":[],"text_url":"","media":{"width":null,"height":null,"duration_s":null,"thumbnail_url":null}}]
        """#
        let fixture = dir.appendingPathComponent("list.json")
        try Data(json.utf8).write(to: fixture)
        let runner = try fakeJS("cat '\(fixture.path)'")
        let list = try await runner.list()
        XCTAssertEqual(list.count, 2)
        XCTAssertEqual(list[0].slug, "k7Qz2mPa")
        XCTAssertEqual(list[0].viewCount, 3)
        XCTAssertEqual(list[0].thumbnailURL, "http://localhost:8790/k7Qz2mPa/thumb.jpg")
        XCTAssertEqual(list[0].createdAt.timeIntervalSince1970, 1_794_314_652, accuracy: 1)
        XCTAssertNil(list[1].thumbnailURL)
        XCTAssertEqual(list[1].createdAt.timeIntervalSince1970, 1_794_211_200, accuracy: 1)
    }

    func testListOfNullIsEmpty() async throws {
        let runner = try fakeJS("echo null")
        let list = try await runner.list()
        XCTAssertEqual(list, [])
    }

    func testRunNonZeroExitUsesStderr() async throws {
        let runner = try fakeJS("""
        echo 'some context' >&2
        echo 'Error: share not found' >&2
        exit 1
        """)
        do {
            try await runner.expire("abc")
            XCTFail("expected an error")
        } catch let e as JSError {
            XCTAssertEqual(e.message, "share not found")
        }
    }
}
