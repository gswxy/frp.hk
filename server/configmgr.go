package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/util"
	"github.com/gswxy/frp.hk/server/store"
)

// appSpec is shared by API validation, route activation and device config.
// Stored secret hashes never belong in a device document.
func appSpec(a *store.App) config.AppSpec {
	return config.AppSpec{
		ID:         a.ID,
		Name:       a.Name,
		Kind:       a.Kind,
		Local:      a.LocalAddr,
		RemotePort: a.RemotePort,
		SubDomain:  a.SubDomain,
		Domains:    a.Domains,
		MaxMbps:    a.MaxMbps,
		P2PEnabled: a.P2PEnabled && !a.P2PHideOrigin,
		Health:     config.Health{Enabled: a.HealthEnabled, IntervalSec: a.HealthInterval},
	}
}

// buildConfig renders the authoritative configuration document for a device.
func (s *Server) buildConfig(deviceID string) ([]byte, error) {
	device, err := s.st.GetDevice(deviceID)
	if err != nil {
		return nil, err
	}
	doc := config.Document{Version: device.ConfigVersion}
	apps, err := s.st.ListAppsByDevice(deviceID)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		if !a.Enabled {
			continue
		}
		spec := appSpec(a)
		if err := spec.Validate(); err != nil {
			// A legacy row must not prevent authentication or config sync.
			// Bound diagnostics even if the rejected field was very large.
			doc.AppErrors = append(doc.AppErrors, protocol.AppError{
				ID: a.ID, Code: protocol.CodeConfigInvalid, Message: fmt.Sprintf("%.256s", err),
			})
			continue
		}
		doc.Apps = append(doc.Apps, spec)
	}
	visitors, err := s.st.ListVisitorsByDevice(deviceID)
	if err != nil {
		return nil, err
	}
	for _, v := range visitors {
		if !v.Enabled {
			continue
		}
		doc.Visitors = append(doc.Visitors, config.VisitorSpec{
			ID:             v.ID,
			Name:           v.Name,
			TargetDeviceID: v.TargetDeviceID,
			TargetAppID:    v.TargetAppID,
			Secret:         "",
			BindAddr:       v.BindAddr,
			LocalPort:      v.LocalPort,
		})
	}
	// Mesh section: rendered for member devices when the network is on.
	if m := s.meshMgr.Render(deviceID); m != nil {
		doc.Mesh = m
	}
	// Browser smart-direct token key: only when some local HTTP app uses
	// it (keeps unrelated documents free of secrets).
	for _, a := range doc.Apps {
		if a.Kind == config.KindHTTP && a.P2PEnabled {
			if key, err := s.webaccel.p2pKey(); err == nil {
				doc.WebP2PKey = base64.RawStdEncoding.EncodeToString(key)
			}
			break
		}
	}
	return config.MarshalDocument(&doc)
}

// PushConfig bumps the device version, persists a snapshot and delivers it
// to the device when online. Returns the new version.
func (s *Server) PushConfig(deviceID string) (int64, error) {
	version, err := s.st.BumpConfigVersion(deviceID)
	if err != nil {
		return 0, err
	}
	payload, err := s.buildConfigWithVersion(deviceID, version)
	if err != nil {
		return 0, err
	}
	if err := s.st.SaveConfigSnapshot(deviceID, version, payload); err != nil {
		return 0, err
	}
	if ds := s.sessions.Get(deviceID); ds != nil {
		if err := ds.sess.Send(protocol.TypeConfigSync, &protocol.ConfigSync{Version: version, Config: payload}); err != nil {
			return version, fmt.Errorf("push to device: %w", err)
		}
	}
	return version, nil
}

// buildConfigWithVersion renders the document with an explicit version
// (used right after bumping, before the device row is re-read).
func (s *Server) buildConfigWithVersion(deviceID string, version int64) ([]byte, error) {
	payload, err := s.buildConfig(deviceID)
	if err != nil {
		return nil, err
	}
	// Patch the version field; the document is small so re-render is fine.
	doc, err := config.UnmarshalDocument(payload)
	if err != nil {
		return nil, err
	}
	doc.Version = version
	return config.MarshalDocument(doc)
}

// HashSecret derives the stored form of an application access secret.
// The salt comes from server settings so equal secrets never produce equal
// hashes across installations.
func (s *Server) HashSecret(secret string) (string, error) {
	salt, err := s.st.Setting("secret_salt")
	if errors.Is(err, store.ErrNotFound) {
		raw, rerr := util.RandomToken(32)
		if rerr != nil {
			return "", rerr
		}
		if serr := s.st.SetSetting("secret_salt", raw); serr != nil {
			return "", serr
		}
		salt = raw
	} else if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(salt + ":" + secret))
	return hex.EncodeToString(sum[:]), nil
}

// GenerateSecret returns a fresh high-entropy access secret.
func GenerateSecret() (string, error) {
	return util.RandomToken(24)
}
