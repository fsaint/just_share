import ServiceManagement

/// Starts the app when the user logs in. macOS keeps the setting (System Settings → General →
/// Login Items), so there is nothing to store here.
enum LoginItem {
    static var isEnabled: Bool { SMAppService.mainApp.status == .enabled }

    /// Returns an error message, or nil when the change took.
    @discardableResult
    static func set(_ enabled: Bool) -> String? {
        do {
            if enabled {
                if SMAppService.mainApp.status != .enabled { try SMAppService.mainApp.register() }
            } else {
                try SMAppService.mainApp.unregister()
            }
            return nil
        } catch {
            NSLog("JustShare: login item %@ failed: %@", enabled ? "on" : "off", error.localizedDescription)
            return error.localizedDescription
        }
    }
}
