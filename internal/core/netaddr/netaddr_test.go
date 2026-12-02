package netaddr

import "testing"

func TestPublic(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.7":         "203.0.113.7",
		"2001:db8::1":         "2001:db8::1",
		"::ffff:198.51.100.2": "198.51.100.2",
		"10.0.0.5":            "",
		"192.168.1.2":         "",
		"172.16.4.4":          "",
		"100.72.1.1":          "",
		"127.0.0.1":           "",
		"169.254.169.254":     "",
		"0.0.0.0":             "",
		"224.0.0.1":           "",
		"fd00::1":             "",
		"fe80::1":             "",
		"::1":                 "",
		"64:ff9b::7f00:1":     "",
		"64:ff9b::a9fe:a9fe":  "",
		"64:ff9b::a00:5":      "",
		"64:ff9b::cb00:7107":  "64:ff9b::cb00:7107",
		"64:ff9b:1::1":        "",
		"2002:7f00:1::1":      "",
		"2002:c0a8:102::1":    "",
		"2002:cb00:7107::1":   "2002:cb00:7107::1",
		"::7f00:1":            "",
		"::cb00:7107":         "",
		"2001::1":             "",
		"0.1.2.3":             "",
		"192.0.0.8":           "",
		"198.18.0.1":          "",
		"198.19.255.1":        "",
		"240.0.0.1":           "",
		"255.255.255.255":     "",
		"unknown":             "",
		"":                    "",
	} {
		if got := Public(in); got != want {
			t.Errorf("Public(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHost(t *testing.T) {
	for in, want := range map[string]string{"a.example:443": "a.example", "[::1]:80": "::1", "::1": "::1", "10.0.0.1": "10.0.0.1"} {
		if got := Host(in); got != want {
			t.Errorf("Host(%q) = %q", in, got)
		}
	}
}

func TestFromKernelHex(t *testing.T) {
	for in, want := range map[string]string{
		"0100007F":                         "127.0.0.1",
		"0102A8C0":                         "192.168.2.1",
		"00000000000000000000000001000000": "::1",
		"0000000000000000FFFF00000100007F": "::ffff:127.0.0.1",
	} {
		ip, ok := FromKernelHex(in)
		if !ok || ip.String() != want {
			t.Errorf("FromKernelHex(%q) = %s %v, want %s", in, ip, ok, want)
		}
	}

	if _, ok := FromKernelHex("zz"); ok {
		t.Error("bad hex taken")
	}
}
