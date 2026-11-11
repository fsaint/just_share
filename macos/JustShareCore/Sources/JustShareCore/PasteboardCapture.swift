import AppKit
import Foundation

/// Something taken from the pasteboard (or the screen), as a file `js` can upload.
public struct Capture: Equatable {
    public var path: String
    public var title: String
    public var kind: String
    /// True when the app wrote the file and should delete it after the upload.
    public var isTemp: Bool

    public init(path: String, title: String, kind: String, isTemp: Bool) {
        self.path = path
        self.title = title
        self.kind = kind
        self.isTemp = isTemp
    }
}

public struct CaptureResult: Equatable {
    public var captures: [Capture]
    public var skippedFolders: Int

    public init(captures: [Capture] = [], skippedFolders: Int = 0) {
        self.captures = captures
        self.skippedFolders = skippedFolders
    }
}

/// A copy of everything on a pasteboard, so it can be put back after a synthetic ⌘C or ⌘V.
public struct PasteboardSnapshot {
    private let items: [[(NSPasteboard.PasteboardType, Data)]]

    public init(_ pb: NSPasteboard) {
        items = (pb.pasteboardItems ?? []).map { item in
            item.types.compactMap { type in item.data(forType: type).map { (type, $0) } }
        }
    }

    public func restore(to pb: NSPasteboard) {
        pb.clearContents()
        let copies: [NSPasteboardItem] = items.compactMap { pairs in
            guard !pairs.isEmpty else { return nil }
            let item = NSPasteboardItem()
            for (type, data) in pairs { item.setData(data, forType: type) }
            return item
        }
        if !copies.isEmpty { pb.writeObjects(copies) }
    }
}

public enum PasteboardCapture {
    /// Reads what a ⌘C put on the pasteboard. `changeCount` is the count from before the ⌘C:
    /// if it hasn't moved, nothing was selected and the result is empty.
    /// Priority: file URLs, then an image, then HTML, then plain text.
    public static func read(_ pb: NSPasteboard, since changeCount: Int, tempDir: URL) throws -> CaptureResult {
        guard pb.changeCount != changeCount else { return CaptureResult() }
        return try read(pb, tempDir: tempDir)
    }

    /// Reads the pasteboard as it is now (used for drags, which have no "before").
    public static func read(_ pb: NSPasteboard, tempDir: URL) throws -> CaptureResult {
        let urls = (pb.readObjects(forClasses: [NSURL.self],
                                   options: [.urlReadingFileURLsOnly: true]) as? [URL]) ?? []
        if !urls.isEmpty {
            var result = CaptureResult()
            for url in urls {
                var isDir: ObjCBool = false
                guard FileManager.default.fileExists(atPath: url.path, isDirectory: &isDir) else { continue }
                if isDir.boolValue {
                    result.skippedFolders += 1
                } else {
                    result.captures.append(Capture(path: url.path, title: url.lastPathComponent,
                                                   kind: kind(forExtension: url.pathExtension), isTemp: false))
                }
            }
            if !result.captures.isEmpty || result.skippedFolders > 0 { return result }
        }

        if let png = pngData(from: pb) {
            let file = try tempFile(in: tempDir, name: "image.png")
            try png.write(to: file)
            return CaptureResult(captures: [Capture(path: file.path, title: "Image", kind: "image", isTemp: true)])
        }

        let plain = pb.string(forType: .string)
        if let html = pb.string(forType: .html), !html.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            let file = try tempFile(in: tempDir, name: "selection.html")
            try Data(wrapHTML(html).utf8).write(to: file)
            let title = plain.map(titleFromText) ?? "Selection"
            return CaptureResult(captures: [Capture(path: file.path, title: title, kind: "html", isTemp: true)])
        }

        if let text = plain, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            let markdown = looksLikeMarkdown(text)
            let file = try tempFile(in: tempDir, name: markdown ? "note.md" : "note.txt")
            try Data(text.utf8).write(to: file)
            return CaptureResult(captures: [Capture(path: file.path, title: titleFromText(text),
                                                    kind: markdown ? "markdown" : "text", isTemp: true)])
        }
        return CaptureResult()
    }

    /// A fresh directory per capture, so equal file names never collide.
    public static func tempFile(in tempDir: URL, name: String) throws -> URL {
        let dir = tempDir.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appendingPathComponent(name)
    }

    /// PNG bytes of the image on the pasteboard: PNG as it is, anything else (TIFF, HEIC, …) converted.
    public static func pngData(from pb: NSPasteboard) -> Data? {
        if let png = pb.data(forType: .png), !png.isEmpty { return png }
        let others: [NSPasteboard.PasteboardType] = [.tiff, .init("public.heic"), .init("public.jpeg")]
        for type in others {
            guard let data = pb.data(forType: type), let rep = NSBitmapImageRep(data: data),
                  let png = rep.representation(using: .png, properties: [:]) else { continue }
            return png
        }
        return nil
    }

    /// The kind shown in the stack before the server answers. The server decides the real one.
    public static func kind(forExtension ext: String) -> String {
        switch ext.lowercased() {
        case "png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "tif", "tiff", "bmp", "svg": return "image"
        case "mp4", "mov", "m4v", "webm": return "video"
        case "md", "markdown": return "markdown"
        case "html", "htm": return "html"
        case "txt", "log", "csv", "json": return "text"
        case "pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "key", "pages", "numbers": return "document"
        default: return "file"
        }
    }

    /// Pasteboard HTML is a fragment. Give it a charset, or non-ASCII text renders as mojibake.
    static func wrapHTML(_ html: String) -> String {
        let lower = html.prefix(2000).lowercased()
        if lower.contains("<html") || lower.contains("<!doctype") { return html }
        return """
        <!doctype html>
        <html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
        <style>body{font:16px/1.5 -apple-system,system-ui,sans-serif;max-width:46rem;margin:2rem auto;padding:0 1rem}img{max-width:100%}</style>
        </head><body>
        \(html)
        </body></html>
        """
    }
}
