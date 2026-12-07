package dispatch

import "strings"

// EgressRule describes one permitted outbound destination in the Worker NetworkPolicy (Task 79).
type EgressRule struct {
	Name string
	Host string
	Port int
}

// EgressPolicy models the default-deny Worker egress allowlist (FR-19, Gate 5).
type EgressPolicy struct {
	Allowed []EgressRule
}

// DefaultWorkerEgressPolicy returns the signed FR-19 allowlist: DNS, repo host,
// object storage, control plane, and model proxy (omo-model-proxy.omo-system.svc:8443).
func DefaultWorkerEgressPolicy(repoHost, objectStoreHost, controlPlaneHost string) EgressPolicy {
	return EgressPolicy{
		Allowed: []EgressRule{
			{Name: "dns", Host: "kube-dns.kube-system.svc", Port: 53},
			{Name: "repo", Host: repoHost, Port: 443},
			{Name: "object-storage", Host: objectStoreHost, Port: 443},
			{Name: "control-plane", Host: controlPlaneHost, Port: 8443},
			{Name: "model-proxy", Host: "omo-model-proxy.omo-system.svc", Port: 8443},
		},
	}
}

// Allows reports whether (host, port) is explicitly permitted by the egress allowlist.
// Any unlisted target is denied by default.
func (p EgressPolicy) Allows(host string, port int) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	for _, r := range p.Allowed {
		if strings.ToLower(strings.TrimSpace(r.Host)) == h && r.Port == port {
			return true
		}
	}
	return false
}
