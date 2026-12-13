package server

import (
	"encoding/json"
	"net/http"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
)

// Hybrid-kernel console APIs: the virtual network and the direct-path
// statistics. Handlers mirror the style of api.go (authed wrapper, plain
// JSON bodies, stable error codes).

func (s *Server) registerKernelAPI(mux *http.ServeMux) {
	// Virtual network (mesh)
	mux.HandleFunc("GET /api/mesh", s.authed(s.handleMeshGet))
	mux.HandleFunc("POST /api/mesh/enabled", s.authed(s.handleMeshEnabled))
	mux.HandleFunc("POST /api/mesh/params", s.authed(s.handleMeshParams))
	mux.HandleFunc("POST /api/mesh/acls", s.authed(s.handleMeshACLs))
	mux.HandleFunc("POST /api/mesh/members", s.authed(s.handleMeshJoin))
	mux.HandleFunc("DELETE /api/mesh/members/{id}", s.authed(s.handleMeshLeave))
	mux.HandleFunc("POST /api/mesh/members/{id}/routes", s.authed(s.handleMeshRoutes))

	// Direct-path observability (browser smart direct + peer links)
	mux.HandleFunc("GET /api/stats/direct", s.authed(s.handleStatsDirect))
}

func (s *Server) handleMeshGet(w http.ResponseWriter, r *http.Request) {
	view := s.meshMgr.Snapshot()
	if view == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "members": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleMeshEnabled(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	if err := s.meshMgr.SetEnabled(req.Enabled); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMeshParams(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CIDR      string `json:"cidr"`
		MTU       int    `json:"mtu"`
		RelayOnly bool   `json:"relay_only"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	if err := s.meshMgr.SetParams(req.CIDR, req.MTU, req.RelayOnly); err != nil {
		apiError(w, http.StatusBadRequest, protocol.CodeConfigInvalid, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMeshACLs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ACLs []config.MeshACLRule `json:"acls"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	if err := s.meshMgr.SetACLs(req.ACLs); err != nil {
		apiError(w, http.StatusBadRequest, protocol.CodeConfigInvalid, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMeshJoin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID string `json:"device_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DeviceID == "" {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	ip, err := s.meshMgr.Join(req.DeviceID)
	if err != nil {
		apiError(w, http.StatusBadRequest, protocol.CodeConfigInvalid, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "virtual_ip": ip})
}

func (s *Server) handleMeshLeave(w http.ResponseWriter, r *http.Request) {
	if err := s.meshMgr.Leave(r.PathValue("id")); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMeshRoutes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Subnets []string `json:"subnets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	if err := s.meshMgr.SetRoutes(r.PathValue("id"), req.Subnets); err != nil {
		apiError(w, http.StatusBadRequest, protocol.CodeConfigInvalid, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// DirectStatsView is the console's connection-truth panel.
type DirectStatsView struct {
	Paths map[string]*PathInfo             `json:"paths"` // deviceID → NAT/connectivity
	Peers map[string][]protocol.PeerState  `json:"peers"` // deviceID → direct links
	Web   map[string]*protocol.WebStat     `json:"web"`   // appID → browser direct stats
	Relay struct {
		Grants int `json:"grants"`
		Active int `json:"active_relay_half_bridges"`
	} `json:"relay"`
}

func (s *Server) handleStatsDirect(w http.ResponseWriter, r *http.Request) {
	view := DirectStatsView{
		Paths: s.stat.PathSnapshot(),
		Peers: s.stat.PeerSnapshot(),
		Web:   map[string]*protocol.WebStat{},
	}
	apps, err := s.st.ListAllApps()
	if err == nil {
		for _, a := range apps {
			if a.P2PEnabled {
				view.Web[a.ID] = s.webaccel.StatsFor(a.ID)
			}
		}
	}
	view.Relay.Grants, view.Relay.Active = s.peers.StatsSnapshot()
	writeJSON(w, http.StatusOK, view)
}
