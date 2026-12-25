import QuickLook
import SwiftUI
import UniformTypeIdentifiers

private let accent = Color(red: 0.19, green: 0.37, blue: 0.31)

@main
struct LinDropApp: App {
    var body: some Scene {
        WindowGroup { DeviceList() }
    }
}

private struct DeviceList: View {
    @StateObject private var model = NodeModel()
    @Environment(\.scenePhase) private var scenePhase
    @State private var editor: Editor?

    private enum Editor: String, Identifiable {
        case address, name
        var id: Self { self }
    }

    var body: some View {
        NavigationStack {
            List {
                if model.devices.isEmpty {
                    ContentUnavailableView("附近设备", systemImage: "wifi", description: Text(model.networkMessage))
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                }
                ForEach(model.devices) { device in
                    NavigationLink(value: device.id) {
                        Label {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(device.name).font(.body.weight(.semibold))
                                Text(device.connection).font(.caption).foregroundStyle(.secondary)
                            }
                        } icon: {
                            Image(systemName: device.online ? "wifi" : "wifi.slash")
                                .foregroundStyle(device.online ? accent : .secondary)
                        }
                    }
                    .accessibilityIdentifier("peer-\(device.name)")
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("邻传")
            .safeAreaInset(edge: .bottom) {
                HStack {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(model.localName).font(.footnote.weight(.semibold))
                        if !model.localAddress.isEmpty {
                            Text(model.localAddress).font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                    }
                    Spacer()
                    Button { editor = .address } label: {
                        Label("输入 IP", systemImage: "plus")
                    }
                    .accessibilityIdentifier("connect-address")
                    .buttonStyle(.bordered)
                }
                .padding(.horizontal, 20).padding(.vertical, 10)
                .background(.bar)
            }
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button { editor = .name } label: { Label("设备名称", systemImage: "gearshape") }
                }
            }
            .navigationDestination(for: String.self) { id in
                Conversation(model: model, peer: id)
            }
        }
        .tint(accent)
        .task(id: scenePhase) { if scenePhase == .active { await model.run() } }
        .sheet(item: $editor) { edit in
            if edit == .address {
                EntrySheet(title: "连接设备", placeholder: "192.168.1.8:8776", initial: "", isAddress: true) {
                    try await model.connect($0)
                }
            } else {
                EntrySheet(title: "设备名称", placeholder: "我的 iPhone", initial: model.localName, isAddress: false) {
                    try await model.rename($0)
                }
            }
        }
        .sheet(item: $model.fileToOpen) { file in
            FilePreview(url: file.url)
        }
        .alert("邻传", isPresented: Binding(get: { model.notice != nil }, set: { if !$0 { model.notice = nil } })) {
            Button("好") { model.notice = nil }
        } message: { Text(model.notice ?? "") }
    }
}

private struct EntrySheet: View {
    let title: String
    let placeholder: String
    let initial: String
    let isAddress: Bool
    let save: (String) async throws -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var value = ""
    @State private var submitting = false
    @State private var failure: String?

    var body: some View {
        NavigationStack {
            Form {
                TextField(placeholder, text: $value)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .keyboardType(isAddress ? .URL : .default)
                    .accessibilityIdentifier("entry-value")
                if isAddress {
                    Text("输入对方邻传客户端里显示的地址和端口。连接成功后，这台设备会出现在列表里。")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                if let failure {
                    Text(failure).font(.footnote).foregroundStyle(.red)
                }
            }
            .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(isAddress ? "连接" : "保存") {
                        submitting = true
                        Task {
                            defer { submitting = false }
                            do {
                                try await save(value.trimmingCharacters(in: .whitespacesAndNewlines))
                                dismiss()
                            } catch { failure = error.localizedDescription }
                        }
                    }
                    .disabled(submitting || value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityIdentifier("entry-save")
                }
            }
        }
        .onAppear { value = initial }
        .presentationDetents([.medium, .large])
    }
}

private struct Conversation: View {
    @ObservedObject var model: NodeModel
    let peer: String
    @State private var draft = ""
    @State private var picking = false
    @State private var sending = false
    @State private var clearPrompt = false
    @State private var atEnd = true

    var body: some View {
        ScrollViewReader { scroll in
            ScrollView {
                LazyVStack(spacing: 12) {
                    if model.hasMore {
                        Button("更早的消息") { Task { await model.loadOlder() } }
                            .font(.footnote).padding(.vertical, 8)
                    }
                    if model.messages.isEmpty {
                        Text("还没有消息").font(.subheadline).foregroundStyle(.secondary).padding(.top, 32)
                    }
                    ForEach(model.messages.reversed()) { message in
                        MessageBubble(message: message, model: model).id(message.id)
                    }
                    Color.clear.frame(height: 1).id("chat-end")
                        .onAppear { atEnd = true }.onDisappear { atEnd = false }
                }
                .padding(.horizontal, 14).padding(.vertical, 12)
            }
            .background(Color(uiColor: .systemGroupedBackground))
            .defaultScrollAnchor(.bottom)
            .scrollDismissesKeyboard(.interactively)
            .onChange(of: model.messages.first?.id) { _, _ in
                if atEnd || sending { scroll.scrollTo("chat-end", anchor: .bottom) }
            }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) { composer }
        .navigationTitle(model.device(peer)?.name ?? "对话")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    Button("清理聊天", systemImage: "trash", role: .destructive) { clearPrompt = true }
                } label: { Label("更多", systemImage: "ellipsis.circle") }
            }
        }
        .task(id: peer) { await model.select(peer) }
        .onDisappear { Task { await model.select("") } }
        .confirmationDialog("清理已完成的聊天记录？", isPresented: $clearPrompt, titleVisibility: .visible) {
            Button("清理聊天", role: .destructive) { Task { await model.clear(peer) } }
        } message: { Text("已接收的文件和进行中的传输会保留。") }
        .fileImporter(isPresented: $picking, allowedContentTypes: [.item, .folder], allowsMultipleSelection: true) { result in
            switch result {
            case .success(let urls): Task { await model.send(urls, to: peer) }
            case .failure(let error): model.notice = error.localizedDescription
            }
        }
    }

    private var composer: some View {
        let online = model.device(peer)?.online == true
        return ComposerRow {
                Button { picking = true } label: {
                    Image(systemName: "plus").frame(width: 44).frame(maxHeight: .infinity)
                }
                .buttonStyle(.plain)
                .background(.thinMaterial, in: RoundedRectangle(cornerRadius: 12))
                .accessibilityLabel("文件")
                .disabled(!online || model.importing)

                TextField("输入消息", text: $draft, axis: .vertical)
                    .lineLimit(1...4)
                    .padding(.horizontal, 11).padding(.vertical, 9)
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 12))
                    .accessibilityIdentifier("message-draft")

                Button {
                    let text = draft
                    sending = true
                    Task {
                        if await model.send(text, to: peer), draft == text { draft = "" }
                        sending = false
                    }
                } label: {
                    Image(systemName: "arrow.up").font(.body.weight(.semibold)).foregroundStyle(.white)
                        .frame(width: 44).frame(maxHeight: .infinity)
                        .background(accent, in: RoundedRectangle(cornerRadius: 12))
                }
                .buttonStyle(.plain)
                .disabled(!online || sending || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                .opacity(online && !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? 1 : 0.48)
                .accessibilityLabel("发送")
                .accessibilityIdentifier("message-send")
        }
        .padding(.horizontal, 12).padding(.vertical, 8)
        .background(.bar)
        .overlay(alignment: .top) {
            if model.importing { ProgressView().progressViewStyle(.linear) }
        }
    }
}

private struct ComposerRow: Layout {
    private let button: CGFloat = 44
    private let gap: CGFloat = 8

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard subviews.count == 3 else { return .zero }
        let width = proposal.width ?? 320
        let fieldWidth = max(1, width - 2 * (button + gap))
        let fieldHeight = subviews[1].sizeThatFits(ProposedViewSize(width: fieldWidth, height: nil)).height
        return CGSize(width: width, height: max(button, fieldHeight))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard subviews.count == 3 else { return }
        let fieldWidth = max(1, bounds.width - 2 * (button + gap))
        let widths = [button, fieldWidth, button]
        var x = bounds.minX
        for (view, width) in zip(subviews, widths) {
            view.place(at: CGPoint(x: x, y: bounds.minY), anchor: .topLeading,
                       proposal: ProposedViewSize(width: width, height: bounds.height))
            x += width + gap
        }
    }
}

private struct MessageBubble: View {
    let message: Message
    @ObservedObject var model: NodeModel
    @Environment(\.colorScheme) private var scheme
    @State private var bodyText: String?

    var body: some View {
        HStack {
            if message.sent { Spacer(minLength: 28) }
            VStack(alignment: message.sent ? .trailing : .leading, spacing: 4) {
                VStack(alignment: .leading, spacing: 8) {
                    if message.kind == "text" {
                        Text(bodyText ?? (message.status == "rejected" ? "文字未送达" : "正在读取文字…"))
                            .textSelection(.enabled)
                            .task(id: message.status) {
                                if bodyText == nil { bodyText = await model.text(for: message) }
                            }
                    } else {
                        Label(message.title, systemImage: "doc")
                            .font(.subheadline.weight(.semibold)).lineLimit(3)
                        Text("\(status) · \(ByteCountFormatter.string(fromByteCount: message.total, countStyle: .file))")
                            .font(.caption).foregroundStyle(.secondary)
                        if message.total > 0 && ["receiving", "sending"].contains(message.status) {
                            ProgressView(value: min(1, Double(message.done) / Double(message.total)))
                        }
                        actions
                    }
                }
                .padding(.horizontal, 12).padding(.vertical, 9)
                .background(message.sent ? accent.opacity(scheme == .dark ? 0.55 : 0.14)
                            : Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 14))
                Text(message.date, format: .dateTime.year().month().day().hour().minute())
                    .font(.caption2).foregroundStyle(.secondary)
                    .padding(.horizontal, 3)
            }
            if !message.sent { Spacer(minLength: 28) }
        }
    }

    private var status: String {
        switch message.status {
        case "waiting", "waiting_remote", "waiting_browser": "等待接收"
        case "preparing": "准备传输"
        case "queued": "等待传输"
        case "sending": "发送中"
        case "receiving": "接收中"
        case "verifying": "正在校验"
        case "paused": message.error.isEmpty ? "已暂停" : message.error
        case "rejected": "已拒绝"
        case "done": message.sent ? "已送达" : "已接收"
        default: message.status
        }
    }

    @ViewBuilder private var actions: some View {
        if message.status == "waiting" && !message.sent {
            HStack {
                action("接收", "accept")
                action("拒绝", "reject")
            }
        } else if message.status == "done" && !message.sent {
            Button("查看文件") { Task { await model.open(message) } }.buttonStyle(.bordered)
        } else if ["paused", "queued"].contains(message.status) {
            action("继续", "resume")
        } else if ["sending", "receiving", "waiting_remote"].contains(message.status) {
            action("暂停", "pause")
        }
    }

    private func action(_ label: String, _ name: String) -> some View {
        Button(label) { Task { await model.action(name, on: message) } }.buttonStyle(.bordered)
    }
}

private struct FilePreview: View {
    let url: URL

    var body: some View {
        NavigationStack {
            QuickPreview(url: url)
                .navigationTitle(url.lastPathComponent)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar { ToolbarItem(placement: .topBarTrailing) { ShareLink(item: url) } }
        }
    }
}

private struct QuickPreview: UIViewControllerRepresentable {
    let url: URL

    final class Source: NSObject, QLPreviewControllerDataSource {
        let url: URL
        init(_ url: URL) { self.url = url }
        func numberOfPreviewItems(in controller: QLPreviewController) -> Int { 1 }
        func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> QLPreviewItem { url as NSURL }
    }

    func makeCoordinator() -> Source { Source(url) }
    func makeUIViewController(context: Context) -> QLPreviewController {
        let controller = QLPreviewController()
        controller.dataSource = context.coordinator
        return controller
    }
    func updateUIViewController(_ controller: QLPreviewController, context: Context) {}
}
