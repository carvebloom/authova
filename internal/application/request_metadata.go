package application

import (
	"context"
	"net/netip"
	"strings"
)

type deviceKey struct{}

// Only retain a coarse, self-reported device class. Never persist a raw UA.
func WithDevice(ctx context.Context, ua string) context.Context {
	device := "other"
	for _, platform := range []string{"Android", "iPhone", "iPad", "Windows", "Macintosh", "Linux"} {
		if strings.Contains(ua, platform) {
			device = platform
			break
		}
	}
	for _, b := range []struct{ token, name string }{{"Edg/", "Edge"}, {"Firefox/", "Firefox"}, {"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, b.token) {
			device += " · " + b.name
			break
		}
	}
	return context.WithValue(ctx, deviceKey{}, device)
}

type peerKey struct{}

// WithPeer stores only a masked transport peer, never a forwarded header.

func WithPeer(ctx context.Context, peer string) context.Context {
	ip, err := netip.ParseAddr(peer)
	if err != nil {
		return ctx
	}
	ip = ip.Unmap()
	bits := 48
	if ip.Is4() {
		bits = 24
	}
	return context.WithValue(ctx, peerKey{}, netip.PrefixFrom(ip, bits).Masked().String())
}
