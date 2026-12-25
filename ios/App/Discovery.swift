import Foundation

@MainActor
final class Discovery: NSObject, NetServiceBrowserDelegate, NetServiceDelegate {
    private static let type = "_lindrop._tcp."
    private var browser: NetServiceBrowser?
    private var local: NetService?
    private var resolving: [String: NetService] = [:]

    func start(_ client: NodeClient) {
        stop()
        guard let portText = client.addr.split(separator: ":").last,
              let port = Int32(portText) else { return }
        let service = NetService(domain: "local.", type: Self.type, name: client.id, port: port)
        service.publish(options: .noAutoRename)
        service.setTXTRecord(NetService.data(fromTXTRecord: ["addr": Data(client.addr.utf8)]))
        local = service

        let browser = NetServiceBrowser()
        browser.includesPeerToPeer = false
        browser.delegate = self
        browser.searchForServices(ofType: Self.type, inDomain: "local.")
        self.browser = browser
    }

    func stop() {
        browser?.stop()
        browser = nil
        local?.stop()
        local = nil
        resolving.values.forEach { $0.stop() }
        resolving.removeAll()
    }

    func netServiceBrowser(_ browser: NetServiceBrowser, didFind service: NetService, moreComing: Bool) {
        guard browser === self.browser, service.name != local?.name, resolving[service.name] == nil,
              resolving.count < 32 else { return }
        resolving[service.name] = service
        service.delegate = self
        service.resolve(withTimeout: 5)
    }

    func netServiceBrowser(_ browser: NetServiceBrowser, didRemove service: NetService, moreComing: Bool) {
        resolving.removeValue(forKey: service.name)?.stop()
    }

    func netServiceDidResolveAddress(_ sender: NetService) {
        guard resolving[sender.name] === sender else { return }
        if let record = sender.txtRecordData(), let data = NetService.dictionary(fromTXTRecord: record)["addr"],
           let address = String(data: data, encoding: .utf8) {
            NodeClient.discover(id: sender.name, address: address)
        }
        resolving.removeValue(forKey: sender.name)?.stop()
    }

    func netService(_ sender: NetService, didNotResolve errorDict: [String: NSNumber]) {
        if resolving[sender.name] === sender { resolving.removeValue(forKey: sender.name)?.stop() }
    }
}
