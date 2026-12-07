package egress

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"

	"github.com/prasenjit-net/orchestra/internal/config"
)

func mustPolicy(t *testing.T, cfg config.EgressConfig) *Policy {
	t.Helper()
	policy, err := New(cfg)
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	return policy
}

func TestDefaultPolicyBlocksLocalAndMetadataAddresses(t *testing.T) {
	policy := mustPolicy(t, config.EgressConfig{})
	for _, blocked := range []string{
		"127.0.0.1", "127.8.9.10", "::1", "169.254.169.254", "0.0.0.0", "fe80::1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254", "224.0.0.1", "fd00:ec2::254",
	} {
		if err := policy.Check(netip.MustParseAddr(blocked)); !errors.Is(err, ErrBlocked) {
			t.Errorf("expected %s to be blocked, got %v", blocked, err)
		}
	}
	for _, allowed := range []string{"93.184.216.34", "10.1.2.3", "192.168.1.10", "172.20.0.5", "2606:4700::1"} {
		if err := policy.Check(netip.MustParseAddr(allowed)); err != nil {
			t.Errorf("expected %s to be allowed by default, got %v", allowed, err)
		}
	}
}

func TestBlockPrivateNetworks(t *testing.T) {
	policy := mustPolicy(t, config.EgressConfig{BlockPrivateNetworks: true})
	for _, blocked := range []string{"10.1.2.3", "192.168.1.10", "172.20.0.5", "100.64.0.1", "fd12::1"} {
		if err := policy.Check(netip.MustParseAddr(blocked)); !errors.Is(err, ErrBlocked) {
			t.Errorf("expected %s to be blocked, got %v", blocked, err)
		}
	}
	if err := policy.Check(netip.MustParseAddr("93.184.216.34")); err != nil {
		t.Errorf("expected a public address to be allowed, got %v", err)
	}
}

func TestAllowAndDenyLists(t *testing.T) {
	policy := mustPolicy(t, config.EgressConfig{
		AllowCIDRs: []string{"127.0.0.1/32", "10.9.0.0/16"},
		DenyCIDRs:  []string{"10.0.0.0/8", "203.0.113.0/24"},
	})
	cases := map[string]bool{
		"127.0.0.1":   true,  // allowed exception to loopback
		"127.0.0.2":   false, // rest of loopback still blocked
		"10.9.1.1":    true,  // allow wins over a broader deny
		"10.1.1.1":    false, // denied range
		"203.0.113.7": false, // denied range
		"8.8.8.8":     true,
	}
	for address, wantAllowed := range cases {
		err := policy.Check(netip.MustParseAddr(address))
		if wantAllowed && err != nil {
			t.Errorf("expected %s to be allowed, got %v", address, err)
		}
		if !wantAllowed && !errors.Is(err, ErrBlocked) {
			t.Errorf("expected %s to be blocked, got %v", address, err)
		}
	}
}

func TestNewRejectsInvalidCIDRs(t *testing.T) {
	if _, err := New(config.EgressConfig{AllowCIDRs: []string{"not-a-cidr"}}); err == nil {
		t.Fatal("expected an invalid allow entry to be rejected")
	}
	if _, err := New(config.EgressConfig{DenyCIDRs: []string{"10.0.0.0/99"}}); err == nil {
		t.Fatal("expected an invalid deny entry to be rejected")
	}
}

// The transport enforces the policy at connect time, including for host
// names, so "localhost" cannot be used to reach loopback.
func TestTransportRefusesBlockedConnections(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)

	blocked := &http.Client{Transport: mustPolicy(t, config.EgressConfig{}).Transport()}
	for _, address := range []string{target.URL, "http://localhost:" + portOf(t, target.URL) + "/"} {
		if _, err := blocked.Get(address); !errors.Is(err, ErrBlocked) {
			t.Fatalf("expected %s to be refused by the egress policy, got %v", address, err)
		}
	}

	allowed := &http.Client{Transport: mustPolicy(t, config.EgressConfig{AllowCIDRs: []string{"127.0.0.1/32"}}).Transport()}
	response, err := allowed.Get(target.URL)
	if err != nil {
		t.Fatalf("expected an allowed address to connect, got %v", err)
	}
	_ = response.Body.Close()
}

// Redirects go through the same transport, so an allowed URL cannot redirect
// the request onto a blocked address.
func TestTransportRefusesRedirectToBlockedAddress(t *testing.T) {
	// 127.0.0.1 is allowed so the redirector can be reached; the redirect then
	// points at the IPv6 loopback, which stays blocked.
	redirector := httptest.NewServer(http.RedirectHandler("http://[::1]:9/", http.StatusFound))
	t.Cleanup(redirector.Close)

	client := &http.Client{Transport: mustPolicy(t, config.EgressConfig{AllowCIDRs: []string{"127.0.0.1/32"}}).Transport()}
	if _, err := client.Get(redirector.URL); !errors.Is(err, ErrBlocked) {
		t.Fatalf("expected the redirect to a blocked address to be refused, got %v", err)
	}
}

func portOf(t *testing.T, rawURL string) string {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse %s: %v", rawURL, err)
	}
	_, port, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split %s: %v", parsed.Host, err)
	}
	return port
}
