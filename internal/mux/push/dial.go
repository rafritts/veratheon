package push

import (
	"net"
	"net/netip"
	"syscall"

	"github.com/rafritts/veratheon/internal/obs"
)

var blockedPushPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
}

func blockPrivateDial(_ string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return obs.E(obs.BadRequest, "push: invalid dial address", err)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return obs.E(obs.BadRequest, "push: invalid dial ip", err)
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() {
		return obs.E(obs.BadRequest, "push: non-public target address refused", nil)
	}
	for _, pfx := range blockedPushPrefixes {
		if pfx.Contains(addr) {
			return obs.E(obs.BadRequest, "push: non-public target address refused", nil)
		}
	}
	return nil
}
