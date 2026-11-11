# M3a Mac App: Parallel Clipboard (testable slice) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** A menu bar app you can run on the MacBook against local `jsd`: ⌃⌘C copies the selection to Just Share, ⌃⌘V pastes the current link, ⌃⌘S shares a region screenshot, and the stack lists the items.

**Architecture:**
- `macos/JustShareCore` is a Swift package holding everything that can be tested without a UI: the NDJSON contract with `js`, the process runner, the stack model, pasteboard reading and snapshot/restore. `swift test` covers it.
- `macos/JustShare` is the app target (xcodegen `project.yml`, AppKit `NSStatusItem` + `NSPopover` hosting SwiftUI). It owns hotkeys, synthetic keystrokes, the region overlay, ScreenCaptureKit, the HUD and settings.
- The app never talks HTTP. Every server operation goes through the bundled universal `js` (`Contents/MacOS/js`), which also resolves the server URL and token.

**Tech Stack:** Swift 6.2 toolchain in Swift 5 language mode, macOS 14+, AppKit + SwiftUI, ScreenCaptureKit, `sindresorhus/KeyboardShortcuts` 1.9.x → 2.x (latest that resolves), xcodegen, XCTest.

**Spec:** `docs/SPEC.md` §2b (parallel clipboard), §3 decision 4 (the `js` engine), §11 item 3; `docs/PLAN.md` M3 row.

**Split of M3:** this plan is M3a. M3b (written after M3a is tested) covers ⌃⌘R region recording with mic + system audio, LaunchAtLogin, the `/usr/local/bin/js` symlink, Sparkle, the notarized DMG and GoReleaser.

## Global Constraints
- "The system ⌘C/⌘V is never touched." ⌃⌘C and ⌃⌘V must leave the system clipboard holding what it held before.
- "Nothing is collected automatically." Only the gestures add items.
- Defaults "⌃⌘C / ⌃⌘V / ⌃⌘S", "all remappable".
- Capture priority: "file URLs → image (PNG/TIFF/HEIC → PNG) → HTML → plain text (Markdown if it looks like it)".
- "All uploads go through the bundled `js put … --progress=ndjson`." The app passes `--no-copy`.
- "Screenshots are PNG at full Retina resolution."
- Stack: "the 20 most recent items", "the newest item becomes current automatically", "clicking an item makes it current", "upload failures show ⚠ with a retry option", backed by "a local list plus `js ls --json`".
- Paste before the upload finishes: the URL is usable from the `created` event on.
- Permissions are asked for "only when you first use the feature that needs it".
- Folders are "left to the CLI".
- Bundle id `pw.btv.justshare`. Not sandboxed (it spawns `js` and posts key events). Signed ad hoc by default; `SIGN_IDENTITY=…` overrides. The "Apple Development" certificate on this Mac belongs to StyleLab Inc. and must not be used.
- No new Go dependencies. The Go code is not changed, except where a task says so.

## Review Focus
1. **`js` fails (server down, no token, binary missing):** the item must show ⚠ with the message from `js` and a working retry, never a silent spinner. → Task 2 `testPutFailureSurfacesErrorEvent`, `testMissingBinaryThrows`; Task 3 `testFailedItemKeepsSourceForRetry`.
2. **⌃⌘C with nothing selected:** the pasteboard never changes, so nothing is shared and the clipboard is untouched. → Task 4 `testReadReturnsEmptyWhenChangeCountUnchanged`.
3. **Clipboard restore with rich content:** several pasteboard items with several types each come back identical. → Task 4 `testSnapshotRestoreRoundTripsMultipleItemsAndTypes`.
4. **⌃⌘V with an empty stack, or when the current item failed before it got a URL:** no keystroke is sent. → Task 3 `testCurrentURLNilWhenEmptyOrFailedBeforeCreated`.
5. **NDJSON lines split across pipe reads, or noise that isn't JSON:** events are still decoded in order, noise is skipped. → Task 1 `testLineBufferReassemblesSplitLines`, `testDecoderSkipsNonJSON`.

---

### Task 1: Core package, NDJSON contract

**Files:** Create `macos/JustShareCore/Package.swift`, `Sources/JustShareCore/Progress.swift`, `Tests/JustShareCoreTests/ProgressTests.swift`.

**Produces:**
```swift
public struct ProgressEvent: Codable, Equatable, Sendable {
    public var phase: String            // hash | created | upload | finalize | done | error
    public var path: String?; public var bytes: Int64?; public var total: Int64?
    public var url: String?; public var slug: String?; public var error: String?
}
public struct LineBuffer { public mutating func append(_ data: Data) -> [String]; public mutating func flush() -> [String] }
public func decodeProgress(_ line: String) -> ProgressEvent?   // nil for blank or non-JSON lines
```
- [x] Tests: `testDecodesCreatedEvent` (`{"phase":"created","url":"http://localhost:8790/k7Qz2mPa","slug":"k7Qz2mPa"}`), `testLineBufferReassemblesSplitLines` (one line delivered in three chunks, then two lines in one chunk), `testDecoderSkipsNonJSON`.
- [x] `swift test` fails, implement, passes. Commit `feat(mac): core package and NDJSON progress contract`.

### Task 2: `JSRunner`

**Files:** Create `Sources/JustShareCore/JSRunner.swift`, `Manifest.swift`, `Tests/JustShareCoreTests/JSRunnerTests.swift`.

**Produces:**
```swift
public struct RemoteShare: Codable, Equatable, Sendable {   // subset of the Go Manifest
    public var slug, url, kind, title, status: String
    public var viewCount: Int            // "view_count"
    public var createdAt: Date           // "created_at", RFC 3339 with or without fractional seconds
    public var thumbnailURL: String?     // media.thumbnail_url
}
public struct JSError: Error, Equatable, LocalizedError { public var message: String }
public final class JSRunner: Sendable {
    public init(binary: URL, environment: [String: String] = [:])
    public static func locate(bundle: Bundle = .main) -> URL?      // Contents/MacOS/js, then $JS_BIN, then PATH dirs incl. /usr/local/bin, /opt/homebrew/bin
    public func put(path: String, title: String?, onEvent: @escaping @Sendable (ProgressEvent) -> Void) async throws -> String   // returns the URL
    public func list(limit: Int = 20) async throws -> [RemoteShare]   // js ls --json --limit N
    public func expire(_ slug: String) async throws
    public func remove(_ slug: String) async throws
    public func setToken(_ token: String, server: String) async throws   // js token set TOKEN --server URL
    public func run(_ args: [String]) async throws -> (stdout: String, stderr: String)   // throws JSError on non-zero exit, message = last stderr line
}
```
- `put` runs `js put <path> --progress=ndjson --no-copy [--title T]`. An `error` event, or a non-zero exit, throws `JSError`. The URL comes from `done` (falling back to `created`).
- [x] Tests use a fake `js` shell script written to a temp dir: `testPutStreamsEventsInOrder`, `testPutFailureSurfacesErrorEvent` (script prints `{"phase":"error","error":"no API token"}` and exits 1 → `JSError("no API token")`), `testMissingBinaryThrows`, `testListDecodesManifests` (fixture copied from real `js ls --json` output, including `"media":{"thumbnail_url":null}`), `testRunNonZeroExitUsesStderr`.
- [x] Fail, implement, pass. Commit `feat(mac): JSRunner drives the js CLI`.

### Task 3: `StackStore`

**Files:** Create `Sources/JustShareCore/StackStore.swift`, `Tests/JustShareCoreTests/StackStoreTests.swift`.

**Produces:**
```swift
public struct StackItem: Identifiable, Codable, Equatable {
    public enum State: Codable, Equatable { case preparing, uploading(Double), done, failed(String) }
    public var id: UUID; public var title: String; public var kind: String
    public var url: String?; public var slug: String?; public var state: State
    public var sourcePath: String?; public var isTemp: Bool      // kept until done, for retry
    public var thumbnailPath: String?; public var thumbnailURL: String?
    public var views: Int; public var createdAt: Date
}
@MainActor public final class StackStore: ObservableObject {
    @Published public private(set) var items: [StackItem]     // newest first, at most 20
    @Published public private(set) var currentID: UUID?
    public init(fileURL: URL?)                                  // nil = in-memory
    public var current: StackItem? { get }
    public var currentURL: String? { get }
    @discardableResult public func add(title: String, kind: String, sourcePath: String, isTemp: Bool, thumbnailPath: String?) -> UUID
    public func apply(_ event: ProgressEvent, to id: UUID)
    public func fail(_ id: UUID, message: String)
    public func resetForRetry(_ id: UUID)
    public func select(_ id: UUID)
    public func remove(_ id: UUID)
    public func merge(remote: [RemoteShare])
}
```
- `apply`: `created` sets url and slug; `upload` sets `.uploading(bytes/total)`; `done` sets `.done` and url. Progress never goes backwards.
- `merge`: updates views and status of items whose slug matches; inserts unknown remote shares (state `.done`) in `createdAt` order; drops `.done` items whose slug is no longer in a remote list that is shorter than its limit; never changes `currentID` unless the current item was dropped (then the newest becomes current).
- Items dropped by the cap of 20 are the oldest. Persistence is JSON at `fileURL`; in-flight items load back as `.failed("Interrupted")`.
- [x] Tests: `testNewestBecomesCurrent`, `testSelectMakesCurrent`, `testCapOfTwenty`, `testCreatedEventMakesURLAvailableBeforeDone`, `testCurrentURLNilWhenEmptyOrFailedBeforeCreated`, `testFailedItemKeepsSourceForRetry`, `testMergeAddsCLISharesAndUpdatesViews`, `testMergeKeepsCurrent`, `testPersistenceRoundTripMarksInFlightInterrupted`.
- [x] Fail, implement, pass. Commit `feat(mac): stack model`.

### Task 4: Pasteboard capture

**Files:** Create `Sources/JustShareCore/PasteboardCapture.swift`, `Markdown.swift`, `Tests/JustShareCoreTests/PasteboardCaptureTests.swift`.

**Produces:**
```swift
public func looksLikeMarkdown(_ s: String) -> Bool     // same regex as Go: (?m)^(#{1,6} |[-*] |\d+\. |```)
public func titleFromText(_ s: String) -> String       // first non-blank line, markdown heading marks trimmed, at most 60 characters
public struct Capture: Equatable { public var path: String; public var title: String; public var kind: String; public var isTemp: Bool }
public struct CaptureResult: Equatable { public var captures: [Capture]; public var skippedFolders: Int }
public struct PasteboardSnapshot { public init(_ pb: NSPasteboard); public func restore(to pb: NSPasteboard) }
public enum PasteboardCapture {
    public static func read(_ pb: NSPasteboard, since changeCount: Int, tempDir: URL) throws -> CaptureResult
}
```
- `read` returns no captures when `pb.changeCount == changeCount`. Otherwise, in priority order: file URLs (each existing regular file is a capture with `isTemp == false`; directories are counted in `skippedFolders`) → image (written as `<tempDir>/<uuid>/image.png`, kind `image`, title `Image`) → HTML (`selection.html`, kind `html`, title from the plain-text flavour when present) → plain text (`note.md` when `looksLikeMarkdown`, else `note.txt`).
- [x] Tests on `NSPasteboard.withUniqueName()`: `testReadReturnsEmptyWhenChangeCountUnchanged`, `testFileURLsWinOverImage`, `testFolderIsSkippedAndCounted`, `testImageBecomesPNG` (TIFF in, PNG signature out), `testHTMLWinsOverPlainText`, `testMarkdownTextGetsMdExtension`, `testPlainTextGetsTxt`, `testSnapshotRestoreRoundTripsMultipleItemsAndTypes`, `testLooksLikeMarkdownMatchesGoCases`, `testTitleFromText`.
- [x] Fail, implement, pass. Commit `feat(mac): pasteboard capture and clipboard snapshot`.

### Task 5: App shell, stack UI, uploads, drag onto the icon

**Files:** Create `macos/JustShare/project.yml`, `Info.plist`, `JustShare.entitlements`, `Sources/JustShareApp.swift` (entry + `AppDelegate`), `AppModel.swift`, `StatusItemController.swift`, `StackView.swift`, `HUD.swift`, `Thumbnailer.swift`; modify `Makefile`, `.gitignore`.

**Produces:**
```swift
@MainActor final class AppModel: ObservableObject {
    let stack: StackStore; let runner: JSRunner?
    func share(_ captures: [Capture])          // add to the stack, start uploads, HUD
    func retry(_ id: UUID); func expire(_ id: UUID); func delete(_ id: UUID)
    func copyLink(_ id: UUID); func open(_ id: UUID)
    func refresh() async                        // js ls --json → stack.merge
}
enum HUD { @MainActor static func show(_ text: String) }   // non-activating panel near the cursor, fades after 1.4 s
```
- `LSUIElement = true`. The popover shows the 20 items: thumbnail (local file, remote `thumbnail_url`, or an SF Symbol by kind), title, a progress bar or ✓ or ⚠ + retry, the view count, and copy link / open / expire / delete on hover. The current item is highlighted. An empty state explains the three shortcuts; a setup state appears when `js ls` fails, showing the error.
- The status item's window registers for `.fileURL`, `.png`, `.tiff` drags and shares what is dropped.
- `refresh()` runs when the popover opens and after each upload finishes.
- HUD copy: "Copied to Just Share", "Link ready ✓", "Nothing selected", "Nothing to paste", "Folders: use the js CLI", and the error text from `js` on failure.
- Makefile: `js-universal` (lipo of arm64 + amd64 into `macos/build/js`), `app` (xcodegen + xcodebuild Debug into `macos/build/`, `js` copied to `Contents/MacOS/js` and signed), `app-run` (builds and opens it), `app-test` (`swift test` in the core package).
- [x] `make app-test && make app` succeed. Launch the app with `JS_SERVER`/config pointing at a dev `jsd`; a file dropped through `AppModel.share` (driven by a `--share <path>` launch argument used only for this check) reaches the server and `js ls` shows it.
- [x] Commit `feat(mac): menu bar app shell, stack and uploads`.

### Task 6: Gestures: ⌃⌘C, ⌃⌘V, ⌃⌘S, settings

**Files:** Create `Sources/Shortcuts.swift`, `Gestures.swift`, `KeyPoster.swift`, `RegionSelector.swift`, `ScreenCapturer.swift`, `SettingsView.swift`; create `Sources/JustShareCore/Geometry.swift` and `Tests/JustShareCoreTests/GeometryTests.swift`.

**Produces:**
```swift
// Core. Converts a Cocoa rect (origin bottom-left of the primary screen) into a rect local to a display, top-left origin, in points.
public func displayLocalRect(selection: CGRect, screenFrame: CGRect) -> CGRect
```
- Copy (⌃⌘C): needs Accessibility (`AXIsProcessTrustedWithOptions` with the prompt on first use). Snapshot the pasteboard, post ⌘C with only the command flag, wait up to 0.8 s for `changeCount` to move, `PasteboardCapture.read`, restore the snapshot, then `AppModel.share`.
- Paste link (⌃⌘V): no current URL → HUD "Nothing to paste" and stop. Otherwise snapshot, put the URL on the pasteboard, post ⌘V, restore after 0.4 s.
- Screenshot (⌃⌘S): needs Screen Recording (`CGPreflightScreenCaptureAccess` / `CGRequestScreenCaptureAccess` on first use). One borderless overlay window per screen with a crosshair cursor and a dimmed background; drag a rectangle, Esc cancels, a drag smaller than 4 pt cancels. Capture with `SCScreenshotManager.captureImage(contentFilter:configuration:)`: filter = the display excluding this app's windows, `sourceRect` = `displayLocalRect(...)`, width/height = rect × the screen's `backingScaleFactor`, no cursor. PNG named `Screenshot <yyyy-MM-dd HH.mm.ss>.png`.
- Settings window (from the popover's gear menu, with Quit): three `KeyboardShortcuts.Recorder`s, the server URL and token fields (saved with `js token set`), permission status rows with "Open System Settings" buttons.
- [x] Tests: `testDisplayLocalRectFlipsYOnPrimary` (screen 0,0,1440×900, selection 100,700,200×100 → 100,100,200×100), `testDisplayLocalRectOnSecondaryScreenToTheLeft` (screen −1920,0,1920×1080, selection −1820,980,300×50 → 100,50,300×50).
- [x] `make app-test && make app` succeed; the app launches and registers its hotkeys without a crash (checked in the unified log).
- [x] Update `README.md` (Mac app section: how to build, run, grant permissions, and the §11 M3 checks that apply) and `docs/PLAN.md` (M3 split into M3a/M3b, link this plan, fix the M4 plan link).
- [x] Commit `feat(mac): copy, paste-link and screenshot gestures`.
