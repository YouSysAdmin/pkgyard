// Package netproxy is the proxy PkgYard's own clients go through: the one HTTPS_PROXY, HTTP_PROXY and NO_PROXY
// name, http, https or socks5. A cloud metadata service is always asked directly, it answers about the machine
// that asks and a proxy in between would answer about itself.
package netproxy

import (
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpproxy"

	"github.com/yousysadmin/pkgyard/internal/core/limitio"
)

var fromEnv = sync.OnceValue(func() func(*url.URL) (*url.URL, error) {
	return httpproxy.FromEnvironment().ProxyFunc()
})

// For returns the proxy to reach u through, nil to go directly.
func For(u *url.URL) (*url.URL, error) {
	return forURL(u, fromEnv())
}

func forURL(u *url.URL, env func(*url.URL) (*url.URL, error)) (*url.URL, error) {
	if Metadata(u.Hostname()) {
		return nil, nil
	}

	return env(u)
}

// metadataHosts are the metadata services outside link-local: names, and the addresses of EC2 over IPv6 and
// Alibaba Cloud. A whole range like 100.64.0.0/10 is not one, a proxy may well live there.
var metadataHosts = map[string]bool{
	"metadata.google.internal": true,
	"metadata.tencentyun.com":  true,
	"fd00:ec2::254":            true,
	"100.100.100.200":          true,
}

// Metadata says whether host is a cloud metadata service: a link-local address (EC2, Azure, GCE, ECS, Oracle,
// OpenStack and most others) or one of metadataHosts.
func Metadata(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	ip, err := netip.ParseAddr(host)
	if err == nil {
		ip = ip.Unmap()
		host = ip.String()
	}

	return metadataHosts[host] || (err == nil && ip.IsLinkLocalUnicast())
}

// Proxy is For in the shape of http.Transport.Proxy.
func Proxy(req *http.Request) (*url.URL, error) {
	return For(req.URL)
}

// Transport is a shared transport over Proxy.
var Transport = sync.OnceValue(func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = Proxy

	return t
})

// Client is an http.Client over Transport.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: Transport()}
}

// StatusError is an answer other than 200, its body kept for a caller that reads the error the service gave.
type StatusError struct {
	Method, Path, Status string
	Code                 int
	Body                 []byte
}

func (e *StatusError) Error() string { return e.Method + " " + e.Path + ": " + e.Status }

// ReadOK sends req and reads the body of a 200 answer within limit bytes. Any other status is a *StatusError.
func ReadOK(client *http.Client, req *http.Request, limit int64) ([]byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, min(limit, 64<<10)))

		return nil, &StatusError{Method: req.Method, Path: req.URL.Path, Status: resp.Status, Code: resp.StatusCode, Body: body}
	}

	return limitio.ReadAll(resp.Body, limit)
}

// ValidURL says s is an absolute URL with a host and one of schemes, http and https when none are given.
func ValidURL(s string, schemes ...string) bool {
	if len(schemes) == 0 {
		schemes = []string{"http", "https"}
	}

	u, err := url.Parse(s)

	return err == nil && u.Host != "" && slices.Contains(schemes, u.Scheme)
}
