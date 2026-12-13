package mesh

import (
	"net"

	"github.com/gswxy/frp.hk/internal/config"
)

// aclSet compiles MeshACLRules into a matcher. Policy follows overlay-VPN
// conventions: everything is allowed unless a rule denies it. Explicit
// deny rules win over allow rules; rules without a CIDR or protocol
// match everything in their other dimensions.
type aclSet struct {
	rules []compiledRule
}

type compiledRule struct {
	source string // device id or ""
	cidr   *net.IPNet
	proto  string
	port   int
	deny   bool
}

func compileACLs(rules []config.MeshACLRule) *aclSet {
	s := &aclSet{}
	for _, r := range rules {
		cr := compiledRule{
			source: r.SourcePeer,
			proto:  r.Proto,
			port:   r.Port,
			deny:   r.Action == "deny",
		}
		if r.DestCIDR != "" {
			if _, n, err := net.ParseCIDR(r.DestCIDR); err == nil {
				cr.cidr = n
			}
		}
		s.rules = append(s.rules, cr)
	}
	return s
}

// allow evaluates inbound packets from a peer.
func (s *aclSet) allow(fromPeer string, packet []byte) bool {
	return s.verdict(fromPeer, packet)
}

// allowSelf evaluates outbound packets from this device; the mesh spec's
// network id is irrelevant to matching, only rules with a matching source
// (this device or empty) apply.
func (s *aclSet) allowSelf(selfID string, packet []byte) bool {
	return s.verdict(selfID, packet)
}

func (s *aclSet) verdict(source string, packet []byte) bool {
	proto, port := TransportProto(packet)
	dst := destinationIP(packet)
	verdict := true // default allow
	matched := false
	for _, r := range s.rules {
		if r.source != "" && r.source != "*" && r.source != source {
			continue
		}
		if r.cidr != nil && (dst == nil || !r.cidr.Contains(dst)) {
			continue
		}
		if r.proto != "" && r.proto != proto {
			continue
		}
		if r.port != 0 && r.port != port {
			continue
		}
		matched = true
		verdict = !r.deny
	}
	if !matched {
		return true
	}
	return verdict
}
