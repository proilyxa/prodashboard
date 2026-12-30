package auth

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

func (h *Handler) TrustProxies(list []string) error {
	for _, v := range list {
		p, err := netip.ParsePrefix(v)
		if err != nil {
			ip, ipErr := netip.ParseAddr(v)
			if ipErr != nil {
				return fmt.Errorf("trusted proxy %q: expected an IP address or a network such as 172.16.0.0/12", v)
			}
			ip = ip.Unmap()
			p = netip.PrefixFrom(ip, ip.BitLen())
		}
		h.proxies = append(h.proxies, p)
	}
	return nil
}

func (h *Handler) trusted(ip netip.Addr) bool {
	if ip.IsLoopback() {
		return true
	}
	for _, p := range h.proxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func (h *Handler) clientIP(r *http.Request) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	ip := peer.Addr().Unmap()
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && h.trusted(ip); i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		ip = hop.Unmap()
	}
	return ip.String()
}
