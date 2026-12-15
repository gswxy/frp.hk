package client

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"runtime"
	"time"

	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/gswxy/frp.hk/internal/version"
)

// Enroll binds this device to the server using a one-time enrollment token
// issued by the server console.
//
// The server certificate fingerprint is pinned. When the caller supplies
// it (recommended; the console shows it next to the install command), the
// connection is verified against it. Without it the presented certificate
// is trusted on first use — an attacker in the network path at enrollment
// time could impersonate the server, so supplying the fingerprint is
// strongly recommended for security-sensitive deployments.
func (c *Client) Enroll(ctx context.Context, server, token, fingerprint, name string) error {
	if server == "" {
		return errors.New("enroll: server address required")
	}
	if token == "" {
		return errors.New("enroll: enrollment token required")
	}
	if fingerprint != "" {
		if _, err := transport.ParseFingerprint(fingerprint); err != nil {
			return err
		}
	}

	tlsCfg, err := transport.ClientTLSConfig(fingerprint)
	if fingerprint == "" {
		// TOFU for convenience; the server's actual fingerprint is pinned
		// from the reply below.
		tlsCfg, err = trustOnFirstUseConfig()
	}
	if err != nil {
		return err
	}

	dialer := net.Dialer{Timeout: 15 * time.Second}
	raw, err := dialer.DialContext(ctx, "tcp", server)
	if err != nil {
		return fmt.Errorf("dial server: %w", err)
	}
	defer raw.Close()
	stopClose := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stopClose()
	tlsConn := tls.Client(raw, tlsCfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("tls handshake: %w", err)
	}
	sess, err := transport.DialSession(tlsConn)
	if err != nil {
		return err
	}
	defer sess.Close()

	req := protocol.EnrollRequest{
		Token:    token,
		Name:     name,
		PubKey:   c.ident.Pub,
		Platform: runtime.GOOS,
		Arch:     runtime.GOARCH,
		Version:  version.Full(),
	}
	if err := sess.Send(protocol.TypeEnrollRequest, &req); err != nil {
		return err
	}
	replyF, err := expectFrame(sess, protocol.TypeEnrollReply)
	if err != nil {
		return err
	}
	var reply protocol.EnrollReply
	if err := protocol.Unmarshal(replyF.Body, &reply); err != nil {
		return err
	}
	if !reply.OK {
		switch reply.Code {
		case protocol.CodeEnrollInvalid:
			return errors.New("enroll: token is invalid, already used, or expired; issue a new one in the server console")
		default:
			return fmt.Errorf("enroll: server rejected enrollment (%s)", reply.Code)
		}
	}

	c.st.DeviceID = reply.DeviceID
	c.st.Fingerprint = reply.Fingerprint
	c.ident.DeviceID = reply.DeviceID
	c.cfg.Server = server
	c.cfg.Fingerprint = reply.Fingerprint
	c.cfg.Name = name
	// Transport/p2p preferences come from the CLI and persist verbatim.
	if c.cfg.Transport != "" && c.cfg.Transport != "tcp" && c.cfg.Transport != "quic" {
		c.cfg.Transport = "tcp"
	}
	if err := c.saveState(); err != nil {
		return err
	}
	if err := c.saveConfigFile(); err != nil {
		return err
	}
	c.log.Info("enrolled", "device", reply.DeviceID, "server", server)
	return nil
}

// Unenroll clears the local identity (used when a device is re-bound).
func (c *Client) Unenroll() error {
	c.st = state{}
	return c.saveState()
}

// DeviceID returns the enrolled device identifier.
func (c *Client) DeviceID() string { return c.st.DeviceID }

// trustOnFirstUseConfig accepts any server certificate; used only when the
// operator explicitly enrolls without a fingerprint.
func trustOnFirstUseConfig() (*tls.Config, error) {
	return &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}, nil //nolint:gosec // documented TOFU path
}
