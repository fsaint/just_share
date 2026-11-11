import Foundation

/// The part of the server's share manifest that the app uses (`js ls --json`).
public struct RemoteShare: Equatable, Sendable {
    public var slug: String
    public var url: String
    public var kind: String
    public var title: String
    public var status: String
    public var viewCount: Int
    public var createdAt: Date
    public var thumbnailURL: String?

    public init(slug: String, url: String, kind: String, title: String, status: String,
                viewCount: Int, createdAt: Date, thumbnailURL: String? = nil) {
        self.slug = slug
        self.url = url
        self.kind = kind
        self.title = title
        self.status = status
        self.viewCount = viewCount
        self.createdAt = createdAt
        self.thumbnailURL = thumbnailURL
    }
}

extension RemoteShare: Decodable {
    private enum Keys: String, CodingKey {
        case slug, url, kind, title, status, media
        case viewCount = "view_count"
        case createdAt = "created_at"
    }
    private struct Media: Decodable {
        var thumbnail_url: String?
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: Keys.self)
        slug = try c.decode(String.self, forKey: .slug)
        url = try c.decode(String.self, forKey: .url)
        kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? "file"
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? slug
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "active"
        viewCount = try c.decodeIfPresent(Int.self, forKey: .viewCount) ?? 0
        let raw = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        createdAt = parseRFC3339(raw) ?? Date(timeIntervalSince1970: 0)
        thumbnailURL = (try? c.decodeIfPresent(Media.self, forKey: .media))?.thumbnail_url
    }
}

/// Go writes RFC 3339 with up to nanosecond fractions, or with none at all.
func parseRFC3339(_ s: String) -> Date? {
    let plain = ISO8601DateFormatter()
    plain.formatOptions = [.withInternetDateTime]
    if let d = plain.date(from: s) { return d }
    let frac = ISO8601DateFormatter()
    frac.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    if let d = frac.date(from: s) { return d }
    // More than millisecond precision: cut the fraction and parse the rest.
    guard let dot = s.firstIndex(of: ".") else { return nil }
    let tail = s[s.index(after: dot)...]
    guard let zone = tail.firstIndex(where: { !$0.isNumber }) else { return nil }
    return plain.date(from: String(s[..<dot]) + String(tail[zone...]))
}
