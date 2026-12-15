package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/gswxy/frp.hk/internal/util"
)

var errNotExist = fs.ErrNotExist

func readFile(path string) ([]byte, error) {
	return osReadFile(path)
}

// applyDocument switches the device to a new configuration atomically.
//
// Ordering guarantees:
//   - An invalid document is rejected; the previous configuration keeps
//     running and the failure is reported to the server.
//   - Valid documents are applied by diff: stopped apps are torn down
//     before new ones start, so conflicting local ports are released.
//   - The last-good state is persisted only after a successful apply.
func (c *Client) applyDocument(ctx context.Context, version int64, payload []byte) error {
	doc, err := config.UnmarshalDocument(payload)
	if err != nil {
		c.ackConfig(version, false, []protocol.AppError{{ID: "", Code: protocol.CodeConfigInvalid, Message: err.Error()}})
		return fmt.Errorf("invalid config: %w", err)
	}
	if err := doc.Validate(); err != nil {
		c.ackConfig(version, false, []protocol.AppError{{ID: "", Code: protocol.CodeConfigInvalid, Message: err.Error()}})
		return fmt.Errorf("invalid config: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if c.packet != nil {
		// A VPN grant never authorizes publishing phone services or
		// opening local visitor listeners. Report skipped entries in the ACK.
		deny := func(id string) {
			doc.AppErrors = append(doc.AppErrors, protocol.AppError{
				ID: id, Code: protocol.CodeConfigInvalid, Message: "device is mesh-only",
			})
		}
		for _, app := range doc.Apps {
			deny(app.ID)
		}
		for _, visitor := range doc.Visitors {
			deny(visitor.ID)
		}
		doc.Apps, doc.Visitors = nil, nil
	}

	// Build lookup for the new set.
	newApps := map[string]config.AppSpec{}
	for _, a := range doc.Apps {
		newApps[a.ID] = a
	}
	newVisitors := map[string]config.VisitorSpec{}
	for _, v := range doc.Visitors {
		newVisitors[v.ID] = v
	}

	applyErrs := doc.AppErrors
	for _, e := range applyErrs {
		c.log.Warn("server skipped invalid app", "app", e.ID, "code", e.Code, "detail", e.Message)
	}

	// Stop apps that disappeared or changed.
	for id, rt := range c.active {
		spec, ok := newApps[id]
		if !ok || specChanged(rt.spec, spec) {
			rt.stop()
			delete(c.active, id)
			delete(c.healthState, id)
		}
	}
	// Stop visitors that disappeared or changed.
	for id, rt := range c.visitors {
		spec, ok := newVisitors[id]
		if !ok || visitorChanged(rt.spec, spec) {
			rt.stop()
			delete(c.visitors, id)
		}
	}

	// Start new apps.
	for id, spec := range newApps {
		if _, running := c.active[id]; running {
			continue
		}
		c.active[id] = c.startApp(ctx, spec)
	}
	// Start new visitors; bind failures are reported per-visitor.
	for id, spec := range newVisitors {
		if _, running := c.visitors[id]; running {
			continue
		}
		rt, err := c.startVisitor(ctx, spec)
		if err != nil {
			c.log.Error("visitor bind failed", "visitor", id, "err", err)
			applyErrs = append(applyErrs, protocol.AppError{
				ID: id, Code: "visitor.bind_failed", Message: err.Error(),
			})
			continue
		}
		c.visitors[id] = rt
	}

	// Mesh section: applied outside the app/visitor maps; a failure is
	// reported like any other app error while the rest keeps running.
	if err := c.mesh.Apply(doc.Mesh); err != nil {
		// The ack carries the error to the console, but the operator
		// watching the device ALSO needs it locally — a mesh that fails
		// to come up must never be silent.
		c.log.Error("mesh network failed to apply", "err", err)
		applyErrs = append(applyErrs, protocol.AppError{
			ID: "mesh", Code: protocol.CodeConfigInvalid, Message: err.Error(),
		})
	}

	// Persist last-good only after the document applied.
	c.st.ConfigVersion = version
	c.st.Config = json.RawMessage(payload)
	if err := c.saveState(); err != nil {
		c.log.Warn("persist state failed", "err", err)
	}

	c.ackConfig(version, true, applyErrs)
	c.reportStatusLocked()
	return nil
}

func specChanged(a, b config.AppSpec) bool {
	return a.Kind != b.Kind || a.Local != b.Local || a.RemotePort != b.RemotePort ||
		a.SubDomain != b.SubDomain || a.MaxMbps != b.MaxMbps ||
		a.P2PEnabled != b.P2PEnabled ||
		a.Health.Enabled != b.Health.Enabled || joinDomains(a.Domains) != joinDomains(b.Domains)
}

func visitorChanged(a, b config.VisitorSpec) bool {
	return a.TargetDeviceID != b.TargetDeviceID || a.TargetAppID != b.TargetAppID ||
		a.BindAddr != b.BindAddr || a.LocalPort != b.LocalPort
}

func joinDomains(ds []string) string {
	out := ""
	for _, d := range ds {
		out += d + ","
	}
	return out
}

func (c *Client) ackConfig(version int64, ok bool, errs []protocol.AppError) {
	lp := c.link.Load()
	if lp == nil {
		return
	}
	ack := protocol.ConfigAck{Version: version, OK: ok, Errors: errs}
	if err := (*lp).Send(protocol.TypeConfigAck, &ack); err != nil {
		c.log.Debug("send config ack", "err", err)
	}
}

// reportStatusLocked sends the full per-app status. Called after applies
// and on health changes; requires c.mu held.
func (c *Client) reportStatusLocked() {
	lp := c.link.Load()
	if lp == nil {
		return
	}
	rep := protocol.StatusReport{}
	for id, rt := range c.active {
		st := protocol.AppStatus{ID: id, State: protocol.StateRunning, LocalOK: c.healthState[id]}
		if last, ok := rt.lastErr.Load().(string); ok && last != "" {
			st.State = protocol.StateError
			st.Message = last
		}
		rep.Apps = append(rep.Apps, st)
	}
	for id := range c.visitors {
		rep.Apps = append(rep.Apps, protocol.AppStatus{ID: id, State: protocol.StateRunning, LocalOK: true})
	}
	if err := (*lp).Send(protocol.TypeStatusReport, &rep); err != nil {
		c.log.Debug("send status report", "err", err)
	}
}

// teardownAll stops every forwarder when the control session dies. The
// last-good configuration stays on disk and is re-applied on reconnect.
func (c *Client) teardownAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.packet != nil {
		// Drop queued packets and routes on every disconnect, including revocation.
		_ = c.mesh.Apply(nil)
	}
	for id, rt := range c.active {
		rt.stop()
		delete(c.active, id)
	}
	for id, rt := range c.visitors {
		rt.stop()
		delete(c.visitors, id)
	}
	c.pending = make(map[string]chan streamPair)
	for id, p := range c.visitorParts {
		delete(c.visitorParts, id)
		p.close()
	}
	for id, p := range c.visitorParked {
		delete(c.visitorParked, id)
		p.close()
	}
	for id, j := range c.relayParts {
		delete(c.relayParts, id)
		j.close()
	}
}

// expectFrame reads frames until one of the wanted type arrives.
func expectFrame(sess transport.Link, want protocol.MsgType) (*protocol.Frame, error) {
	deadline := time.Now().Add(15 * time.Second)
	for {
		f, err := sess.Recv()
		if err != nil {
			return nil, err
		}
		if f.Type == want {
			return f, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New("timeout waiting for frame")
		}
	}
}

func newConnID() string { return "x-" + util.RandomID(8) }
