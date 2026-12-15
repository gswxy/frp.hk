import Foundation

// Run on the Mac before generating the app. No network or VPN privileges.
let approved = ApprovedNetwork("100.78.0.0/16")!
let endpoint = Endpoint("192.0.2.1:7000")!
precondition(Endpoint("192.0.2.1:65536") == nil)
precondition(Endpoint("192.0.2.1:0") == nil)
for value in ["0.0.0.0/0", "100.78.0.1/16", "100.0.0.0/8", "192.0.2.0/24", "::/0"] {
    precondition(ApprovedNetwork(value) == nil)
}

func rules(_ routes: [String], server: Endpoint = endpoint) throws -> MeshPolicy {
    let state = MeshStatus(running: true, enrolled: true, connected: true, meshActive: true,
                           virtualIp: "100.78.0.2", cidr: approved.cidr, mtu: 1180,
                           routes: routes, dropped: 0, lastError: "")
    return try MeshPolicy(state, approved: approved, server: server)
}

let snapshot = """
{"running":true,"enrolled":true,"connected":true,"mesh_active":true,
 "virtual_ip":"100.78.0.2","cidr":"100.78.0.0/16","mtu":1180,
 "routes":["100.78.0.3/32"],"dropped":0,"last_error":""}
"""
let status = try MeshStatus.decode(snapshot)
let policy = try MeshPolicy(status, approved: approved, server: endpoint)
precondition(policy.peers == ["100.78.0.3"])
precondition((try? MeshPolicy(status, approved: ApprovedNetwork("10.0.0.0/8")!, server: endpoint)) == nil)
for invalid in ["0.0.0.0/0", "100.78.0.0/16", "100.79.0.2/32", "100.78.0.2/32", "::/0"] {
    precondition((try? rules([invalid])) == nil)
}
precondition((try? rules([])) == nil)
precondition((try? rules(status.routes + status.routes)) == nil)
precondition((try? rules(Array(repeating: "100.78.0.3/32", count: 1025))) == nil)
precondition((try? rules(status.routes, server: Endpoint("100.78.0.3:7000")!)) == nil)
let packet = Data([0x45, 0, 0, 20, 0, 0, 0, 0, 64, 1, 0, 0, 100, 78, 0, 2, 100, 78, 0, 3])
precondition(policy.allows(packet, incoming: false))
precondition(!policy.allows(packet, incoming: true))
precondition(!policy.allows(Data(), incoming: false))
print("Mesh route checks passed")
