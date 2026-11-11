import AppKit
import ApplicationServices
import Carbon.HIToolbox

/// Sends ⌘C and ⌘V to the frontmost app.
enum KeyPoster {
    static let c = CGKeyCode(kVK_ANSI_C)
    static let v = CGKeyCode(kVK_ANSI_V)

    /// Posts ⌘+key. Only the command flag is set, whatever the user is still holding.
    static func postCommand(_ key: CGKeyCode) {
        let source = CGEventSource(stateID: .combinedSessionState)
        source?.setLocalEventsFilterDuringSuppressionState(
            [.permitLocalMouseEvents, .permitSystemDefinedEvents],
            state: .eventSuppressionStateSuppressionInterval)
        let down = CGEvent(keyboardEventSource: source, virtualKey: key, keyDown: true)
        let up = CGEvent(keyboardEventSource: source, virtualKey: key, keyDown: false)
        down?.flags = .maskCommand
        up?.flags = .maskCommand
        down?.post(tap: .cgSessionEventTap)
        up?.post(tap: .cgSessionEventTap)
    }

    /// The shortcut that triggered us may still be held (⌃ in ⌃⌘C). Apps would see ⌃⌘C, not ⌘C,
    /// so wait a moment for the other modifiers to come up.
    @MainActor
    static func waitForModifiersReleased(timeout: TimeInterval = 0.6) async {
        let others: CGEventFlags = [.maskControl, .maskAlternate, .maskShift]
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if CGEventSource.flagsState(.combinedSessionState).intersection(others).isEmpty { return }
            try? await Task.sleep(nanoseconds: 20_000_000)
        }
    }
}

enum Permissions {
    static var accessibility: Bool { AXIsProcessTrusted() }

    static var screenRecording: Bool { CGPreflightScreenCaptureAccess() }

    /// True when granted. Otherwise macOS shows its own prompt pointing at System Settings.
    static func ensureAccessibility() -> Bool {
        let key = kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String
        return AXIsProcessTrustedWithOptions([key: true] as CFDictionary)
    }

    static func ensureScreenRecording() -> Bool {
        if CGPreflightScreenCaptureAccess() { return true }
        return CGRequestScreenCaptureAccess()
    }

    static func openSettings(_ pane: String) {
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?\(pane)") {
            NSWorkspace.shared.open(url)
        }
    }
}
