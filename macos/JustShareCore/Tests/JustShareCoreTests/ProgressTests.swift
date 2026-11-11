import XCTest
@testable import JustShareCore

final class ProgressTests: XCTestCase {
    func testDecodesCreatedEvent() {
        let ev = decodeProgress(#"{"phase":"created","url":"http://localhost:8790/k7Qz2mPa","slug":"k7Qz2mPa"}"#)
        XCTAssertEqual(ev, ProgressEvent(phase: "created", url: "http://localhost:8790/k7Qz2mPa", slug: "k7Qz2mPa"))
    }

    func testDecodesUploadEvent() {
        let ev = decodeProgress(#"{"phase":"upload","path":"a.png","bytes":512,"total":2048}"#)
        XCTAssertEqual(ev?.bytes, 512)
        XCTAssertEqual(ev?.total, 2048)
    }

    func testLineBufferReassemblesSplitLines() {
        var buf = LineBuffer()
        XCTAssertEqual(buf.append(Data(#"{"phase":"cre"#.utf8)), [])
        XCTAssertEqual(buf.append(Data(#"ated","slug""#.utf8)), [])
        XCTAssertEqual(buf.append(Data(":\"abc\"}\n".utf8)), [#"{"phase":"created","slug":"abc"}"#])
        XCTAssertEqual(buf.append(Data("one\ntwo\nthr".utf8)), ["one", "two"])
        XCTAssertEqual(buf.flush(), ["thr"])
        XCTAssertEqual(buf.flush(), [])
    }

    func testDecoderSkipsNonJSON() {
        XCTAssertNil(decodeProgress(""))
        XCTAssertNil(decodeProgress("   "))
        XCTAssertNil(decodeProgress("warning: something on stdout"))
        XCTAssertNil(decodeProgress("{not json"))
        XCTAssertNil(decodeProgress(#"{"url":"no phase"}"#))
    }
}
