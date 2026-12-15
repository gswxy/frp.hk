import NetworkExtension
import SwiftUI

@main
struct FRPHKApp: App {
    var body: some Scene {
        WindowGroup { MeshView() }
    }
}

@MainActor
struct MeshView: View {
    @StateObject private var model = TunnelController()
    @AppStorage("controlAddress") private var server = ""
    @AppStorage("approvedCIDR") private var cidr = ""
    @State private var name = "iPhone"
    @State private var pin = ""
    @State private var token = ""

    private var enrollmentReady: Bool {
        Endpoint(server) != nil && !name.isEmpty && !token.isEmpty &&
            pin.utf8.count == 64 && pin.allSatisfy { $0.isHexDigit }
    }

    private var phase: LocalizedStringKey {
        switch model.status {
        case .connected: return "Connected"
        case .connecting, .reasserting: return "Connecting…"
        case .disconnecting: return "Disconnecting…"
        default: return "Disconnected"
        }
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("Device") {
                    if model.enrolled {
                        LabeledContent("Enrolled server", value: server)
                    } else {
                        TextField("Server IPv4 and port", text: $server)
                        TextField("Device name", text: $name)
                        TextField("SHA-256 fingerprint", text: $pin)
                        SecureField("One-time token", text: $token)
                        Button("Enroll device") {
                            let credential = token
                            token = ""
                            Task {
                                await model.enroll(server: server, token: credential, pin: pin, name: name)
                                pin = ""
                            }
                        }.disabled(!enrollmentReady)
                    }
                }.disabled(model.busy)

                if model.enrolled {
                    Section {
                        TextField("Approved IPv4 network (CIDR)", text: $cidr)
                            .disabled(!model.idle || model.busy)
                        LabeledContent("Tunnel") { Text(phase) }
                        if model.idle {
                            Button("Connect") {
                                Task { await model.connect(server: server, network: cidr) }
                            }.disabled(model.busy || ApprovedNetwork(cidr) == nil || Endpoint(server) == nil)
                        } else {
                            Button("Disconnect", role: .destructive) { model.disconnect() }
                                .disabled(model.status == .disconnecting)
                        }
                    } header: {
                        Text("Virtual network")
                    } footer: {
                        Text("Add this device and a peer in the server console. Enter the exact mesh CIDR. Only individual peers in that network use the tunnel.")
                    }
                }

                if model.status == .connected {
                    Section("Current session") {
                        if let summary = model.summary {
                            LabeledContent("Virtual address", value: summary.address)
                            LabeledContent("Peers", value: String(summary.peers))
                            LabeledContent("Core drops", value: String(summary.coreDrops))
                            LabeledContent("Adapter rejections", value: String(summary.adapterRejects))
                        }
                        Button("Refresh") { model.refresh() }
                    }
                }

                if let notice = model.notice {
                    Text(notice).foregroundStyle(.red)
                }
            }
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .navigationTitle("FRP.HK")
            .task { await model.load() }
            .onReceive(NotificationCenter.default.publisher(for: .NEVPNStatusDidChange)) { _ in
                model.refresh()
            }
        }
    }
}
