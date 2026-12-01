import AppKit
import KeyboardShortcuts
import SwiftUI

@MainActor
final class SettingsWindowController {
    private let model: AppModel
    private var window: NSWindow?

    init(model: AppModel) {
        self.model = model
    }

    func show() {
        if window == nil {
            let w = NSWindow(contentViewController: NSHostingController(rootView: SettingsView(model: model)))
            w.title = "Just Share Settings"
            w.styleMask = [.titled, .closable]
            w.isReleasedWhenClosed = false
            w.center()
            window = w
        }
        NSApp.activate(ignoringOtherApps: true)
        window?.makeKeyAndOrderFront(nil)
    }
}

struct SettingsView: View {
    @ObservedObject var model: AppModel
    @AppStorage("serverURL") private var server = "https://js.btv.pw"
    @State private var token = ""
    @State private var saving = false
    @State private var message: String?
    @State private var accessibility = Permissions.accessibility
    @State private var screenRecording = Permissions.screenRecording
    @State private var launchAtLogin = LoginItem.isEnabled
    @State private var loginItemError: String?

    private let timer = Timer.publish(every: 2, on: .main, in: .common).autoconnect()

    var body: some View {
        Form {
            Section("General") {
                Toggle("Launch at login", isOn: Binding(
                    get: { launchAtLogin },
                    set: { on in
                        loginItemError = LoginItem.set(on)
                        launchAtLogin = LoginItem.isEnabled
                    }))
                if let loginItemError {
                    Text(loginItemError).font(.caption).foregroundStyle(.secondary)
                }
            }

            Section("Shortcuts") {
                KeyboardShortcuts.Recorder("Copy to Just Share", name: .copyToJustShare)
                KeyboardShortcuts.Recorder("Paste link", name: .pasteLink)
                KeyboardShortcuts.Recorder("Screenshot region", name: .screenshotRegion)
            }

            Section("Server") {
                TextField("Server URL", text: $server, prompt: Text("https://js.btv.pw"))
                SecureField("API token", text: $token, prompt: Text("js_…  (from `jsd token create`)"))
                HStack {
                    Button(saving ? "Saving…" : "Save and test") { save() }
                        .disabled(saving || token.isEmpty || server.isEmpty)
                    if let message {
                        Text(message).font(.callout).foregroundStyle(.secondary)
                    } else if let error = model.setupError {
                        Label(error, systemImage: "exclamationmark.triangle.fill")
                            .font(.callout).foregroundStyle(.secondary)
                    } else {
                        Label("Connected", systemImage: "checkmark.circle.fill")
                            .font(.callout).foregroundStyle(.secondary)
                    }
                }
            }

            Section("Permissions") {
                permissionRow("Accessibility", detail: "Needed to copy the selection and to paste the link.",
                              granted: accessibility, pane: "Privacy_Accessibility")
                permissionRow("Screen Recording", detail: "Needed for region screenshots. Relaunch after allowing it.",
                              granted: screenRecording, pane: "Privacy_ScreenCapture")
            }
        }
        .formStyle(.grouped)
        .frame(width: 470)
        .fixedSize(horizontal: false, vertical: true)
        .onReceive(timer) { _ in
            accessibility = Permissions.accessibility
            screenRecording = Permissions.screenRecording
            launchAtLogin = LoginItem.isEnabled
        }
    }

    private func permissionRow(_ name: String, detail: String, granted: Bool, pane: String) -> some View {
        HStack {
            VStack(alignment: .leading, spacing: 2) {
                Text(name)
                Text(detail).font(.caption).foregroundStyle(.secondary)
            }
            Spacer()
            if granted {
                Label("Allowed", systemImage: "checkmark.circle.fill").foregroundStyle(.green)
            } else {
                Button("Open System Settings…") { Permissions.openSettings(pane) }
            }
        }
    }

    private func save() {
        saving = true
        message = nil
        let server = server.trimmingCharacters(in: .whitespaces)
        let token = token.trimmingCharacters(in: .whitespaces)
        Task {
            let error = await model.saveToken(token, server: server)
            saving = false
            if let error {
                message = error
            } else {
                message = nil
                self.token = ""
            }
        }
    }
}
