import Foundation

struct Device: Decodable, Equatable, Identifiable {
    let id: String
    let name: String
    let addr: String
    let online: Bool
    let via: String

    var connection: String {
        if !online { return "离线" }
        if id.hasPrefix("web:") { return "浏览器会话" }
        return via.isEmpty ? "直连" : "经 \(via) 中转"
    }
}

struct Message: Decodable, Equatable, Identifiable {
    let id: String
    let direction: String
    let title: String
    let kind: String?
    let status: String
    let error: String
    let created: Double
    let total: Int64
    let done: Int64

    var sent: Bool { direction == "out" }
    var date: Date { Date(timeIntervalSince1970: created) }
}

struct HistoryPage: Decodable {
    let tasks: [Message]
    let more: Bool
}

struct NodeSnapshot: Decodable {
    let devices: [Device]
    let name: String
    let tasks: [Message]
    let more: Bool
}

struct LocalPaths: Sendable {
    let state: URL
    let receive: URL

    static func prepare() throws -> Self {
        let fm = FileManager.default
        let support = try fm.url(for: .applicationSupportDirectory, in: .userDomainMask,
                                 appropriateFor: nil, create: true)
        let documents = try fm.url(for: .documentDirectory, in: .userDomainMask,
                                   appropriateFor: nil, create: true)
        let receive = documents.appendingPathComponent("收到的文件", isDirectory: true)
        try fm.createDirectory(at: receive, withIntermediateDirectories: true)
        return Self(state: support.appendingPathComponent("LinDrop", isDirectory: true), receive: receive)
    }
}

struct NodeFailure: LocalizedError {
    let errorDescription: String?
    init(_ description: String) { errorDescription = description }
}

struct NodeClient: Decodable, Equatable, Sendable {
    let id: String
    let origin: URL
    let admin: String
    let addr: String

    private struct FailureBody: Decodable { let error: String }
    private struct Empty: Decodable {}
    private struct TextBody: Decodable { let text: String }
    private struct Received: Decodable { let paths: [String] }

    private static let session: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 15
        config.timeoutIntervalForResource = 30
        config.httpShouldSetCookies = false
        config.connectionProxyDictionary = [:]
        return URLSession(configuration: config)
    }()

    static func ensure(_ paths: LocalPaths, loopback: Bool) async throws -> Self {
        try await Task.detached(priority: .userInitiated) {
            try decodeBridge(LinDropEnsure(paths.state.path, paths.receive.path, loopback ? 1 : 0))
        }.value
    }

    static func discover(id: String, address: String) {
        Task.detached { LinDropDiscover(id, address) }
    }

    static func pruneStaging() {
        Task.detached(priority: .utility) { LinDropPruneStaging() }
    }

    static func received(_ id: String) async throws -> [URL] {
        try await Task.detached {
            let result: Received = try decodeBridge(LinDropReceived(id))
            return result.paths.map { URL(fileURLWithPath: $0) }
        }.value
    }

    private static func decodeBridge<T: Decodable>(_ raw: UnsafeMutablePointer<CChar>?) throws -> T {
        guard let raw else { throw NodeFailure("本机节点没有回应") }
        defer { free(raw) }
        let data = Data(String(cString: raw).utf8)
        if let failure = try? JSONDecoder().decode(FailureBody.self, from: data) {
            throw NodeFailure(failure.error)
        }
        return try JSONDecoder().decode(T.self, from: data)
    }

    private func request<T: Decodable>(_ path: String, query: [String: String] = [:],
                                       body: [String: Any]? = nil) async throws -> T {
        var url = URLComponents(url: origin, resolvingAgainstBaseURL: false)!
        url.path = path
        if !query.isEmpty { url.queryItems = query.map { URLQueryItem(name: $0.key, value: $0.value) } }
        var req = URLRequest(url: url.url!)
        req.setValue(admin, forHTTPHeaderField: "X-Admin-Key")
        if let body {
            req.httpMethod = "POST"
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        let (data, response) = try await Self.session.data(for: req)
        if (response as? HTTPURLResponse)?.statusCode != 200 {
            let failure = try? JSONDecoder().decode(FailureBody.self, from: data)
            throw NodeFailure(failure?.error ?? "本机节点暂时不可用")
        }
        return try JSONDecoder().decode(T.self, from: data)
    }

    func snapshot(peer: String) async throws -> NodeSnapshot {
        try await request("/api/state", query: ["window": "1", "peer": peer])
    }

    func history(peer: String, before: String) async throws -> HistoryPage {
        try await request("/api/history", query: ["peer": peer, "before": before])
    }

    func text(id: String) async throws -> String {
        let response: TextBody = try await request("/api/text", query: ["id": id])
        return response.text
    }

    func dial(_ raw: String, loopback: Bool) async throws {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let url = URLComponents(string: trimmed.contains("://") ? trimmed : "http://" + trimmed)
        let parts = url?.host?.split(separator: ".", omittingEmptySubsequences: false) ?? []
        let ip = parts.compactMap { UInt8($0) }
        let port = url?.port ?? 8776
        guard let url, url.scheme?.lowercased() == "http", url.user == nil, url.password == nil,
              url.query == nil, ["", "/"].contains(url.path), ip.count == 4, parts.count == 4,
              zip(parts, ip).allSatisfy({ String($0.1) == $0.0 }), (1...65535).contains(port),
              ip[0] == 10 || ip[0] == 172 && (16...31).contains(ip[1]) || ip[0] == 192 && ip[1] == 168 ||
                (loopback && ip == [127, 0, 0, 1]) else {
            throw NodeFailure("请输入设备显示的局域网地址，例如 192.168.1.8:8776")
        }
        let _: Empty = try await request("/api/admin/pair", body: ["addr": "\(url.host!):\(port)"])
    }

    func send(text: String, to peer: String) async throws {
        let _: Empty = try await request("/api/admin/text", body: ["text": text, "target": peer])
    }

    func send(files: [URL], to peer: String) async throws {
        let _: Empty = try await request("/api/admin/send", body: ["paths": files.map(\.path), "target": peer])
    }

    func action(_ action: String, id: String) async throws {
        let _: Empty = try await request("/api/admin/action", body: ["action": action, "id": id])
    }

    func rename(_ name: String) async throws {
        let _: Empty = try await request("/api/admin/name", body: ["name": name])
    }

    func clear(peer: String) async throws {
        let _: Empty = try await request("/api/history/clear", body: ["peer": peer])
    }
}

struct StagedFiles: Sendable {
    let batch: URL
    let files: [URL]

    static func copy(_ urls: [URL], into state: URL) async throws -> Self {
        try await Task.detached(priority: .userInitiated) {
            let fm = FileManager.default
            let batch = state.appendingPathComponent("send-staging", isDirectory: true)
                .appendingPathComponent(UUID().uuidString, isDirectory: true)
            try fm.createDirectory(at: batch, withIntermediateDirectories: true)
            do {
                var paths: [URL] = []
                for (index, source) in urls.enumerated() {
                    let scope = source.startAccessingSecurityScopedResource()
                    defer { if scope { source.stopAccessingSecurityScopedResource() } }
                    let parent = batch.appendingPathComponent(String(index), isDirectory: true)
                    try fm.createDirectory(at: parent, withIntermediateDirectories: true)
                    let dest = parent.appendingPathComponent(source.lastPathComponent)
                    var coordinationError: NSError?
                    var copyError: Error?
                    NSFileCoordinator().coordinate(readingItemAt: source, options: [], error: &coordinationError) { readable in
                        do {
                            let values = try readable.resourceValues(forKeys: [.isRegularFileKey, .isDirectoryKey, .isSymbolicLinkKey])
                            guard values.isSymbolicLink != true, values.isRegularFile == true || values.isDirectory == true else {
                                throw NodeFailure("请选择普通文件或文件夹")
                            }
                            try fm.copyItem(at: readable, to: dest)
                        } catch { copyError = error }
                    }
                    if let error = coordinationError ?? copyError { throw error }
                    paths.append(dest)
                }
                return Self(batch: batch, files: paths)
            } catch {
                try? fm.removeItem(at: batch)
                throw error
            }
        }.value
    }
}
