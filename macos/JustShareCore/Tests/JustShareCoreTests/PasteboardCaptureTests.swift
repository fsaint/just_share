import AppKit
import XCTest
@testable import JustShareCore

final class PasteboardCaptureTests: XCTestCase {
    private var pb: NSPasteboard!
    private var tmp: URL!

    override func setUpWithError() throws {
        pb = NSPasteboard.withUniqueName()
        tmp = FileManager.default.temporaryDirectory.appendingPathComponent("pbcap-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: tmp, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        pb.releaseGlobally()
        try? FileManager.default.removeItem(at: tmp)
    }

    private func tiff() -> Data {
        let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 4, pixelsHigh: 4, bitsPerSample: 8,
                                   samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                   colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
        return rep.tiffRepresentation!
    }

    private func file(_ name: String, _ content: String = "x") throws -> URL {
        let url = tmp.appendingPathComponent(name)
        try Data(content.utf8).write(to: url)
        return url
    }

    func testReadReturnsEmptyWhenChangeCountUnchanged() throws {
        pb.clearContents()
        pb.setString("already there", forType: .string)
        let result = try PasteboardCapture.read(pb, since: pb.changeCount, tempDir: tmp)
        XCTAssertEqual(result, CaptureResult())
    }

    func testFileURLsWinOverImage() throws {
        let before = pb.changeCount
        let pdf = try file("report.pdf"), docx = try file("letter.docx")
        pb.clearContents()
        pb.writeObjects([pdf as NSURL, docx as NSURL])
        pb.setData(tiff(), forType: .tiff)
        let result = try PasteboardCapture.read(pb, since: before, tempDir: tmp)
        XCTAssertEqual(result.captures.map(\.title), ["report.pdf", "letter.docx"])
        XCTAssertEqual(result.captures.map(\.kind), ["document", "document"])
        XCTAssertEqual(result.captures.map(\.isTemp), [false, false])
        XCTAssertEqual(result.captures[0].path, pdf.path)
    }

    func testFolderIsSkippedAndCounted() throws {
        let before = pb.changeCount
        let folder = tmp.appendingPathComponent("site", isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let txt = try file("a.txt")
        pb.clearContents()
        pb.writeObjects([folder as NSURL, txt as NSURL])
        let result = try PasteboardCapture.read(pb, since: before, tempDir: tmp)
        XCTAssertEqual(result.captures.map(\.title), ["a.txt"])
        XCTAssertEqual(result.skippedFolders, 1)
    }

    func testImageBecomesPNG() throws {
        let before = pb.changeCount
        pb.clearContents()
        pb.setData(tiff(), forType: .tiff)
        pb.setString("alt text", forType: .string)
        let result = try PasteboardCapture.read(pb, since: before, tempDir: tmp)
        XCTAssertEqual(result.captures.count, 1)
        let c = result.captures[0]
        XCTAssertEqual(c.kind, "image")
        XCTAssertTrue(c.isTemp)
        XCTAssertTrue(c.path.hasSuffix("/image.png"))
        let bytes = try Data(contentsOf: URL(fileURLWithPath: c.path))
        XCTAssertEqual([UInt8](bytes.prefix(8)), [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A])
    }

    func testHTMLWinsOverPlainText() throws {
        let before = pb.changeCount
        pb.clearContents()
        pb.setString("<p>Olá <b>mundo</b></p>", forType: .html)
        pb.setString("Olá mundo", forType: .string)
        let result = try PasteboardCapture.read(pb, since: before, tempDir: tmp)
        let c = try XCTUnwrap(result.captures.first)
        XCTAssertEqual(c.kind, "html")
        XCTAssertEqual(c.title, "Olá mundo")
        let html = try String(contentsOfFile: c.path, encoding: .utf8)
        XCTAssertTrue(html.contains("<meta charset=\"utf-8\">"))
        XCTAssertTrue(html.contains("<p>Olá <b>mundo</b></p>"))
    }

    func testMarkdownTextGetsMdExtension() throws {
        let before = pb.changeCount
        pb.clearContents()
        pb.setString("# Meeting notes\n\n- one\n- two\n", forType: .string)
        let c = try XCTUnwrap(PasteboardCapture.read(pb, since: before, tempDir: tmp).captures.first)
        XCTAssertTrue(c.path.hasSuffix("/note.md"))
        XCTAssertEqual(c.kind, "markdown")
        XCTAssertEqual(c.title, "Meeting notes")
    }

    func testPlainTextGetsTxt() throws {
        let before = pb.changeCount
        pb.clearContents()
        pb.setString("just a sentence", forType: .string)
        let c = try XCTUnwrap(PasteboardCapture.read(pb, since: before, tempDir: tmp).captures.first)
        XCTAssertTrue(c.path.hasSuffix("/note.txt"))
        XCTAssertEqual(c.kind, "text")
        XCTAssertEqual(try String(contentsOfFile: c.path, encoding: .utf8), "just a sentence")
    }

    func testWhitespaceOnlyTextIsNothing() throws {
        let before = pb.changeCount
        pb.clearContents()
        pb.setString("  \n ", forType: .string)
        XCTAssertEqual(try PasteboardCapture.read(pb, since: before, tempDir: tmp), CaptureResult())
    }

    func testSnapshotRestoreRoundTripsMultipleItemsAndTypes() {
        let custom = NSPasteboard.PasteboardType("pw.btv.justshare.test")
        let one = NSPasteboardItem()
        one.setString("first", forType: .string)
        one.setString("<b>first</b>", forType: .html)
        one.setData(Data([1, 2, 3]), forType: custom)
        let two = NSPasteboardItem()
        two.setString("second", forType: .string)
        pb.clearContents()
        pb.writeObjects([one, two])

        let snapshot = PasteboardSnapshot(pb)
        pb.clearContents()
        pb.setString("http://localhost:8790/abc", forType: .string)
        snapshot.restore(to: pb)

        let items = pb.pasteboardItems ?? []
        XCTAssertEqual(items.count, 2)
        XCTAssertEqual(items[0].string(forType: .string), "first")
        XCTAssertEqual(items[0].string(forType: .html), "<b>first</b>")
        XCTAssertEqual(items[0].data(forType: custom), Data([1, 2, 3]))
        XCTAssertEqual(items[1].string(forType: .string), "second")
    }

    func testSnapshotOfEmptyPasteboardRestoresEmpty() {
        pb.clearContents()
        let snapshot = PasteboardSnapshot(pb)
        pb.setString("link", forType: .string)
        snapshot.restore(to: pb)
        XCTAssertNil(pb.string(forType: .string))
    }

    func testLooksLikeMarkdownMatchesGoCases() {
        XCTAssertTrue(looksLikeMarkdown("# Title"))
        XCTAssertTrue(looksLikeMarkdown("intro\n- item"))
        XCTAssertTrue(looksLikeMarkdown("1. first"))
        XCTAssertTrue(looksLikeMarkdown("text\n```\ncode\n```"))
        XCTAssertFalse(looksLikeMarkdown("just a sentence"))
        XCTAssertFalse(looksLikeMarkdown("#hashtag and a-dash"))
    }

    func testTitleFromText() {
        XCTAssertEqual(titleFromText("\n\n## Q3 report\nbody"), "Q3 report")
        XCTAssertEqual(titleFromText("- first item"), "first item")
        XCTAssertEqual(titleFromText("   "), "Note")
        let long = String(repeating: "a", count: 80)
        XCTAssertEqual(titleFromText(long).count, 60)
        XCTAssertTrue(titleFromText(long).hasSuffix("…"))
    }
}
