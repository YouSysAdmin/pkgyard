// Package safehttp is the HTTP client for requests a project member aims: a webhook's endpoint, a mirror's upstream.
// It refuses an address that is not public unless allowed, so such a request cannot reach the server's own network,
// it follows no redirect, which could lead there too, and it goes through the proxy the repository or the webhook
// picked of outbound.proxies, or none.
package safehttp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/idna"

	"github.com/yousysadmin/pkgyard/internal/core/netaddr"
	"github.com/yousysadmin/pkgyard/internal/core/netproxy"
)

// ErrPrivate is a connection refused because the address is not public.
var ErrPrivate = errors.New("the address is not public")

// Options are a client's: Timeout bounds dialling and waiting for the answer's headers, Total the whole request with
// its body (Timeout when zero), AllowPrivate lets it reach any address, Proxy is the URL of the proxy every request
// goes through, empty for none.
type Options struct {
	Timeout      time.Duration
	Total        time.Duration
	AllowPrivate bool
	Proxy        string
}

// Pool is a client for each proxy of outbound.proxies and one for none, each with its own connections.
type Pool struct {
	clients map[string]*http.Client
}

// NewPool builds the clients of o, one direct and one for each proxy, by name to URL.
func NewPool(o Options, proxies map[string]string) *Pool {
	o.Proxy = ""
	p := &Pool{clients: map[string]*http.Client{"": Client(o)}}
	for name, raw := range proxies {
		o.Proxy = raw
		p.clients[name] = Client(o)
	}

	return p
}

// ErrUnknownProxy is a proxy a repository or a webhook picked that outbound.proxies no longer names.
var ErrUnknownProxy = errors.New("outbound.proxies names no such proxy")

// Client is the client of a proxy by its name, empty or direct for none. A name the configuration lost is an error,
// never a request without the proxy it was meant to go through.
func (p *Pool) Client(name string) (*http.Client, error) {
	if name == "direct" {
		name = ""
	}

	c, ok := p.clients[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, ErrUnknownProxy)
	}

	return c, nil
}

// Client builds a client of the options. Directly, the check is on the address dialled, after the name is resolved,
// so a name that resolves to a private address is refused too. Through a proxy, the proxy is dialled whatever its
// address, it is the operator's, and the target is checked before the request: an address or a name that resolves
// here to one that is not public is refused. A name that does not resolve here is the proxy's to resolve, as in a
// closed network that reaches out through it alone.
func Client(o Options) *http.Client {
	proxyFor, proxies := proxyFunc(o)
	direct := &net.Dialer{Timeout: o.Timeout, Control: func(_, address string, _ syscall.RawConn) error {
		if o.AllowPrivate {
			return nil
		}

		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}

		ip, err := netip.ParseAddr(host)
		if err != nil || !netaddr.IsPublic(ip) {
			return fmt.Errorf("%s: %w", host, ErrPrivate)
		}

		return nil
	}}
	plain := &net.Dialer{Timeout: o.Timeout}

	transport := &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) { return proxyFor(req.URL) },
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if proxies[strings.ToLower(address)] {
				return plain.DialContext(ctx, network, address)
			}

			return direct.DialContext(ctx, network, address)
		},
		ForceAttemptHTTP2: true, TLSHandshakeTimeout: o.Timeout, ResponseHeaderTimeout: o.Timeout,
		DisableCompression: true,
	}

	total := cmp.Or(o.Total, o.Timeout)

	return &http.Client{
		Timeout:       total,
		Transport:     &guard{next: transport, proxyFor: proxyFor, allowPrivate: o.AllowPrivate},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// guard checks the target of a request that goes through a proxy, which the dialler never sees.
type guard struct {
	next         http.RoundTripper
	proxyFor     func(*url.URL) (*url.URL, error)
	allowPrivate bool
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if !g.allowPrivate {
		if p, err := g.proxyFor(req.URL); err == nil && p != nil {
			if err := checkTarget(req.Context(), req.URL.Hostname()); err != nil {
				return nil, err
			}
		}
	}

	return g.next.RoundTrip(req)
}

// numericHost is a host made of one to four numeric parts, decimal, octal or 0x hex, the forms inet_aton takes.
var numericHost = regexp.MustCompile(`^(0[xX][0-9a-fA-F]*|[0-9]+)(\.(0[xX][0-9a-fA-F]*|[0-9]+)){0,3}\.?$`)

// checkTarget refuses a host that is, or resolves here to, an address that is not public, a cloud metadata service
// by name too. A name that does not resolve here passes, the proxy resolves it.
func checkTarget(ctx context.Context, host string) error {
	// The transport hands the proxy a non-ASCII host as IDNA maps it, so it is judged in that form: fullwidth
	// digits and dots, or U+3002, become a plain address the checks below would otherwise never see.
	if !isASCII(host) {
		mapped, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return fmt.Errorf("%q is not a host name: %w", host, ErrPrivate)
		}

		host = mapped
	}

	if netproxy.Metadata(host) || isLocalhost(host) {
		return fmt.Errorf("%s: %w", host, ErrPrivate)
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		if !netaddr.IsPublic(ip) {
			return fmt.Errorf("%s: %w", host, ErrPrivate)
		}

		return nil
	}

	// 127.1, 2130706433 or 0x7f.0.0.1 is no name here, yet a proxy that resolves with inet_aton reads it as an
	// address. No real host name is all numbers, so a host written as one is refused unless it is canonical.
	if numericHost.MatchString(host) {
		return fmt.Errorf("%s is an address in a form only some resolvers read: %w", host, ErrPrivate)
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil
	}

	for _, ip := range ips {
		if !netaddr.IsPublic(ip) {
			return fmt.Errorf("%s resolves to %s: %w", host, ip, ErrPrivate)
		}
	}

	return nil
}

// isLocalhost reports a name that is loopback whatever DNS says (RFC 6761): localhost and the names under it, with
// or without the root's dot. Go's own resolver finds "localhost." neither in /etc/hosts nor in DNS, and a name
// that does not resolve here is handed to the proxy, which may read it as its own loopback.
func isLocalhost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))

	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}

	return true
}

// proxyFunc is the proxy every URL goes through, nil for none, and its address as the transport dials it.
func proxyFunc(o Options) (func(*url.URL) (*url.URL, error), map[string]bool) {
	if o.Proxy == "" {
		return func(*url.URL) (*url.URL, error) { return nil, nil }, map[string]bool{}
	}

	proxy, err := url.Parse(o.Proxy)
	if err != nil {
		return func(*url.URL) (*url.URL, error) { return nil, err }, map[string]bool{}
	}

	return func(*url.URL) (*url.URL, error) { return proxy, nil }, addresses(o.Proxy)
}

// addresses are the host:port a transport dials for each proxy URL, its scheme's port when it names none.
func addresses(raws ...string) map[string]bool {
	ports := map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}
	out := map[string]bool{}
	for _, raw := range raws {
		if raw == "" {
			continue
		}

		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}

		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			continue
		}

		port := cmp.Or(u.Port(), ports[u.Scheme])

		out[strings.ToLower(net.JoinHostPort(u.Hostname(), port))] = true
	}

	return out
}
