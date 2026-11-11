import Foundation

/// Same heuristic as the CLI (`cli.LooksLikeMarkdown`): a heading, a list item or a code fence at the start of a line.
public func looksLikeMarkdown(_ s: String) -> Bool {
    s.range(of: "(?m)^(#{1,6} |[-*] |\\d+\\. |```)", options: .regularExpression) != nil
}

/// A title for shared text: its first non-blank line without heading or list marks, at most 60 characters.
public func titleFromText(_ s: String) -> String {
    for raw in s.split(whereSeparator: \.isNewline) {
        var line = raw.trimmingCharacters(in: .whitespaces)
        if let r = line.range(of: "^(#{1,6} |[-*] |\\d+\\. |```)", options: .regularExpression) {
            line.removeSubrange(r)
        }
        line = line.trimmingCharacters(in: .whitespaces)
        if line.isEmpty { continue }
        return line.count > 60 ? String(line.prefix(59)) + "…" : line
    }
    return "Note"
}
