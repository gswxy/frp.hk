package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/util"
	"github.com/gswxy/frp.hk/internal/version"
	"github.com/gswxy/frp.hk/server/store"
)

// Session cookie and CSRF header names. The custom header is required on
// every mutating request: cross-site forms cannot set it, which backs up
// the SameSite=Strict cookie.
const (
	sessionCookie   = "frphk_session"
	csrfHeader      = "X-FRPHK-Requested-By"
	csrfHeaderValue = "console"
	sessionTTL      = 12 * time.Hour
)

// apiError is the JSON error envelope. `code` is stable and localized by
// the console; `message` is a technical detail.
func apiError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// startWeb starts the admin API and embedded console.
func (s *Server) startWeb(ctx context.Context, errCh chan<- error) error {
	mux := http.NewServeMux()
	s.registerAPI(mux)
	mux.Handle("/", s.consoleHandler())

	s.webSrv = &http.Server{
		Addr:              s.cfg.Server.WebBind,
		Handler:           mux,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ln, err := net.Listen("tcp", s.cfg.Server.WebBind)
	if err != nil {
		return fmt.Errorf("server: web bind %s: %w", s.cfg.Server.WebBind, err)
	}
	s.log.Info("admin console listening", "addr", s.cfg.Server.WebBind)
	go func() {
		if err := s.webSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			select {
			case errCh <- fmt.Errorf("server: web: %w", err):
			default:
			}
		}
	}()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.webSrv.Shutdown(shutdownCtx)
	}()
	return nil
}

// registerAPI wires all management endpoints.
func (s *Server) registerAPI(mux *http.ServeMux) {
	// Unauthenticated
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("POST /api/setup", s.rateLimited(s.handleSetup, "setup", 5, time.Minute))
	mux.HandleFunc("POST /api/login", s.rateLimited(s.handleLogin, "login", 5, time.Minute))
	mux.HandleFunc("POST /api/logout", s.handleLogout)

	// Authenticated
	mux.HandleFunc("GET /api/overview", s.authed(s.handleOverview))
	mux.HandleFunc("GET /api/stats/live", s.authed(s.handleStatsLive))
	mux.HandleFunc("GET /api/server-info", s.authed(s.handleServerInfo))
	mux.HandleFunc("POST /api/password", s.authed(s.handlePassword))

	mux.HandleFunc("POST /api/devices/token", s.authed(s.handleCreateEnrollToken))
	mux.HandleFunc("POST /api/devices/{id}/rename", s.authed(s.handleDeviceRename))
	mux.HandleFunc("POST /api/devices/{id}/revoke", s.authed(s.handleDeviceRevoke))
	mux.HandleFunc("DELETE /api/devices/{id}", s.authed(s.handleDeviceDelete))

	mux.HandleFunc("POST /api/apps", s.authed(s.handleAppCreate))
	mux.HandleFunc("POST /api/apps/{id}", s.authed(s.handleAppUpdate))
	mux.HandleFunc("POST /api/apps/{id}/enable", s.authed(s.handleAppEnable(true)))
	mux.HandleFunc("POST /api/apps/{id}/disable", s.authed(s.handleAppEnable(false)))
	mux.HandleFunc("DELETE /api/apps/{id}", s.authed(s.handleAppDelete))

	mux.HandleFunc("POST /api/visitors", s.authed(s.handleVisitorCreate))
	mux.HandleFunc("POST /api/visitors/{id}", s.authed(s.handleVisitorUpdate))
	mux.HandleFunc("POST /api/visitors/{id}/enable", s.authed(s.handleVisitorEnable(true)))
	mux.HandleFunc("POST /api/visitors/{id}/disable", s.authed(s.handleVisitorEnable(false)))
	mux.HandleFunc("DELETE /api/visitors/{id}", s.authed(s.handleVisitorDelete))

	mux.HandleFunc("POST /api/settings", s.authed(s.handleSettings))
	mux.HandleFunc("GET /api/backup", s.authed(s.handleBackup))

	s.registerKernelAPI(mux)
}

// ---- auth middleware ----------------------------------------------------

type apiHandler = func(w http.ResponseWriter, r *http.Request)

func (s *Server) authed(h apiHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			apiError(w, http.StatusUnauthorized, "auth.required", "")
			return
		}
		sum := sha256Hex(c.Value)
		ok, err := s.st.SessionValid(sum)
		if err != nil || !ok {
			apiError(w, http.StatusUnauthorized, "auth.required", "")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get(csrfHeader) != csrfHeaderValue {
				apiError(w, http.StatusForbidden, "csrf.required", "")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && !s.sameOrigin(r, origin) {
				apiError(w, http.StatusForbidden, "csrf.origin", "")
				return
			}
		}
		h(w, r)
	}
}

func (s *Server) sameOrigin(r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := r.Host
	ou := u.Hostname()
	op := u.Port()
	wantPort := ""
	if _, p, err := net.SplitHostPort(host); err == nil {
		wantPort = p
	}
	if (op == "" || op == wantPort) && ou == hostOnly(host) {
		return true
	}
	return false
}

func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// rateLimited wraps a handler with a simple per-IP sliding window limiter
// for brute-force-prone endpoints.
func (s *Server) rateLimited(h apiHandler, bucket string, max int, window time.Duration) http.HandlerFunc {
	var mu sync.Mutex
	hits := map[string][]time.Time{}
	return func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		mu.Lock()
		now := time.Now()
		list := hits[ip]
		fresh := list[:0]
		for _, t := range list {
			if now.Sub(t) < window {
				fresh = append(fresh, t)
			}
		}
		if len(fresh) >= max {
			hits[ip] = fresh
			mu.Unlock()
			apiError(w, http.StatusTooManyRequests, "ratelimit.exceeded", "")
			return
		}
		hits[ip] = append(fresh, now)
		mu.Unlock()
		h(w, r)
	}
}

// ---- session management ---------------------------------------------------

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) error {
	token, err := util.RandomToken(32)
	if err != nil {
		return err
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if err := s.st.CreateSession(sha256Hex(token), ip, sessionTTL); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	return nil
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.st.DeleteSession(sha256Hex(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- unauthenticated endpoints --------------------------------------------

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	setupRequired := false
	if _, err := s.st.Setting("admin_password_hash"); errors.Is(err, store.ErrNotFound) {
		setupRequired = true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"setup_required": setupRequired,
		"version":        version.Full(),
		"fingerprint":    s.fingerprint,
	})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	code := s.setupCode.Load()
	if code == nil || subtle.ConstantTimeCompare([]byte(req.Code), []byte(*code)) != 1 {
		apiError(w, http.StatusForbidden, "setup.code_invalid", "")
		return
	}
	if len(req.Password) < 10 {
		apiError(w, http.StatusBadRequest, "password.too_short", "minimum 10 characters")
		return
	}
	hash, err := argon2idHash(req.Password)
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if err := s.st.SetSetting("admin_password_hash", hash); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	s.setupCode.Store(nil)
	if err := s.createSession(w, r); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	s.log.Info("admin setup completed", "remote", r.RemoteAddr)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	hash, err := s.st.Setting("admin_password_hash")
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusConflict, "setup.required", "")
		return
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if !argon2idVerify(hash, req.Password) {
		s.log.Warn("failed admin login", "remote", r.RemoteAddr)
		apiError(w, http.StatusUnauthorized, "auth.failed", "")
		time.Sleep(300 * time.Millisecond) // constant-ish cost + slow brute force
		return
	}
	if err := s.createSession(w, r); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	hash, err := s.st.Setting("admin_password_hash")
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if !argon2idVerify(hash, req.Current) {
		apiError(w, http.StatusUnauthorized, "auth.failed", "")
		return
	}
	if len(req.New) < 10 {
		apiError(w, http.StatusBadRequest, "password.too_short", "")
		return
	}
	newHash, err := argon2idHash(req.New)
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if err := s.st.SetSetting("admin_password_hash", newHash); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- overview --------------------------------------------------------------

// DeviceView, AppView, VisitorView mirror DB rows plus live state for the
// console. Shape and field names are the API contract with the web client.

type DeviceView struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Platform      string `json:"platform"`
	Arch          string `json:"arch"`
	Version       string `json:"version"`
	Note          string `json:"note"`
	Online        bool   `json:"online"`
	RTTms         int64  `json:"rtt_ms"`
	ConfigVersion int64  `json:"config_version"`
	AppliedVer    int64  `json:"applied_version"`
	LastSeen      int64  `json:"last_seen"`
	CreatedAt     int64  `json:"created_at"`
	Revoked       bool   `json:"revoked"`
}

type AccessView struct {
	// Host is the public hostname clients should use.
	Host string `json:"host"`
	// Port is the public port for tcp/udp/tls apps.
	Port int `json:"port,omitempty"`
	// URL is the full access URL for http apps.
	URL string `json:"url,omitempty"`
	// HTTPS is true when the http app is reachable through the https door.
	HTTPS bool `json:"https"`
}

type AppView struct {
	MaxMbps       int               `json:"max_mbps"`
	Health        bool              `json:"health"`
	ID            string            `json:"id"`
	DeviceID      string            `json:"device_id"`
	Name          string            `json:"name"`
	Kind          config.Kind       `json:"kind"`
	LocalAddr     string            `json:"local_addr"`
	RemotePort    int               `json:"remote_port"`
	SubDomain     string            `json:"subdomain"`
	Domains       []string          `json:"domains"`
	Enabled       bool              `json:"enabled"`
	P2PEnabled    bool              `json:"p2p_enabled"`
	P2PHideOrigin bool              `json:"p2p_hide_origin"`
	Access        AccessView        `json:"access"`
	Status        AppStatView       `json:"status"`
	WebStat       *protocol.WebStat `json:"web_stat,omitempty"`
	CreatedAt     int64             `json:"created_at"`
}

type VisitorView struct {
	ID             string `json:"id"`
	DeviceID       string `json:"device_id"`
	DeviceName     string `json:"device_name"`
	Name           string `json:"name"`
	TargetDeviceID string `json:"target_device_id"`
	TargetAppName  string `json:"target_app_name"`
	BindAddr       string `json:"bind_addr"`
	LocalPort      int    `json:"local_port"`
	Enabled        bool   `json:"enabled"`
	CreatedAt      int64  `json:"created_at"`
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	devices, err := s.st.ListDevices()
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, err.Error())
		return
	}
	dvs := make([]DeviceView, 0, len(devices))
	for _, d := range devices {
		ds := s.sessions.Get(d.ID)
		v := DeviceView{
			ID: d.ID, Name: d.Name, Platform: d.Platform, Arch: d.Arch,
			Version: d.Version, Note: d.Note, Online: ds != nil,
			ConfigVersion: d.ConfigVersion, LastSeen: d.LastSeen,
			CreatedAt: d.CreatedAt, Revoked: !d.Active(),
		}
		if ds != nil {
			v.AppliedVer = ds.AppliedVersion()
			v.RTTms = ds.RTTms()
		}
		dvs = append(dvs, v)
	}

	apps, err := s.st.ListAllApps()
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, err.Error())
		return
	}
	avs := make([]AppView, 0, len(apps))
	for _, a := range apps {
		avs = append(avs, s.appView(a))
	}

	visitors, err := s.st.ListAllVisitors()
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, err.Error())
		return
	}
	vvs := make([]VisitorView, 0, len(visitors))
	deviceNames := map[string]string{}
	for _, d := range devices {
		deviceNames[d.ID] = d.Name
	}
	for _, v := range visitors {
		targetName := ""
		if app, err := s.st.GetApp(v.TargetAppID); err == nil {
			targetName = app.Name
		}
		vvs = append(vvs, VisitorView{
			ID: v.ID, DeviceID: v.DeviceID, DeviceName: deviceNames[v.DeviceID],
			Name: v.Name, TargetDeviceID: v.TargetDeviceID, TargetAppName: targetName,
			BindAddr: v.BindAddr, LocalPort: v.LocalPort, Enabled: v.Enabled,
			CreatedAt: v.CreatedAt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"devices": dvs, "apps": avs, "visitors": vvs,
	})
}

// appStatus also covers stored apps excluded from the device document.
// Older clients cannot report these, and an old "running" report must
// never hide a current validation error.
func (s *Server) appStatus(a *store.App) AppStatView {
	status := s.stat.Snapshot(a.ID)
	if a.Enabled {
		if err := appSpec(a).Validate(); err != nil {
			status.State, status.LocalOK = protocol.StateError, false
			status.LastError = err.Error()
		}
	}
	return status
}

// appView renders one application with its real access address and status.
func (s *Server) appView(a *store.App) AppView {
	host := s.PublicHost()
	av := AppView{
		MaxMbps: a.MaxMbps, Health: a.HealthEnabled,
		ID: a.ID, DeviceID: a.DeviceID, Name: a.Name, Kind: a.Kind,
		LocalAddr: a.LocalAddr, RemotePort: a.RemotePort, SubDomain: a.SubDomain,
		Domains: a.Domains, Enabled: a.Enabled, CreatedAt: a.CreatedAt,
		P2PEnabled: a.P2PEnabled, P2PHideOrigin: a.P2PHideOrigin,
		Status: s.appStatus(a),
	}
	if a.P2PEnabled {
		av.WebStat = s.webaccel.StatsFor(a.ID)
	}
	switch a.Kind {
	case config.KindTCP, config.KindUDP, config.KindTLS:
		av.Access = AccessView{Host: host, Port: a.RemotePort}
	case config.KindHTTP:
		primary := ""
		https := s.cfg.Server.VhostHTTPSBind != ""
		scheme := "http://"
		if https {
			scheme = "https://"
		}
		if len(a.Domains) > 0 {
			primary = strings.TrimSuffix(a.Domains[0], ".")
		} else if a.SubDomain != "" && s.cfg.Server.SubdomainHost != "" {
			primary = a.SubDomain + "." + s.cfg.Server.SubdomainHost
		}
		av.Access = AccessView{Host: primary, URL: scheme + primary, HTTPS: https}
	case config.KindSTCP:
		av.Access = AccessView{} // reachable only through a visitor endpoint
	}
	return av
}

// PublicHost returns the externally visible host for access addresses.
func (s *Server) PublicHost() string {
	if v, err := s.st.Setting("public_host"); err == nil && v != "" {
		return v
	}
	if s.cfg.Server.SubdomainHost != "" {
		return s.cfg.Server.SubdomainHost
	}
	return "<server-address>"
}

func (s *Server) handleStatsLive(w http.ResponseWriter, r *http.Request) {
	apps, err := s.st.ListAllApps()
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	out := map[string]AppStatView{}
	for _, a := range apps {
		out[a.ID] = s.appStatus(a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out, "now": time.Now().Unix()})
}

func (s *Server) handleServerInfo(w http.ResponseWriter, r *http.Request) {
	sub, _ := s.st.Setting("public_host")
	writeJSON(w, http.StatusOK, map[string]any{
		"version":        version.Full(),
		"fingerprint":    s.fingerprint,
		"control_bind":   s.cfg.Server.Bind,
		"web_bind":       s.cfg.Server.WebBind,
		"vhost_http":     s.cfg.Server.VhostHTTPBind,
		"vhost_https":    s.cfg.Server.VhostHTTPSBind,
		"subdomain_host": s.cfg.Server.SubdomainHost,
		"public_host":    sub,
		"data_dir":       s.cfg.Server.DataDir,
	})
}

// ---- devices ----------------------------------------------------------------

func (s *Server) handleCreateEnrollToken(w http.ResponseWriter, r *http.Request) {
	token, err := util.RandomToken(24)
	if err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	ttl := 15 * time.Minute
	sum := sha256Hex(token)
	if err := s.st.CreateEnrollToken(sum, "device", ttl); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	s.log.Info("enrollment token issued", "remote", r.RemoteAddr, "ttl", ttl.String())
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      token,
		"expires_at": time.Now().Add(ttl).Unix(),
	})
}

func (s *Server) handleDeviceRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" || len(req.Name) > 64 {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	if err := s.st.RenameDevice(r.PathValue("id"), req.Name); err != nil {
		apiError(w, http.StatusNotFound, protocol.CodeAppNotFound, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.st.RevokeDevice(id); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if ds := s.sessions.Get(id); ds != nil {
		_ = ds.sess.Close() // control loop exits; device is refused afterwards
	}
	s.log.Info("device revoked", "device", id, "by", r.RemoteAddr)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeviceDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if ds := s.sessions.Get(id); ds != nil {
		_ = ds.sess.Close()
	}
	s.pub.OnDeviceOffline(id)
	if err := s.st.DeleteDevice(id); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	s.log.Info("device deleted", "device", id, "by", r.RemoteAddr)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- apps --------------------------------------------------------------------

// Validate the complete proposed app before allocating a port or saving it.
// Normalize only after validation so a second trailing dot is never hidden.
func validateAppInput(app *store.App, secret string) error {
	app.SubDomain = strings.ToLower(app.SubDomain)
	spec := appSpec(app)
	spec.Secret = secret
	if err := spec.Validate(); err != nil {
		return err
	}
	if len(app.Domains) > 0 {
		domains := make([]string, len(app.Domains))
		for i, domain := range app.Domains {
			domains[i] = config.NormalizeDomain(domain)
		}
		app.Domains = domains
	}
	return nil
}

func (s *Server) handleAppCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID   string   `json:"device_id"`
		Name       string   `json:"name"`
		Kind       string   `json:"kind"`
		LocalAddr  string   `json:"local_addr"`
		RemotePort int      `json:"remote_port"`
		SubDomain  string   `json:"subdomain"`
		Domains    []string `json:"domains"`
		Secret     string   `json:"secret"`
		MaxMbps    int      `json:"max_mbps"`
		Health     bool     `json:"health"`
		P2PEnabled bool     `json:"p2p_enabled"`
		HideOrigin bool     `json:"p2p_hide_origin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	device, err := s.st.GetDevice(req.DeviceID)
	if err != nil {
		apiError(w, http.StatusBadRequest, "device.not_found", "")
		return
	}
	if !device.Active() {
		apiError(w, http.StatusBadRequest, "device.revoked", "")
		return
	}
	kind := config.Kind(req.Kind)
	secretPlain := req.Secret
	if kind == config.KindSTCP && secretPlain == "" {
		secretPlain, err = GenerateSecret()
		if err != nil {
			apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
			return
		}
	}

	app := &store.App{
		ID: "app-" + util.RandomID(8), DeviceID: device.ID, Name: req.Name,
		Kind: kind, LocalAddr: req.LocalAddr, RemotePort: req.RemotePort,
		SubDomain: req.SubDomain, Domains: req.Domains, MaxMbps: req.MaxMbps,
		HealthEnabled: req.Health, HealthInterval: 30, Enabled: true,
	}
	if kind == config.KindHTTP {
		// Smart direct: hide-origin wins over acceleration to honor the
		// stronger privacy requirement.
		app.P2PEnabled = req.P2PEnabled && !req.HideOrigin
		app.P2PHideOrigin = req.HideOrigin
	}
	if err := validateAppInput(app, secretPlain); err != nil {
		apiError(w, http.StatusBadRequest, protocol.CodeConfigInvalid, err.Error())
		return
	}
	if kind == config.KindTCP || kind == config.KindUDP || kind == config.KindTLS {
		port, err := s.pub.AllocatePort(kind, req.RemotePort)
		if err != nil {
			apiError(w, http.StatusConflict, protocol.CodePortUnavailable, err.Error())
			return
		}
		app.RemotePort = port
	}
	if kind == config.KindSTCP {
		if app.SecretHash, err = s.HashSecret(secretPlain); err != nil {
			apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
			return
		}
	}
	if err := s.st.CreateApp(app); err != nil {
		s.pub.ReleasePort(app.RemotePort)
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if device := s.sessions.Get(device.ID); device != nil {
		// The app is already live: activate immediately, then push config.
		if err := s.pub.activateAppOnDevice(app); err != nil {
			s.log.Warn("activate new app failed", "app", app.ID, "err", err)
		}
	}
	if _, err := s.PushConfig(device.ID); err != nil {
		s.log.Warn("push config", "device", device.ID, "err", err)
	}
	resp := map[string]any{"app": s.appView(app)}
	if kind == config.KindSTCP {
		resp["secret"] = secretPlain // shown once, never stored in plaintext
	}
	s.log.Info("app created", "app", app.ID, "kind", kind, "device", device.ID)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAppUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	current, err := s.st.GetApp(id)
	if err != nil {
		apiError(w, http.StatusNotFound, protocol.CodeAppNotFound, "")
		return
	}
	var req struct {
		Name       *string  `json:"name"`
		LocalAddr  *string  `json:"local_addr"`
		RemotePort *int     `json:"remote_port"`
		SubDomain  *string  `json:"subdomain"`
		Domains    []string `json:"domains"`
		MaxMbps    *int     `json:"max_mbps"`
		Health     *bool    `json:"health"`
		P2PEnabled *bool    `json:"p2p_enabled"`
		HideOrigin *bool    `json:"p2p_hide_origin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	// The file store returns a pointer to its live row. Work on a copy so
	// a rejected partial edit cannot mutate the active configuration.
	app := *current
	if req.Name != nil {
		app.Name = *req.Name
	}
	if req.LocalAddr != nil {
		app.LocalAddr = *req.LocalAddr
	}
	if req.RemotePort != nil {
		switch app.Kind {
		case config.KindTCP, config.KindUDP, config.KindTLS:
			app.RemotePort = *req.RemotePort
		}
	}
	if req.SubDomain != nil {
		app.SubDomain = *req.SubDomain
	}
	if req.Domains != nil {
		app.Domains = req.Domains
	}
	if req.MaxMbps != nil {
		app.MaxMbps = *req.MaxMbps
	}
	if req.Health != nil {
		app.HealthEnabled = *req.Health
	}
	if app.Kind == config.KindHTTP {
		if req.P2PEnabled != nil {
			app.P2PEnabled = *req.P2PEnabled && !(req.HideOrigin != nil && *req.HideOrigin) && !app.P2PHideOrigin
		}
		if req.HideOrigin != nil {
			app.P2PHideOrigin = *req.HideOrigin
			if app.P2PHideOrigin {
				app.P2PEnabled = false
			}
		}
	}
	if err := validateAppInput(&app, ""); err != nil {
		apiError(w, http.StatusBadRequest, protocol.CodeConfigInvalid, err.Error())
		return
	}
	changePort := app.RemotePort != current.RemotePort
	if changePort {
		port, err := s.pub.AllocatePort(app.Kind, app.RemotePort)
		if err != nil {
			apiError(w, http.StatusConflict, protocol.CodePortUnavailable, err.Error())
			return
		}
		app.RemotePort = port
	}
	if err := s.st.UpdateApp(&app); err != nil {
		if changePort {
			s.pub.ReleasePort(app.RemotePort)
		}
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if changePort {
		s.pub.RemoveRoute(current)
	}
	s.refreshApp(&app)
	if _, err := s.PushConfig(app.DeviceID); err != nil {
		s.log.Warn("push config", "device", app.DeviceID, "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": s.appView(&app)})
}

func (s *Server) handleAppEnable(enabled bool) apiHandler {
	return func(w http.ResponseWriter, r *http.Request) {
		current, err := s.st.GetApp(r.PathValue("id"))
		if err != nil {
			apiError(w, http.StatusNotFound, protocol.CodeAppNotFound, "")
			return
		}
		app := *current
		if enabled {
			if err := validateAppInput(&app, ""); err != nil {
				apiError(w, http.StatusBadRequest, protocol.CodeConfigInvalid, err.Error())
				return
			}
		}
		app.Enabled = enabled
		if err := s.st.UpdateApp(&app); err != nil {
			apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
			return
		}
		s.refreshApp(&app)
		if _, err := s.PushConfig(app.DeviceID); err != nil {
			s.log.Warn("push config", "device", app.DeviceID, "err", err)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (s *Server) handleAppDelete(w http.ResponseWriter, r *http.Request) {
	app, err := s.st.GetApp(r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusNotFound, protocol.CodeAppNotFound, "")
		return
	}
	if err := s.st.DeleteApp(app.ID); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	s.pub.RemoveRoute(app)
	s.stat.DropApp(app.ID)
	if _, err := s.PushConfig(app.DeviceID); err != nil {
		s.log.Warn("push config", "device", app.DeviceID, "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// refreshApp re-activates or tears down the live route for one app.
func (s *Server) refreshApp(app *store.App) {
	if !app.Enabled {
		s.pub.RemoveRoute(app)
		return
	}
	if s.sessions.Online(app.DeviceID) {
		if err := s.pub.activateAppOnDevice(app); err != nil {
			s.log.Warn("refresh app route", "app", app.ID, "err", err)
		}
	}
}

// ---- visitors -----------------------------------------------------------------

func (s *Server) handleVisitorCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID       string `json:"device_id"`
		Name           string `json:"name"`
		TargetDeviceID string `json:"target_device_id"`
		TargetAppID    string `json:"target_app_id"`
		Secret         string `json:"secret"`
		BindAddr       string `json:"bind_addr"`
		LocalPort      int    `json:"local_port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	vdevice, err := s.st.GetDevice(req.DeviceID)
	if err != nil {
		apiError(w, http.StatusBadRequest, "device.not_found", "")
		return
	}
	app, err := s.st.GetApp(req.TargetAppID)
	if err != nil || app.Kind != config.KindSTCP {
		apiError(w, http.StatusBadRequest, protocol.CodeAppNotFound, "")
		return
	}
	if !vdevice.Active() || !app.Enabled || appSpec(app).Validate() != nil {
		apiError(w, 400, protocol.CodeAppDisabled, "")
		return
	}
	if app.DeviceID != req.TargetDeviceID {
		apiError(w, http.StatusBadRequest, protocol.CodeConfigInvalid, "target device mismatch")
		return
	}
	if len(req.Secret) < 16 || len(req.Secret) > 256 {
		apiError(w, 403, protocol.CodeSecretMismatch, "")
		return
	}
	hash, err := s.HashSecret(req.Secret)
	if err != nil {
		apiError(w, 500, protocol.CodeInternal, "")
		return
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(app.SecretHash)) != 1 {
		apiError(w, 403, protocol.CodeSecretMismatch, "")
		return
	}
	if req.BindAddr == "" {
		req.BindAddr = "127.0.0.1"
	}
	v := &store.Visitor{
		ID: "vis-" + util.RandomID(8), DeviceID: vdevice.ID, Name: req.Name,
		TargetDeviceID: app.DeviceID, TargetAppID: app.ID,
		SecretHash: app.SecretHash, BindAddr: req.BindAddr, LocalPort: req.LocalPort,
		Enabled: true,
	}
	if err := visitorSpec(v).Validate(); err != nil {
		apiError(w, 400, protocol.CodeConfigInvalid, err.Error())
		return
	}
	if err := s.st.CreateVisitor(v); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if _, err := s.PushConfig(vdevice.ID); err != nil {
		s.log.Warn("push config", "device", vdevice.ID, "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleVisitorUpdate(w http.ResponseWriter, r *http.Request) {
	v, err := s.st.GetVisitor(r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusNotFound, protocol.CodeAppNotFound, "")
		return
	}
	var req struct {
		Name      string `json:"name"`
		LocalPort *int   `json:"local_port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	copyVisitor := *v
	v = &copyVisitor
	if req.Name != "" {
		v.Name = req.Name
	}
	if req.LocalPort != nil {
		v.LocalPort = *req.LocalPort
	}
	if err := visitorSpec(v).Validate(); v.Enabled && err != nil {
		apiError(w, 400, protocol.CodeConfigInvalid, err.Error())
		return
	}
	if err := s.st.UpdateVisitor(v); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if _, err := s.PushConfig(v.DeviceID); err != nil {
		s.log.Warn("push config", "device", v.DeviceID, "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleVisitorEnable(enabled bool) apiHandler {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := s.st.GetVisitor(r.PathValue("id"))
		if err != nil {
			apiError(w, http.StatusNotFound, protocol.CodeAppNotFound, "")
			return
		}
		copyVisitor := *v
		v = &copyVisitor
		v.Enabled = enabled
		if err := visitorSpec(v).Validate(); v.Enabled && err != nil {
			apiError(w, 400, protocol.CodeConfigInvalid, err.Error())
			return
		}
		if err := s.st.UpdateVisitor(v); err != nil {
			apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
			return
		}
		if _, err := s.PushConfig(v.DeviceID); err != nil {
			s.log.Warn("push config", "device", v.DeviceID, "err", err)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (s *Server) handleVisitorDelete(w http.ResponseWriter, r *http.Request) {
	v, err := s.st.GetVisitor(r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusNotFound, protocol.CodeAppNotFound, "")
		return
	}
	if err := s.st.DeleteVisitor(v.ID); err != nil {
		apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
		return
	}
	if _, err := s.PushConfig(v.DeviceID); err != nil {
		s.log.Warn("push config", "device", v.DeviceID, "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- settings & backup -----------------------------------------------------------

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicHost     string `json:"public_host"`
		SubdomainHost  string `json:"subdomain_host"`
		VhostHTTPBind  string `json:"vhost_http_bind"`
		VhostHTTPSBind string `json:"vhost_https_bind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "request.invalid", "")
		return
	}
	changed := false
	if req.PublicHost != "" {
		if err := s.st.SetSetting("public_host", req.PublicHost); err != nil {
			apiError(w, http.StatusInternalServerError, protocol.CodeInternal, "")
			return
		}
		changed = true
	}
	if req.SubdomainHost != s.cfg.Server.SubdomainHost || req.VhostHTTPBind != s.cfg.Server.VhostHTTPBind || req.VhostHTTPSBind != s.cfg.Server.VhostHTTPSBind {
		s.cfg.Server.SubdomainHost = strings.ToLower(req.SubdomainHost)
		s.cfg.Server.VhostHTTPBind = req.VhostHTTPBind
		s.cfg.Server.VhostHTTPSBind = req.VhostHTTPSBind
		changed = true
	}
	if !changed {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	// Persist runtime config back to the config file so restarts keep it.
	if s.cfgPath != "" {
		if err := s.cfg.SaveConfig(s.cfgPath); err != nil {
			s.log.Warn("persist config", "err", err)
		}
	}
	// Restart vhost servers with new binds.
	s.pub.RestartVhost()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	// Redacted export: no admin credentials, no secret material. Suitable
	// for migrating network definitions to a new server.
	type backupApp struct {
		ID            string      `json:"id"`
		DeviceID      string      `json:"device_id"`
		Name          string      `json:"name"`
		Kind          config.Kind `json:"kind"`
		LocalAddr     string      `json:"local_addr"`
		RemotePort    int         `json:"remote_port"`
		SubDomain     string      `json:"subdomain"`
		Domains       []string    `json:"domains"`
		MaxMbps       int         `json:"max_mbps"`
		HealthEnabled bool        `json:"health_enabled"`
	}
	apps, _ := s.st.ListAllApps()
	ab := make([]backupApp, 0, len(apps))
	for _, a := range apps {
		ab = append(ab, backupApp{a.ID, a.DeviceID, a.Name, a.Kind, a.LocalAddr,
			a.RemotePort, a.SubDomain, a.Domains, a.MaxMbps, a.HealthEnabled})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"format": "frphk-backup/1", "exported_at": time.Now().Unix(),
		"note": "device identities and access secrets are not included; devices must re-enroll after a restore",
		"apps": ab,
	})
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// slog alias keeps api handlers short when logging request context.
