package api

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

// TrustedProxy accepts X-Real-IP only from immediate peers in trustedCIDRs.
// Each trusted proxy must overwrite the header with its client's source IP.
func TrustedProxy(next http.Handler, trustedCIDRs string) (http.Handler, error) {
	if strings.TrimSpace(trustedCIDRs) == "" {
		return next, nil
	}

	var trusted []netip.Prefix
	for item := range strings.SplitSeq(trustedCIDRs, ",") {
		network, err := netip.ParsePrefix(strings.TrimSpace(item))
		if err != nil || network.Bits() == 0 || network != network.Masked() || network.Addr().Is4In6() {
			return nil, fmt.Errorf("invalid trusted proxy network %q", item)
		}
		trusted = append(trusted, network)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ip := proxyClient(r, trusted); ip.IsValid() {
			// Preserve the peer address for outer middleware. The proxy supplies no port.
			r = r.WithContext(r.Context())
			r.RemoteAddr = netip.AddrPortFrom(ip, 0).String()
		}
		next.ServeHTTP(w, r)
	}), nil
}

func proxyClient(r *http.Request, trusted []netip.Prefix) netip.Addr {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || peer.Addr().Zone() != "" {
		return netip.Addr{}
	}
	for _, network := range trusted {
		if !network.Contains(peer.Addr().Unmap()) {
			continue
		}
		values := r.Header.Values("X-Real-IP")
		if len(values) != 1 {
			return netip.Addr{}
		}
		ip, err := netip.ParseAddr(values[0])
		if err != nil || ip.Zone() != "" {
			return netip.Addr{}
		}
		return ip.Unmap()
	}
	return netip.Addr{}
}
