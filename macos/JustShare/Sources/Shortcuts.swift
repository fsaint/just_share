import KeyboardShortcuts

extension KeyboardShortcuts.Name {
    static let copyToJustShare = Self("copyToJustShare", default: .init(.c, modifiers: [.control, .command]))
    static let pasteLink = Self("pasteLink", default: .init(.v, modifiers: [.control, .command]))
    static let screenshotRegion = Self("screenshotRegion", default: .init(.s, modifiers: [.control, .command]))
}
