// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// ErrHostNotAllowed is returned when a host is not on the allow list.
var ErrHostNotAllowed = errors.New("host is not on the allow list")

// AllowList limits the database servers Tuplekit may contact. Entries are
// host names, "*.example.com" wildcards, IP addresses and CIDR ranges.
type AllowList struct {
	names    map[string]bool
	suffixes []string
	prefixes []netip.Prefix
}

// NewAllowList parses the configured entries.
func NewAllowList(entries []string) (*AllowList, error) {
	a := &AllowList{names: map[string]bool{}}
	for _, e := range entries {
		e = strings.ToLower(strings.TrimSpace(e))
		switch {
		case e == "":
		case strings.HasPrefix(e, "*."):
			a.suffixes = append(a.suffixes, e[1:])
		case strings.Contains(e, "/"):
			p, err := netip.ParsePrefix(e)
			if err != nil {
				return nil, fmt.Errorf("allowed_hosts: %w", err)
			}
			a.prefixes = append(a.prefixes, p.Masked())
		default:
			if ip, err := netip.ParseAddr(e); err == nil {
				a.prefixes = append(a.prefixes, netip.PrefixFrom(ip, ip.BitLen()))
			} else {
				a.names[strings.TrimSuffix(e, ".")] = true
			}
		}
	}
	return a, nil
}

func (a *AllowList) nameAllowed(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if a.names[host] {
		return true
	}
	for _, s := range a.suffixes {
		if strings.HasSuffix(host, s) && len(host) > len(s) {
			return true
		}
	}
	return false
}

func (a *AllowList) ipAllowed(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range a.prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Check reports whether host may be contacted at all, without resolving it.
// It is used to reject a connection early in forms.
func (a *AllowList) Check(host string) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		if a.ipAllowed(ip) {
			return nil
		}
		return ErrHostNotAllowed
	}
	if a.nameAllowed(host) || len(a.prefixes) > 0 {
		return nil // a name might resolve into an allowed range; Dial decides
	}
	return ErrHostNotAllowed
}

// Resolve checks host like Dialer does and returns the address an external
// program should connect to: the host itself when it is an allowed address
// or a listed name, otherwise the first resolved address after every
// resolved address was checked, so the program cannot be sent elsewhere by
// DNS. It returns ErrHostNotAllowed for hosts outside the list.
func (a *AllowList) Resolve(ctx context.Context, r Resolver, host string) (string, error) {
	if r == nil {
		r = net.DefaultResolver
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !a.ipAllowed(ip) {
			return "", fmt.Errorf("%w: %s", ErrHostNotAllowed, host)
		}
		return host, nil
	}
	if a.nameAllowed(host) {
		return host, nil
	}
	ips, err := r.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return "", err
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("%w: %s", ErrHostNotAllowed, host)
	}
	for _, ip := range ips {
		if !a.ipAllowed(ip) {
			return "", fmt.Errorf("%w: %s resolves to %s", ErrHostNotAllowed, host, ip)
		}
	}
	return ips[0].Unmap().String(), nil
}

// Resolver looks up host names; net.DefaultResolver in production.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Dialer returns a DialFunc that only connects to allowed hosts. For names
// that are not listed themselves, every resolved address must be allowed and
// the checked address is dialled directly, so DNS cannot switch it afterwards.
func (a *AllowList) Dialer(r Resolver) DialFunc {
	if r == nil {
		r = net.DefaultResolver
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		var d net.Dialer
		if ip, err := netip.ParseAddr(host); err == nil {
			if !a.ipAllowed(ip) {
				return nil, fmt.Errorf("%w: %s", ErrHostNotAllowed, host)
			}
			return d.DialContext(ctx, network, addr)
		}
		if a.nameAllowed(host) {
			return d.DialContext(ctx, network, addr)
		}
		ips, err := r.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("%w: %s", ErrHostNotAllowed, host)
		}
		for _, ip := range ips {
			if !a.ipAllowed(ip) {
				return nil, fmt.Errorf("%w: %s resolves to %s", ErrHostNotAllowed, host, ip)
			}
		}
		return d.DialContext(ctx, network, net.JoinHostPort(ips[0].Unmap().String(), port))
	}
}
