package netproxy

import (
	"net/url"
	"testing"

	"golang.org/x/net/http/httpproxy"
)

func TestMetadataGoesDirect(t *testing.T) {
	env := (&httpproxy.Config{HTTPSProxy: "socks5://proxy:1080", HTTPProxy: "http://proxy:3128", NoProxy: "internal.example"}).ProxyFunc()

	for raw, want := range map[string]string{
		"http://169.254.169.254/latest/api/token": "",
		"http://169.254.170.2/v2/credentials":     "",
		"http://[fd00:ec2::254]/latest":           "",
		"http://metadata.google.internal/x":       "",
		"http://100.100.100.200/latest/meta-data": "",
		"http://[::ffff:100.100.100.200]/latest":  "",
		"http://Metadata.TencentYun.com./meta":    "",
		"http://100.100.100.201/x":                "http://proxy:3128",
		"http://10.0.0.1/x":                       "http://proxy:3128",
		"https://pkgyard.example:8443":            "socks5://proxy:1080",
		"https://git.internal.example/x":          "",
	} {
		u, _ := url.Parse(raw)
		p, err := forURL(u, env)
		if err != nil {
			t.Fatal(err)
		}

		got := ""
		if p != nil {
			got = p.String()
		}

		if got != want {
			t.Errorf("%s: proxy %q, want %q", raw, got, want)
		}
	}
}
