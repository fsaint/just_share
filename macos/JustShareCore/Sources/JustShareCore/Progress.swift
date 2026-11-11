import Foundation

/// One NDJSON line of `js put --progress=ndjson`: the contract between the app and the CLI.
/// Phases: hash, created (URL known before any upload), upload, finalize, done, error.
public struct ProgressEvent: Codable, Equatable, Sendable {
    public var phase: String
    public var path: String?
    public var bytes: Int64?
    public var total: Int64?
    public var url: String?
    public var slug: String?
    public var error: String?

    public init(phase: String, path: String? = nil, bytes: Int64? = nil, total: Int64? = nil,
                url: String? = nil, slug: String? = nil, error: String? = nil) {
        self.phase = phase
        self.path = path
        self.bytes = bytes
        self.total = total
        self.url = url
        self.slug = slug
        self.error = error
    }
}

/// Splits a byte stream into lines. A pipe read can end in the middle of a line.
public struct LineBuffer {
    private var pending = Data()

    public init() {}

    public mutating func append(_ data: Data) -> [String] {
        pending.append(data)
        var lines: [String] = []
        while let nl = pending.firstIndex(of: 0x0A) {
            let lineData = pending[pending.startIndex..<nl]
            lines.append(String(decoding: lineData, as: UTF8.self))
            pending = Data(pending[pending.index(after: nl)...])
        }
        return lines
    }

    /// Returns whatever is left when the stream ends without a final newline.
    public mutating func flush() -> [String] {
        defer { pending = Data() }
        return pending.isEmpty ? [] : [String(decoding: pending, as: UTF8.self)]
    }
}

/// Decodes one progress line. Blank lines and anything that isn't a progress object give nil.
public func decodeProgress(_ line: String) -> ProgressEvent? {
    let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
    guard trimmed.hasPrefix("{"), let data = trimmed.data(using: .utf8) else { return nil }
    return try? JSONDecoder().decode(ProgressEvent.self, from: data)
}
