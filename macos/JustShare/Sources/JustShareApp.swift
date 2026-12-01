import AppKit
import JustShareCore

@main
enum Main {
    @MainActor
    static func main() {
        let app = NSApplication.shared
        let delegate = AppDelegate()
        app.delegate = delegate
        app.setActivationPolicy(.accessory)
        app.run()
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    private var model: AppModel!
    private var statusItem: StatusItemController!
    private var gestures: Gestures!

    func applicationDidFinishLaunching(_ notification: Notification) {
        model = AppModel()
        gestures = Gestures(model: model)
        statusItem = StatusItemController(model: model)
        gestures.register()
        NSLog("JustShare: launched, js = %@", model.runner?.binary.path ?? "not found")
        Task { await model.refresh() }

        let args = CommandLine.arguments
        // `--launch-at-login on|off` sets the login item without opening Settings.
        if let i = args.firstIndex(of: "--launch-at-login"), i + 1 < args.count {
            LoginItem.set(args[i + 1] == "on")
        }
        // `--share <path>` shares a file at launch. It exists for scripted checks of the upload path.
        if let i = args.firstIndex(of: "--share"), i + 1 < args.count {
            let url = URL(fileURLWithPath: args[i + 1])
            model.share([Capture(path: url.path, title: url.lastPathComponent,
                                 kind: PasteboardCapture.kind(forExtension: url.pathExtension), isTemp: false)])
        }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }
}
