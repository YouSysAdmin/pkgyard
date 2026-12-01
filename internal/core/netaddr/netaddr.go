// Package netaddr classifies IP addresses.
package netaddr

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/netip"
)

// sharedSpace is RFC 6598, the carrier NAT range, private in all but name.
var sharedSpace = netip.MustParsePrefix("100.64.0.0/10")

// IsPublic says ip is reachable from the internet: global unicast, not private (RFC 1918, fc00::/7) and not the
// carrier NAT range. An IPv4 address mapped into IPv6 is judged as IPv4.
func IsPublic(ip netip.Addr) bool {
	ip = ip.Unmap()

	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedSpace.Contains(ip)
}

// Public is s in its canonical form when it is a public address, empty for anything else.
func Public(s string) string {
	ip, err := netip.ParseAddr(s)
	if err != nil || !IsPublic(ip) {
		return ""
	}

	return ip.Unmap().String()
}

// Host is hostport without its port, hostport as it is when it has none.
func Host(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}

	return hostport
}

// FromKernelHex reads an address as /proc/net prints it: hex, each 32-bit word in host byte order, which is little
// endian on every platform pkgyard ships for.
func FromKernelHex(s string) (netip.Addr, bool) {
	raw, err := hex.DecodeString(s)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.Addr{}, false
	}

	b := make([]byte, len(raw))
	for i := 0; i < len(raw); i += 4 {
		binary.BigEndian.PutUint32(b[i:], binary.LittleEndian.Uint32(raw[i:]))
	}

	return netip.AddrFromSlice(b)
}
