package clientaddr

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

const ForwardedFor = "X-Forwarded-For"

type Resolver struct {
	trusted []netip.Prefix
}

func ParsePrefixes(entries []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(entries))
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !strings.Contains(e, "/") {
			a, err := netip.ParseAddr(e)
			if err != nil {
				return nil, fmt.Errorf("%q is neither an address nor a CIDR range", e)
			}
			out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(e)
		if err != nil {
			return nil, fmt.Errorf("%q is not a CIDR range", e)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func NewResolver(trusted []netip.Prefix) Resolver {
	return Resolver{trusted: trusted}
}

func (r Resolver) isTrusted(a netip.Addr) bool {
	for _, p := range r.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func peerAddr(remote string) (netip.Addr, bool) {
	host := remote
	if h, _, err := net.SplitHostPort(remote); err == nil {
		host = h
	}
	a, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap().WithZone(""), true
}

func forwardedHops(h http.Header) []string {
	var hops []string
	for _, v := range h.Values(ForwardedFor) {
		for _, part := range strings.Split(v, ",") {
			hops = append(hops, strings.TrimSpace(part))
		}
	}
	return hops
}

func (r Resolver) Resolve(req *http.Request) string {
	peer, ok := peerAddr(req.RemoteAddr)
	if !ok {
		return req.RemoteAddr
	}
	if len(r.trusted) == 0 || !r.isTrusted(peer) {
		return peer.String()
	}
	client := peer
	hops := forwardedHops(req.Header)
	for i := len(hops) - 1; i >= 0; i-- {
		hop, ok := peerAddr(hops[i])
		if !ok {
			break
		}
		client = hop
		if !r.isTrusted(hop) {
			break
		}
	}
	return client.String()
}

type addrKey struct{}

func With(ctx context.Context, addr string) context.Context {
	return context.WithValue(ctx, addrKey{}, addr)
}

func From(req *http.Request) string {
	if addr, ok := req.Context().Value(addrKey{}).(string); ok && addr != "" {
		return addr
	}
	if a, ok := peerAddr(req.RemoteAddr); ok {
		return a.String()
	}
	return req.RemoteAddr
}
