package protocol

// Error codes are stable, language-neutral identifiers. The web console and
// clients map them to localized human-readable messages; raw server strings
// are technical details, not user-facing copy.

// Error codes shared by the wire protocol and the HTTP API.
const (
	CodeOK               = ""
	CodeAuthFailed       = "auth.failed"          // signature or identity mismatch
	CodeAuthRevoked      = "auth.device_revoked"  // device was revoked by admin
	CodeAuthUnsupported  = "auth.unsupported"     // unsupported protocol/client version
	CodeEnrollInvalid    = "enroll.token_invalid" // token unknown/expired/used
	CodeEnrollLimit      = "enroll.limit"         // device quota reached
	CodeConfigInvalid    = "config.invalid"
	CodePortUnavailable  = "port.unavailable"
	CodeDeviceOffline    = "device.offline"
	CodeAppNotFound      = "app.not_found"
	CodeAppDisabled      = "app.disabled"
	CodeLocalUnreachable = "app.local_unreachable" // provider could not reach its local application
	CodeSecretMismatch   = "secret.mismatch"
	CodeVisitorDenied    = "visitor.denied"
	CodeServerBusy       = "server.busy"
	CodeInternal         = "internal.error"
	CodeP2PDenied        = "p2p.denied"   // direct connection not allowed for this pairing
	CodeP2PUnavailable   = "p2p.unavailable" // peer cannot do direct connections right now
)

// NAT classes reported in PathReport. The classification intentionally
// stays coarse: it only needs to answer "how likely is UDP hole punching
// with this peer", not paint a full NAT taxonomy.
const (
	NATPublic         = "public"          // own address is the public endpoint
	NATFullCone       = "full_cone"       // same mapping, accepts any source (easy)
	NATRestrictedCone = "restricted_cone" // same mapping, accepts any port from contacted hosts
	NATPortRestricted = "port_restricted" // same mapping, source port must match (common, punchable)
	NATSymmetric      = "symmetric"       // per-destination mapping (hard, needs birthday tricks)
	NATUnknown        = "unknown"
)

// ErrorBody is the payload of a TypeError frame.
type ErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message,omitempty"` // technical detail, not for end users
	Reference string `json:"ref,omitempty"`     // app/visitor ID the error refers to
}

// EnrollRequest binds a new device. The client generates its identity key
// locally and proves possession of a one-time enrollment token over TLS.
type EnrollRequest struct {
	Token    string `json:"token"`
	Name     string `json:"name"`
	PubKey   []byte `json:"pubkey"` // ed25519 public key (32 bytes)
	Platform string `json:"platform"`
	Arch     string `json:"arch"`
	Version  string `json:"version"`
}

// EnrollReply returns the permanent device identity and the server TLS
// certificate fingerprint the client must pin on subsequent connections.
type EnrollReply struct {
	OK          bool   `json:"ok"`
	Code        string `json:"code,omitempty"`
	DeviceID    string `json:"device_id,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"` // hex sha256 of server cert DER
}

// AuthRequest identifies a previously enrolled device.
type AuthRequest struct {
	DeviceID      string `json:"device_id"`
	Platform      string `json:"platform"`
	Arch          string `json:"arch"`
	Version       string `json:"version"`
	ConfigVersion int64  `json:"config_version"` // last applied config version
}

// AuthChallenge carries a fresh single-use nonce.
type AuthChallenge struct {
	Nonce []byte `json:"nonce"`
}

// AuthProof carries the ed25519 signature over "frphk-auth/v1\x00" +
// deviceID + nonce.
type AuthProof struct {
	Signature []byte `json:"signature"`
}

// AuthReply completes authentication. Config is attached whenever the
// server holds a version newer than the one the client reported.
type AuthReply struct {
	OK            bool   `json:"ok"`
	Code          string `json:"code,omitempty"`
	ConfigVersion int64  `json:"config_version"`
	Config        []byte `json:"config,omitempty"` // JSON config document
}

// ConfigSync pushes an authoritative configuration to a device.
type ConfigSync struct {
	Version int64  `json:"version"`
	Config  []byte `json:"config"`
}

// AppError reports one application that failed to apply on the client.
type AppError struct {
	ID      string `json:"id"`
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// ConfigAck tells the server which config version actually took effect.
// A version that fails entirely must NOT be acknowledged; the client keeps
// its previous known-good configuration and reports errors instead.
type ConfigAck struct {
	Version int64      `json:"version"`
	OK      bool       `json:"ok"`
	Errors  []AppError `json:"errors,omitempty"`
}

// App states reported by the client. Distinguishing these states is what
// lets the console show truth instead of optimism:
//   - running: forwarding is active
//   - error:   client could not establish or lost the local connection
//   - stopped: app disabled or device intentionally not serving it
const (
	StateRunning = "running"
	StateError   = "error"
	StateStopped = "stopped"
)

// AppStatus is one application's runtime status on a device.
type AppStatus struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	LocalOK bool   `json:"local_ok"` // latest local health-check result
}

// StatusReport carries the full per-app status from one device.
type StatusReport struct {
	Apps []AppStatus `json:"apps"`
}

// VisitorOpen is sent by a visitor client when a local user connects to the
// private-access listener. ConnID correlates the reply and data stream.
type VisitorOpen struct {
	VisitorID string `json:"visitor_id"`
	ConnID    string `json:"conn_id"`
}

// VisitorReply authorizes or rejects a private access request. On success
// the server bridges a data stream (header Visitor=ConnID) on the visitor
// session to a data stream on the provider session.
type VisitorReply struct {
	ConnID string `json:"conn_id"`
	OK     bool   `json:"ok"`
	Code   string `json:"code,omitempty"`
}

// DataReady is sent by the provider device after it dialed (or failed to
// dial) the local application for a forwarded stream. The server uses it
// to open the visitor side deterministically instead of racing: "ok"
// means bytes written into this stream reach the local application.
type DataReady struct {
	ConnID  string `json:"conn"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// HalfClose signals EOF on one direction of a relayed private-access
// stream. The smux relay has no wire-level half-close, so the visitor
// sends this control frame when the local side finished uploading; the
// provider then half-closes its LOCAL application socket, letting
// echo-style flows drain their replies before teardown.
type HalfClose struct {
	ConnID string `json:"conn"`
}

// ---- hybrid kernel: path discovery, direct links, web P2P -----------------

// PathReport is the client's connectivity snapshot. PublicV4/PublicV6 are
// the endpoints the server observed on the UDP probe socket; Candidates
// are local interface addresses usable on a shared LAN. NATClass uses the
// coarse classes above.
type PathReport struct {
	HasV4        bool     `json:"has_v4"`
	HasV6        bool     `json:"has_v6"`
	PublicV4     string   `json:"public_v4,omitempty"` // ip:port as seen by the server
	PublicV6     string   `json:"public_v6,omitempty"`
	NATClass     string   `json:"nat_class,omitempty"`
	Candidates   []string `json:"candidates,omitempty"` // host candidates (LAN addresses)
	ClientVersion string `json:"client_version,omitempty"`
}

// PeerNegotiate asks the server to set up a direct path to another device
// for one purpose. The server decides whether both sides may try hole
// punching, must use the server relay, or are refused outright.
type PeerNegotiate struct {
	PeerID  string `json:"peer_id"`
	Purpose string `json:"purpose"` // "stcp" or "mesh"
	AppID   string `json:"app,omitempty"`   // stcp: target application
	Token   string `json:"token,omitempty"` // stcp: reuse pairing proof
}

// PeerGrant is the server's coordination decision, sent to both devices.
// Direct mode carries everything the peers need to authenticate each
// other; relay mode pre-provisions a bridge so either side can attach a
// stream and be matched with its counterpart.
type PeerGrant struct {
	GrantID     string   `json:"grant_id"`
	PeerID      string   `json:"peer_id"` // the OTHER device
	Purpose     string   `json:"purpose"`
	AppID       string   `json:"app,omitempty"` // stcp provider-side allowlist
	Mode        string   `json:"mode"` // "direct", "relay" or "deny"
	Reason      string   `json:"reason,omitempty"`
	PeerPubKey  []byte   `json:"peer_pub_key,omitempty"`
	PeerCandidates []string `json:"peer_candidates,omitempty"`
	MyObserved  []string `json:"my_observed,omitempty"` // this device as seen by the server
	RelayID     string   `json:"relay_id,omitempty"`    // relay: stream correlation id
	ExpiresAt   int64    `json:"expires_at"`            // grant validity window (unix)
	// WebRTC answer-side only: browser session this grant belongs to.
	WebSession string `json:"web_session,omitempty"`
}

// PeerPunch is the signed UDP packet exchanged between devices during
// hole punching (framed binary, not JSON — see punch package). It is
// defined here so both sides agree on the signing input.
type PeerPunch struct {
	Magic   string // "FRPHPUNCH1"
	Sender  string // sender device id
	GrantID string
	Nonce   []byte
}

// PeerState reports one direct link's health to the server so the console
// can show the truth about connection paths.
type PeerState struct {
	PeerID   string `json:"peer_id"`
	Purpose  string `json:"purpose"`
	Path     string `json:"path"` // "direct" | "relay" | "quic"
	RTTms    int    `json:"rtt_ms,omitempty"`
	BytesIn  int64  `json:"bytes_in,omitempty"`
	BytesOut int64  `json:"bytes_out,omitempty"`
	State    string `json:"state"` // "up" | "down" | "fallback"
	Reason   string `json:"reason,omitempty"`
}

// PathStateReport carries all direct-link states from one device.
type PathStateReport struct {
	Peers []PeerState `json:"peers"`
}

// WebSignal relays WebRTC signaling between the server and the provider
// device for browser-initiated direct connections. SDP messages are
// opaque blobs from the device's perspective.
type WebSignal struct {
	SessionID string `json:"session_id"`
	AppID     string `json:"app_id"`
	Kind      string `json:"kind"` // "offer" | "answer"
	SDP       string `json:"sdp,omitempty"`
	Error     string `json:"error,omitempty"`
}

// WebStat reports browser direct-connection statistics from a provider
// device. All numbers come from real traffic counters.
type WebStat struct {
	AppID        string `json:"app_id"`
	Sessions     int64  `json:"sessions"`      // direct sessions opened
	Failed       int64  `json:"failed"`        // negotiations that fell back
	Active       int    `json:"active"`        // currently open direct channels
	BytesDirect  int64  `json:"bytes_direct"`  // served over direct channels
	RTTms        int    `json:"rtt_ms,omitempty"`
	LastFallback string `json:"last_fallback,omitempty"` // why the last session fell back
}

