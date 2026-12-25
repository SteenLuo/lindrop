import SwiftUI

@MainActor
final class NodeModel: ObservableObject {
    @Published private(set) var devices: [Device] = []
    @Published private(set) var messages: [Message] = []
    @Published private(set) var hasMore = false
    @Published private(set) var localName = "我的 iPhone"
    @Published private(set) var localAddress = ""
    @Published private(set) var networkMessage = "正在查找局域网设备…"
    @Published private(set) var importing = false
    @Published var notice: String?
    @Published var fileToOpen: OpenedFile?

    struct OpenedFile: Identifiable {
        let url: URL
        var id: URL { url }
    }

    private let discovery = Discovery()
    private var paths: LocalPaths?
    private var client: NodeClient?
    private var peer = ""
    private var recent: [Message] = []
    private var older: [Message] = []
    private var olderMore: Bool?
    private var refreshing = false
    private var pageLoading = false

    private var loopback: Bool {
        #if targetEnvironment(simulator)
        return ProcessInfo.processInfo.arguments.contains("--lindrop-ui-test")
        #else
        return false
        #endif
    }

    func run() async {
        var cycle = 0
        while !Task.isCancelled {
            if cycle % 4 == 0 || client == nil { await reconcile() }
            await refresh()
            if !importing, cycle % 12 == 0 { NodeClient.pruneStaging() }
            cycle += 1
            do { try await Task.sleep(for: .milliseconds(1250)) } catch { return }
        }
    }

    private func reconcile() async {
        do {
            let paths = try paths ?? LocalPaths.prepare()
            self.paths = paths
            let available = try await NodeClient.ensure(paths, loopback: loopback)
            guard !Task.isCancelled else { return }
            if available != client {
                client = available
                localAddress = available.addr
                discovery.start(available)
            }
        } catch {
            guard !Task.isCancelled else { return }
            client = nil
            discovery.stop()
            localAddress = ""
            devices = []
            networkMessage = error.localizedDescription
        }
    }

    func select(_ id: String) async {
        guard peer != id else { return }
        peer = id
        recent = []
        older = []
        olderMore = nil
        messages = []
        hasMore = false
        await refresh()
    }

    func device(_ id: String) -> Device? { devices.first { $0.id == id } }

    private func refresh() async {
        guard let client, !refreshing else { return }
        refreshing = true
        defer { refreshing = false }
        let viewed = peer
        do {
            let state = try await client.snapshot(peer: viewed)
            guard !Task.isCancelled, client == self.client else { return }
            localName = state.name
            let peers = state.devices.filter { $0.id != client.id }
            if devices != peers { devices = peers }
            networkMessage = peers.isEmpty ? "在同一局域网打开其他邻传客户端，或输入对方 IP。" : ""
            guard viewed == peer else { return }
            recent = state.tasks
            hasMore = olderMore ?? state.more
            updateMessages()
        } catch {
            if !Task.isCancelled { networkMessage = "网络正在切换，请稍候…" }
        }
    }

    private func updateMessages() {
        var seen: Set<String> = []
        let combined = (recent + older).filter { seen.insert($0.id).inserted }
        if messages != combined { messages = combined }
    }

    func loadOlder() async {
        guard let client, let cursor = messages.last?.id, !pageLoading else { return }
        pageLoading = true
        defer { pageLoading = false }
        let viewed = peer
        do {
            let page = try await client.history(peer: viewed, before: cursor)
            guard viewed == peer, client == self.client else { return }
            older.append(contentsOf: page.tasks)
            olderMore = page.more
            hasMore = page.more
            updateMessages()
        } catch { notice = error.localizedDescription }
    }

    func text(for message: Message) async -> String? {
        try? await client?.text(id: message.id)
    }

    func connect(_ address: String) async throws {
        guard let client else { throw NodeFailure(networkMessage) }
        try await client.dial(address, loopback: loopback)
        await refresh()
    }

    func send(_ text: String, to id: String) async -> Bool {
        await change { try await $0.send(text: text, to: id) }
    }

    func send(_ files: [URL], to id: String) async {
        guard let paths, let client, !importing, !files.isEmpty else { return }
        importing = true
        defer { importing = false }
        do {
            let staged = try await StagedFiles.copy(files, into: paths.state)
            guard let current = self.client, current.id == client.id else {
                try? FileManager.default.removeItem(at: staged.batch)
                throw NodeFailure("网络已切换，请重新选择文件")
            }
            // A request can fail after the node queues the task. Let the
            // node prune orphaned batches so it can still retry such sends.
            try await current.send(files: staged.files, to: id)
            await refresh()
        } catch { notice = error.localizedDescription }
    }

    func action(_ action: String, on message: Message) async {
        _ = await change { try await $0.action(action, id: message.id) }
    }

    func rename(_ name: String) async throws {
        guard let client else { throw NodeFailure(networkMessage) }
        try await client.rename(name)
        await refresh()
    }

    func clear(_ id: String) async {
        if await change({ try await $0.clear(peer: id) }), peer == id {
            older = []
            olderMore = nil
            await refresh()
            updateMessages()
        }
    }

    func open(_ message: Message) async {
        do {
            let files = try await NodeClient.received(message.id)
            guard let url = files.first else { throw NodeFailure("找不到已接收的文件") }
            if url.hasDirectoryPath || (try? url.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true {
                notice = "已保存。请在「文件」App → 我的 iPhone → 邻传 → 收到的文件中查看。"
            } else {
                fileToOpen = OpenedFile(url: url)
            }
        } catch { notice = error.localizedDescription }
    }

    @discardableResult
    private func change(_ work: (NodeClient) async throws -> Void) async -> Bool {
        guard let client else {
            notice = "请确认 iPhone 已连上 Wi-Fi，并允许邻传访问局域网。"
            return false
        }
        do {
            try await work(client)
            await refresh()
            return true
        } catch {
            notice = error.localizedDescription
            return false
        }
    }
}
