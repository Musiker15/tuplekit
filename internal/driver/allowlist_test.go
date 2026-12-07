// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
)

type fakeResolver map[string][]netip.Addr

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	return f[host], nil
}

func TestAllowListCheck(t *testing.T) {
	a, err := NewAllowList([]string{"db.internal", "*.example.com", "10.0.0.0/8", "192.168.1.5"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"db.internal", "DB.Internal.", "a.example.com", "10.1.2.3", "192.168.1.5", "some.name"} {
		if err := a.Check(h); err != nil {
			t.Errorf("%s should pass the early check: %v", h, err)
		}
	}
	for _, h := range []string{"192.168.1.6", "127.0.0.1", "::1"} {
		if err := a.Check(h); err == nil {
			t.Errorf("%s must be rejected", h)
		}
	}
	strict, _ := NewAllowList([]string{"db.internal", "*.example.com"})
	for _, h := range []string{"other.host", "example.com.evil", "example.com"} {
		if err := strict.Check(h); !errors.Is(err, ErrHostNotAllowed) {
			t.Errorf("%s must be rejected when no IP ranges are listed", h)
		}
	}
	if _, err := NewAllowList([]string{"10.0.0.0/99"}); err == nil {
		t.Error("invalid CIDR must fail")
	}
}

func TestDialerChecksResolvedAddresses(t *testing.T) {
	// A listener on loopback stands in for a database server.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())

	res := fakeResolver{
		"good.test":   {netip.MustParseAddr("127.0.0.1")},
		"rebind.test": {netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("169.254.169.254")},
	}
	a, _ := NewAllowList([]string{"127.0.0.0/8"})
	dial := a.Dialer(res)
	ctx := context.Background()

	c, err := dial(ctx, "tcp", net.JoinHostPort("good.test", port))
	if err != nil {
		t.Fatalf("allowed name: %v", err)
	}
	_ = c.Close()
	if _, err := dial(ctx, "tcp", net.JoinHostPort("rebind.test", port)); !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("a name with one forbidden address must fail, got %v", err)
	}
	if _, err := dial(ctx, "tcp", "169.254.169.254:80"); !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("metadata address must fail, got %v", err)
	}
	if _, err := dial(ctx, "tcp", net.JoinHostPort("unknown.test", port)); !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("unresolvable name must fail, got %v", err)
	}
}

func TestResolveForExternalPrograms(t *testing.T) {
	res := fakeResolver{
		"good.test":   {netip.MustParseAddr("10.1.2.3")},
		"rebind.test": {netip.MustParseAddr("10.1.2.3"), netip.MustParseAddr("169.254.169.254")},
	}
	a, _ := NewAllowList([]string{"db.internal", "10.0.0.0/8"})
	ctx := context.Background()
	for host, want := range map[string]string{"db.internal": "db.internal", "10.9.9.9": "10.9.9.9", "good.test": "10.1.2.3"} {
		if got, err := a.Resolve(ctx, res, host); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", host, got, err, want)
		}
	}
	for _, host := range []string{"rebind.test", "127.0.0.1", "unknown.test"} {
		if _, err := a.Resolve(ctx, res, host); !errors.Is(err, ErrHostNotAllowed) {
			t.Errorf("%s: %v, want not allowed", host, err)
		}
	}
}
