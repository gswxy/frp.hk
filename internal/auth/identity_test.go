package auth

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProofSignVerify(t *testing.T) {
	id, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	sig := SignProof(id.Priv, id.DeviceID, nonce)
	if !VerifyProof(id.Pub, id.DeviceID, nonce, sig) {
		t.Fatal("valid proof rejected")
	}
	// Wrong device ID.
	if VerifyProof(id.Pub, "other-device", nonce, sig) {
		t.Fatal("proof accepted for wrong device ID")
	}
	// Wrong nonce (replay).
	nonce2, _ := NewNonce()
	if VerifyProof(id.Pub, id.DeviceID, nonce2, sig) {
		t.Fatal("proof replay accepted")
	}
	// Tampered signature.
	sig[0] ^= 0xff
	if VerifyProof(id.Pub, id.DeviceID, nonce, sig) {
		t.Fatal("tampered proof accepted")
	}
}

func TestSaveLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "device.key")
	id, generated, err := LoadOrGenerate(path)
	if err != nil || !generated {
		t.Fatalf("first load: generated=%v err=%v", generated, err)
	}
	again, generated, err := LoadOrGenerate(path)
	if err != nil || generated {
		t.Fatalf("second load: generated=%v err=%v", generated, err)
	}
	if id.Priv.Equal(again.Priv) != true {
		t.Fatal("key changed across loads")
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode = %v, want 0600", st.Mode().Perm())
	}
}

func TestCorruptedKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "device.key")
	if err := os.WriteFile(path, []byte("not-base64!!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrGenerate(path); err == nil {
		t.Fatal("corrupted key file must error, not silently regenerate")
	}
}
