import Darwin
import Foundation
import NetworkExtension

final class PacketTunnelProvider: NEPacketTunnelProvider {
    // Confine all lifecycle transitions and packet writes to the same queue.
    // Only one bounded Go read and one system packet read may be outstanding.
    private let work = DispatchQueue(label: "frphk.tunnel")
    private let reader = DispatchQueue(label: "frphk.packet-reader")
    private var device: Device?
    private var completion: ((Error?) -> Void)?
    private var policy: MeshPolicy?
    private var rejected: UInt64 = 0

    override func startTunnel(options: [String: NSObject]?,
                              completionHandler: @escaping (Error?) -> Void) {
        work.async {
            guard self.device == nil, self.completion == nil,
                  let config = self.protocolConfiguration as? NETunnelProviderProtocol,
                  let endpoint = Endpoint(config.serverAddress ?? ""),
                  let cidr = config.providerConfiguration?["approvedCIDR"] as? String,
                  let approved = ApprovedNetwork(cidr) else {
                completionHandler(TunnelFailure.configuration)
                return
            }
            self.completion = completionHandler
            self.rejected = 0
            do {
                let session = try Device()
                self.device = session
                try session.engine.start()
                self.work.asyncAfter(deadline: .now() + 20) { [weak session] in
                    guard let session, self.device === session, self.completion != nil else { return }
                    self.fail(.timedOut)
                }
                self.check(session, approved, endpoint)
            } catch {
                self.fail(.session)
            }
        }
    }

    private func check(_ session: Device, _ approved: ApprovedNetwork, _ endpoint: Endpoint) {
        guard device === session else { return }
        do {
            let snapshot = try session.status()
            guard snapshot.running, snapshot.lastError.isEmpty else { throw TunnelFailure.session }
            if snapshot.connected && snapshot.meshActive {
                let next = try MeshPolicy(snapshot, approved: approved, server: endpoint)
                if let policy {
                    // Reconnect explicitly after an address, peer or MTU change.
                    guard next == policy else { throw TunnelFailure.configuration }
                } else {
                    policy = next
                    install(next, session, endpoint)
                }
            } else if policy != nil {
                throw TunnelFailure.session
            }
        } catch {
            fail(.configuration)
            return
        }
        work.asyncAfter(deadline: .now() + (policy == nil ? 0.25 : 1.0)) { [weak session] in
            if let session { self.check(session, approved, endpoint) }
        }
    }

    private func install(_ rules: MeshPolicy, _ session: Device, _ endpoint: Endpoint) {
        let settings = NEPacketTunnelNetworkSettings(tunnelRemoteAddress: endpoint.host)
        let hostMask = "255.255.255.255"
        let ip = NEIPv4Settings(addresses: [rules.local], subnetMasks: [hostMask])
        ip.includedRoutes = rules.peers.map {
            NEIPv4Route(destinationAddress: $0, subnetMask: hostMask)
        }
        settings.ipv4Settings = ip
        settings.mtu = NSNumber(value: rules.mtu)
        setTunnelNetworkSettings(settings) { [weak self, weak session] error in
            guard let self, let session else { return }
            self.work.async {
                guard self.device === session, let completion = self.completion else { return }
                guard error == nil else {
                    self.fail(.configuration)
                    return
                }
                self.completion = nil
                completion(nil)
                self.readFromSystem(session, rules)
                self.readFromMesh(session, rules)
            }
        }
    }

    private func readFromSystem(_ session: Device, _ rules: MeshPolicy) {
        packetFlow.readPackets { [weak self, weak session] packets, protocols in
            guard let self, let session else { return }
            self.work.async {
                guard self.device === session else { return }
                for (packet, family) in zip(packets, protocols) {
                    guard family.int32Value == AF_INET, rules.allows(packet, incoming: false) else {
                        self.rejected &+= 1
                        continue
                    }
                    do {
                        try session.engine.writePacket(packet)
                    } catch {
                        // The core drops invalid or excess packets. Never queue retries.
                        self.rejected &+= 1
                    }
                }
                self.readFromSystem(session, rules)
            }
        }
    }

    private func readFromMesh(_ session: Device, _ rules: MeshPolicy) {
        reader.async {
            let packet = FRPReadPacket(session.engine)
            self.work.async {
                guard self.device === session else { return }
                guard let packet else {
                    self.fail(.session)
                    return
                }
                if !packet.isEmpty {
                    let ipv4 = NSNumber(value: AF_INET)
                    if !rules.allows(packet, incoming: true) ||
                        !self.packetFlow.writePackets([packet], withProtocols: [ipv4]) {
                        self.rejected &+= 1
                    }
                }
                self.readFromMesh(session, rules)
            }
        }
    }

    // The app may request a small, sanitized snapshot. Never expose state
    // paths, enrollment data or raw errors through provider messaging.
    override func handleAppMessage(_ messageData: Data, completionHandler: ((Data?) -> Void)?) {
        work.async {
            guard messageData == Data("status".utf8), let session = self.device,
                  let current = try? session.status(), let rules = self.policy else {
                completionHandler?(nil)
                return
            }
            let summary: [String: Any] = [
                "address": rules.local,
                "peers": rules.peers.count,
                "coreDrops": current.dropped,
                "adapterRejects": self.rejected
            ]
            completionHandler?(try? JSONSerialization.data(withJSONObject: summary))
        }
    }

    private func shutdown(_ error: TunnelFailure) {
        let pending = completion
        completion = nil
        policy = nil
        // Stop also unblocks the pending Go read. Wait for the reader before
        // releasing the identity lock and reporting the tunnel stopped.
        device?.engine.stop()
        reader.sync {}
        device?.close()
        device = nil
        pending?(error)
    }

    private func fail(_ error: TunnelFailure) {
        let wasStarted = completion == nil
        shutdown(error)
        if wasStarted { cancelTunnelWithError(error) }
    }

    override func stopTunnel(with reason: NEProviderStopReason, completionHandler: @escaping () -> Void) {
        work.async {
            self.shutdown(.stopped)
            completionHandler()
        }
    }
}
