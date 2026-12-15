import Combine
import Foundation
import NetworkExtension

struct TunnelSummary: Decodable {
    let address: String
    let peers: Int
    let coreDrops: Int64
    let adapterRejects: UInt64
}

@MainActor
final class TunnelController: ObservableObject {
    @Published private(set) var enrolled = false
    @Published private(set) var busy = true
    @Published private(set) var status: NEVPNStatus = .invalid
    @Published private(set) var summary: TunnelSummary?
    @Published var notice: String?
    private var profile: NETunnelProviderManager?
    private var providerID: String { (Bundle.main.bundleIdentifier ?? "") + ".Tunnel" }

    var idle: Bool { status == .disconnected || status == .invalid }

    func load() async {
        busy = true
        defer { busy = false }
        do {
            let profiles = try await NETunnelProviderManager.loadAllFromPreferences()
            profile = profiles.first {
                ($0.protocolConfiguration as? NETunnelProviderProtocol)?.providerBundleIdentifier == providerID
            }
            refresh()
            if idle {
                enrolled = try await Task.detached {
                    try Device().status().enrolled
                }.value
            } else {
                enrolled = true
            }
        } catch {
            notice = String(localized: "Check the app group and network extension permissions.")
        }
    }

    func enroll(server: String, token: String, pin: String, name: String) async {
        guard !busy, !enrolled, idle else { return }
        busy = true
        notice = nil
        defer { busy = false }
        do {
            try await Task.detached {
                let device = try Device()
                try device.engine.enroll(server, token: token, fingerprint: pin, name: name)
                guard try device.status().enrolled else { throw TunnelFailure.enrollment }
            }.value
            enrolled = true
        } catch {
            notice = String(localized: "Enrollment failed. Check the server, fingerprint and one-time token.")
        }
    }

    func connect(server: String, network: String) async {
        guard !busy, enrolled, idle, Endpoint(server) != nil,
              ApprovedNetwork(network) != nil else { return }
        busy = true
        notice = nil
        defer { busy = false }
        let manager = profile ?? NETunnelProviderManager()
        let config = NETunnelProviderProtocol()
        config.providerBundleIdentifier = providerID
        config.serverAddress = server
        config.providerConfiguration = ["approvedCIDR": network]
        manager.localizedDescription = "FRP.HK"
        manager.protocolConfiguration = config
        manager.isEnabled = true
        manager.isOnDemandEnabled = false
        do {
            try await manager.saveToPreferences()
            try await manager.loadFromPreferences()
            profile = manager
            guard let session = manager.connection as? NETunnelProviderSession else {
                throw TunnelFailure.configuration
            }
            try session.startTunnel()
            refresh()
        } catch {
            notice = String(localized: "Check VPN permission, enrollment and the approved network.")
        }
    }

    func disconnect() {
        profile?.connection.stopVPNTunnel()
        refresh()
    }

    func refresh() {
        let previous = status
        status = profile?.connection.status ?? .invalid
        guard status == .connected, let session = profile?.connection as? NETunnelProviderSession else {
            summary = nil
            if previous == .connecting && idle {
                notice = String(localized: "Check VPN permission, enrollment and the approved network.")
            }
            return
        }
        do {
            try session.sendProviderMessage(Data("status".utf8)) { [weak self, weak session] data in
                Task { @MainActor in
                    guard let self, let session, self.profile?.connection === session,
                          self.status == .connected, let data else { return }
                    self.summary = try? JSONDecoder().decode(TunnelSummary.self, from: data)
                }
            }
        } catch {
            summary = nil
        }
    }
}
