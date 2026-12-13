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
