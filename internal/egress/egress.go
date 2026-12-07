// Package egress enforces which network addresses workflow-controlled
// outbound connections may reach.
//
// Workflow authors choose the URLs of HTTP steps, MCP servers and callbacks.
// Without a policy they could make the server call its own loopback
// services, internal hosts, or cloud metadata endpoints (server-side request
// forgery). The policy is checked in the dialer against the resolved IP of
// every connection, so DNS names that resolve to blocked addresses (including
// DNS rebinding) and redirects to them are also refused.
package egress

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/prasenjit-net/orchestra/internal/config"
)

// ErrBlocked is returned (wrapped) for connections the policy refuses.
var ErrBlocked = errors.New("blocked by workflow egress policy")

type namedPrefix struct {
	prefix netip.Prefix
	reason string
}

// Reasons reported when an address is blocked.
const (
	reasonUnspecified   = "unspecified"
	reasonLoopback      = "loopback"
	reasonLinkLocal     = "link-local"
	reasonMetadata      = "cloud metadata"
	reasonMulticast     = "multicast"
	reasonReserved      = "reserved"
	reasonPrivate       = "private network"
	reasonSharedAddress = "shared address space"
)

// The address literals below are ranges this package refuses to connect to,
// not connection targets, hence the NOSONAR markers on Sonar's hard-coded IP
// rule.

// alwaysBlocked ranges are refused unless explicitly allowed.
var alwaysBlocked = []namedPrefix{
	{netip.MustParsePrefix("0.0.0.0/8"), reasonUnspecified},                             // NOSONAR -- blocked range
	{netip.MustParsePrefix("127.0.0.0/8"), reasonLoopback},                              // NOSONAR -- blocked range
	{netip.MustParsePrefix("169.254.0.0/16"), reasonLinkLocal + " / " + reasonMetadata}, // NOSONAR -- blocked range
	{netip.MustParsePrefix("100.100.100.200/32"), reasonMetadata},                       // NOSONAR -- blocked range
	{netip.MustParsePrefix("224.0.0.0/4"), reasonMulticast},                             // NOSONAR -- blocked range
	{netip.MustParsePrefix("240.0.0.0/4"), reasonReserved},                              // NOSONAR -- blocked range
	{netip.MustParsePrefix("::/128"), reasonUnspecified},                                // NOSONAR -- blocked range
	{netip.MustParsePrefix("::1/128"), reasonLoopback},                                  // NOSONAR -- blocked range
	{netip.MustParsePrefix("fe80::/10"), reasonLinkLocal},                               // NOSONAR -- blocked range
	{netip.MustParsePrefix("fd00:ec2::254/128"), reasonMetadata},                        // NOSONAR -- blocked range
	{netip.MustParsePrefix("ff00::/8"), reasonMulticast},                                // NOSONAR -- blocked range
}

// privateRanges are refused when BlockPrivateNetworks is set.
var privateRanges = []namedPrefix{
	{netip.MustParsePrefix("10.0.0.0/8"), reasonPrivate},          // NOSONAR -- blocked range
	{netip.MustParsePrefix("172.16.0.0/12"), reasonPrivate},       // NOSONAR -- blocked range
	{netip.MustParsePrefix("192.168.0.0/16"), reasonPrivate},      // NOSONAR -- blocked range
	{netip.MustParsePrefix("100.64.0.0/10"), reasonSharedAddress}, // NOSONAR -- blocked range
	{netip.MustParsePrefix("fc00::/7"), reasonPrivate},            // NOSONAR -- blocked range
}

// Policy decides whether an address may be connected to.
type Policy struct {
	allow []netip.Prefix
	deny  []namedPrefix
}

// New builds a policy from configuration. Allowed ranges take precedence over
// every denied range.
func New(cfg config.EgressConfig) (*Policy, error) {
	policy := &Policy{deny: append([]namedPrefix(nil), alwaysBlocked...)}
	if cfg.BlockPrivateNetworks {
		policy.deny = append(policy.deny, privateRanges...)
	}
	for _, raw := range cfg.DenyCIDRs {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("invalid workflow.egress.denyCIDRs entry %q: %w", raw, err)
		}
		policy.deny = append(policy.deny, namedPrefix{prefix.Masked(), "denied by workflow.egress.denyCIDRs"})
	}
	for _, raw := range cfg.AllowCIDRs {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("invalid workflow.egress.allowCIDRs entry %q: %w", raw, err)
		}
		policy.allow = append(policy.allow, prefix.Masked())
	}
	return policy, nil
}

// Check returns nil if the policy allows connecting to addr, or an error
// wrapping ErrBlocked that names the address and why it is blocked.
func (p *Policy) Check(addr netip.Addr) error {
	addr = addr.Unmap()
	for _, prefix := range p.allow {
		if prefix.Contains(addr) {
			return nil
		}
	}
	for _, denied := range p.deny {
		if denied.prefix.Contains(addr) {
			return fmt.Errorf("%w: %s is %s (add it to workflow.egress.allowCIDRs to permit)", ErrBlocked, addr, denied.reason)
		}
	}
	return nil
}

// control runs after DNS resolution, for every connection attempt.
func (p *Policy) control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: unparseable address %q", ErrBlocked, address)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: unparseable address %q", ErrBlocked, address)
	}
	return p.Check(addr)
}

// Transport returns an HTTP transport, based on http.DefaultTransport, whose
// connections are checked against the policy. Proxy settings from the
// environment still apply; with a proxy, the policy checks the proxy's
// address, and the proxy is responsible for filtering the final destination.
func (p *Policy) Transport() *http.Transport {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: p.control}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = dialer.DialContext
	return transport
}
