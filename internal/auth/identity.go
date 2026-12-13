// Package auth implements device identity: local ed25519 keypairs and the
// challenge/response proof used to authenticate a device to the server.
//
// Trust model:
//   - The private key never leaves the device; it lives in a 0600 file in
//     the client state directory.
//   - Enrollment happens once over TLS with a short-lived, single-use
//     token issued by the server administrator.
//   - Every subsequent connection proves key possession by signing a
//     fresh server nonce; replays cannot reuse a signature.
package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ProofContext prefixes every challenge signing input. It prevents a
// captured signature from being valid in any other protocol context.
const ProofContext = "frphk-auth/v1\x00"

// Identity is a device identity.
type Identity struct {
	DeviceID string
	Priv     ed25519.PrivateKey
	Pub      ed25519.PublicKey
}

// Generate creates a fresh device identity with a random ID.
func Generate() (*Identity, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("auth: generate key: %w", err)
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	return &Identity{
		DeviceID: fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16]),
		Priv:     priv,
		Pub:      pub,
	}, nil
}

// SignProof signs "frphk-auth/v1\x00" + deviceID + nonce.
func SignProof(priv ed25519.PrivateKey, deviceID string, nonce []byte) []byte {
	msg := append([]byte(ProofContext), []byte(deviceID)...)
	msg = append(msg, nonce...)
	return ed25519.Sign(priv, msg)
}

// VerifyProof checks a proof produced by SignProof.
func VerifyProof(pub ed25519.PublicKey, deviceID string, nonce, sig []byte) bool {
	if len(sig) != ed25519.SignatureSize || len(nonce) < 16 {
		return false
	}
	msg := append([]byte(ProofContext), []byte(deviceID)...)
	msg = append(msg, nonce...)
	return ed25519.Verify(pub, msg, sig)
}

// NewNonce returns a cryptographically random challenge nonce.
func NewNonce() ([]byte, error) {
	n := make([]byte, 32)
	if _, err := rand.Read(n); err != nil {
		return nil, err
	}
	return n, nil
}

// Save writes the identity to keyPath with 0600 permissions.
func Save(id *Identity, keyPath string) error {
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return err
	}
	data := base64.StdEncoding.EncodeToString(id.Priv)
	return os.WriteFile(keyPath, []byte(data), 0o600)
}

// LoadOrGenerate loads the identity from keyPath, creating a new one when
// the file does not exist.
func LoadOrGenerate(keyPath string) (*Identity, bool, error) {
	data, err := os.ReadFile(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		id, err := Generate()
		if err != nil {
			return nil, false, err
		}
		if err := Save(id, keyPath); err != nil {
			return nil, false, err
		}
		return id, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	priv, err := base64.StdEncoding.DecodeString(string(data))
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		return nil, false, errors.New("auth: device key file is corrupted")
	}
	return &Identity{
		DeviceID: "", // filled from persisted state
		Priv:     ed25519.PrivateKey(priv),
		Pub:      ed25519.PrivateKey(priv).Public().(ed25519.PublicKey),
	}, false, nil
}
