import JustShareCore
import KeyboardShortcuts
import SwiftUI

/// The popover: the stack of recent items.
struct StackView: View {
    @ObservedObject var model: AppModel
    @ObservedObject var stack: StackStore
    var openSettings: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider()
            if let error = model.setupError {
                setupBanner(error)
                Divider()
            }
            if stack.items.isEmpty {
                emptyState
            } else {
                ScrollView {
                    LazyVStack(spacing: 2) {
                        ForEach(stack.items) { item in
                            StackRow(item: item, isCurrent: item.id == stack.currentID, model: model)
                        }
                    }
                    .padding(6)
                }
                // A ScrollView takes all the height it is offered, so size it to its rows.
                .frame(height: min(460, CGFloat(stack.items.count) * 54 + 10))
            }
        }
        .frame(width: 360)
    }

    private var header: some View {
        HStack {
            Text("Just Share").font(.headline)
            Spacer()
            Menu {
                Button("Settings…", action: openSettings)
                Button("Refresh") { Task { await model.refresh() } }
                Divider()
                Button("Quit Just Share") { NSApp.terminate(nil) }
            } label: {
                Image(systemName: "gearshape")
            }
            .menuStyle(.borderlessButton)
            .menuIndicator(.hidden)
            .fixedSize()
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
    }

    private func setupBanner(_ error: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.yellow)
            VStack(alignment: .leading, spacing: 4) {
                Text("Can't reach your Just Share server").font(.callout.weight(.medium))
                Text(error).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                Button("Open Settings…", action: openSettings).controlSize(.small)
            }
            Spacer(minLength: 0)
        }
        .padding(12)
    }

    private var emptyState: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Nothing shared yet").font(.callout.weight(.medium))
            shortcutLine(.copyToJustShare, "Copy the selection to Just Share")
            shortcutLine(.screenshotRegion, "Share a region of the screen")
            shortcutLine(.pasteLink, "Paste the current item's link")
            Text("You can also drop files onto the menu bar icon.")
                .font(.caption).foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(14)
    }

    private func shortcutLine(_ name: KeyboardShortcuts.Name, _ text: String) -> some View {
        HStack(spacing: 8) {
            Text(KeyboardShortcuts.getShortcut(for: name)?.description ?? "—")
                .font(.system(.callout, design: .rounded).weight(.semibold))
                .frame(width: 52, alignment: .leading)
            Text(text).font(.callout).foregroundStyle(.secondary)
        }
    }
}

private struct StackRow: View {
    let item: StackItem
    let isCurrent: Bool
    let model: AppModel
    @State private var hovering = false

    var body: some View {
        HStack(spacing: 10) {
            thumbnail
                .frame(width: 40, height: 40)
                .background(.quaternary.opacity(0.5))
                .clipShape(RoundedRectangle(cornerRadius: 6))
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(item.title).font(.callout).lineLimit(1).truncationMode(.middle)
                    if isCurrent {
                        Text("current")
                            .font(.caption2.weight(.semibold))
                            .padding(.horizontal, 5).padding(.vertical, 1)
                            .background(Color.accentColor.opacity(0.2), in: Capsule())
                    }
                }
                status
            }
            Spacer(minLength: 4)
            if hovering {
                actions
            }
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 6)
        .background(isCurrent ? Color.accentColor.opacity(0.12) : (hovering ? Color.primary.opacity(0.06) : .clear),
                    in: RoundedRectangle(cornerRadius: 8))
        .contentShape(Rectangle())
        .onTapGesture { model.stack.select(item.id) }
        .onHover { hovering = $0 }
        .help(isCurrent ? "This is the link the paste shortcut types" : "Click to make this the link the paste shortcut types")
    }

    @ViewBuilder private var thumbnail: some View {
        if let path = item.thumbnailPath, let image = NSImage(contentsOfFile: path) {
            Image(nsImage: image).resizable().scaledToFill()
        } else if let s = item.thumbnailURL, let url = URL(string: s) {
            AsyncImage(url: url) { phase in
                if let image = phase.image {
                    image.resizable().scaledToFill()
                } else {
                    kindIcon
                }
            }
        } else {
            kindIcon
        }
    }

    private var kindIcon: some View {
        Image(systemName: symbol(for: item.kind))
            .font(.system(size: 17))
            .foregroundStyle(.secondary)
    }

    private func symbol(for kind: String) -> String {
        switch kind {
        case "image": return "photo"
        case "video": return "film"
        case "markdown", "text": return "doc.text"
        case "html": return "globe"
        case "document": return "doc.richtext"
        default: return "doc"
        }
    }

    @ViewBuilder private var status: some View {
        switch item.state {
        case .preparing:
            ProgressView().progressViewStyle(.linear).controlSize(.small)
        case .uploading(let fraction):
            ProgressView(value: fraction).progressViewStyle(.linear).controlSize(.small)
        case .done:
            HStack(spacing: 4) {
                Image(systemName: "checkmark").foregroundStyle(.green)
                Text(item.views == 1 ? "1 view" : "\(item.views) views")
                if let slug = item.slug {
                    Text("· \(slug)").foregroundStyle(.tertiary)
                }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        case .failed(let message):
            HStack(spacing: 6) {
                Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.yellow)
                Text(message).lineLimit(1).truncationMode(.tail).help(message)
                if item.sourcePath != nil {
                    Button("Retry") { model.retry(item.id) }.controlSize(.mini)
                }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
    }

    private var actions: some View {
        HStack(spacing: 2) {
            if item.url != nil {
                iconButton("doc.on.doc", "Copy link") { model.copyLink(item.id) }
                iconButton("safari", "Open") { model.open(item.id) }
            }
            if item.slug != nil, item.state == .done {
                iconButton("clock.badge.xmark", "Expire now") { model.expire(item.id) }
            }
            iconButton("trash", "Delete") { model.delete(item.id) }
        }
    }

    private func iconButton(_ symbol: String, _ help: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol).frame(width: 22, height: 22)
        }
        .buttonStyle(.borderless)
        .help(help)
    }
}
