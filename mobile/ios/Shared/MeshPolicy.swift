import Foundation

// Keep the approved prefix separate from the individual routes installed in iOS.
struct MeshStatus: Decodable {
    let running: Bool
    let enrolled: Bool
    let connected: Bool
    let meshActive: Bool
    let virtualIp: String
    let cidr: String
    let mtu: Int
    let routes: [String]
    let dropped: Int64
    let lastError: String

    static func decode(_ text: String) throws -> MeshStatus {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return try decoder.decode(MeshStatus.self, from: Data(text.utf8))
    }
}

enum TunnelFailure: Error {
    case stateUnavailable, enrollment, configuration, session, timedOut, stopped
}

private func ipv4(_ value: String) -> UInt32? {
    let parts = value.split(separator: ".", omittingEmptySubsequences: false)
    guard parts.count == 4 else { return nil }
    var result: UInt32 = 0
    for part in parts {
        guard let byte = UInt8(part), String(byte) == String(part) else { return nil }
        result = result << 8 | UInt32(byte)
    }
    return result
}

struct Endpoint {
    let host: String

    init?(_ input: String) {
        let parts = input.split(separator: ":", omittingEmptySubsequences: false)
        guard parts.count == 2, let ip = ipv4(String(parts[0])),
              ip != 0, ip >> 24 < 224, ip >> 24 != 127,
              let port = UInt16(parts[1]), port != 0, String(port) == String(parts[1])
        else { return nil }
        host = String(parts[0])
    }
}

struct ApprovedNetwork {
    let cidr: String
    let network: UInt32
    let mask: UInt32

    init?(_ cidr: String) {
        let parts = cidr.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count == 2, let ip = ipv4(String(parts[0])),
              let bits = Int(parts[1]), String(bits) == String(parts[1]),
              (1...30).contains(bits) else { return nil }
        let mask = UInt32.max << (32 - bits)
        // The entire approved range must fit inside RFC 1918 or RFC 6598 space.
        let permitted = (bits >= 8 && ip >> 24 == 10) ||
            (bits >= 12 && ip & 0xfff00000 == 0xac100000) ||
            (bits >= 16 && ip & 0xffff0000 == 0xc0a80000) ||
            (bits >= 10 && ip & 0xffc00000 == 0x64400000)
        guard permitted, ip & mask == ip else { return nil }
        self.cidr = cidr
        self.network = ip
        self.mask = mask
    }

    func member(_ value: String) -> UInt32? {
        guard let ip = ipv4(value), ip & mask == network,
              ip != network, ip != (network | ~mask) else { return nil }
        return ip
    }
}

struct MeshPolicy: Equatable {
    let local: String
    let peers: [String]
    let mtu: Int
    private let address: UInt32
    private let destinations: Set<UInt32>

    init(_ state: MeshStatus, approved: ApprovedNetwork, server: Endpoint) throws {
        guard state.running, state.enrolled, state.connected, state.meshActive,
              state.cidr == approved.cidr, (576...9000).contains(state.mtu),
              let ip = approved.member(state.virtualIp), state.virtualIp != server.host,
              (1...1024).contains(state.routes.count) else { throw TunnelFailure.configuration }
        var hosts: [String] = []
        var members: Set<UInt32> = []
        for route in state.routes {
            guard route.hasSuffix("/32") else { throw TunnelFailure.configuration }
            let host = String(route.dropLast(3))
            guard let peer = approved.member(host), peer != ip, host != server.host,
                  members.insert(peer).inserted else { throw TunnelFailure.configuration }
            hosts.append(host)
        }
        local = state.virtualIp
        address = ip
        peers = hosts.sorted()
        destinations = members
        mtu = state.mtu
    }

    // An in-flight packet can cross a control-plane reconfiguration. Keep both
    // ends bound to the route snapshot actually approved and installed in iOS.
    func allows(_ packet: Data, incoming: Bool) -> Bool {
        guard (20...mtu).contains(packet.count) else { return false }
        return packet.withUnsafeBytes { (bytes: UnsafeRawBufferPointer) in
            guard bytes[0] == 0x45 else { return false }
            func word(_ offset: Int) -> UInt32 {
                var ip: UInt32 = 0
                for index in offset..<(offset + 4) { ip = ip << 8 | UInt32(bytes[index]) }
                return ip
            }
            let source = word(12)
            let destination = word(16)
            return incoming
                ? destination == address && destinations.contains(source)
                : source == address && destinations.contains(destination)
        }
    }
}
