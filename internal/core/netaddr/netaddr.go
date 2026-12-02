// Package netaddr classifies IP addresses.
package netaddr

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/netip"
)

// denied are ranges a global unicast check lets through that are not the internet: carrier NAT (RFC 6598), this
// network, IETF protocol assignments, benchmarking, reserved, IPv4-compatible IPv6, Teredo and local-use NAT64.
var denied = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

// NAT64 (RFC 6052) and 6to4 (RFC 3056) carry an IPv4 address, judged as itself.
var (
	nat64     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// IsPublic says ip is reachable from the internet: global unicast, not private (RFC 1918, fc00::/7) and in no
// denied range. An IPv4 address mapped or translated into IPv6 is judged as IPv4.
func IsPublic(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Is6() {
		b := ip.As16()
		switch {
		case nat64.Contains(ip):
			return IsPublic(netip.AddrFrom4([4]byte(b[12:16])))
		case sixToFour.Contains(ip):
			return IsPublic(netip.AddrFrom4([4]byte(b[2:6])))
		}
	}

	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}

	for _, p := range denied {
		if p.Contains(ip) {
			return false
		}
	}

	return true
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
