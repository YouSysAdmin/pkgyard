package safehttp

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

// forward is an HTTP proxy that answers every request itself, saying what it was asked for and with what credentials.
func forward(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.String()+" "+r.Header.Get("Proxy-Authorization"))
		mu.Unlock()
		_, _ = io.WriteString(w, "via proxy")
	}))
	t.Cleanup(srv.Close)

	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()

		return append([]string(nil), asked...)
	}
}

func get(t *testing.T, c *http.Client, url string) (string, error) {
	t.Helper()
	resp, err := c.Get(url) //nolint:noctx // a test.
	if err != nil {
		return "", err
	}

	defer func() { _ = resp.Body.Close() }()

	b, _ := io.ReadAll(resp.Body)

	return string(b), nil
}

// The proxy is dialled though it is on a loopback address, the target is what is checked: a name that does not
// resolve here goes to the proxy with the credentials, a private address or a name of one is refused before it.
func TestHTTPProxy(t *testing.T) {
	proxy, asked := forward(t)
	c := Client(Options{Timeout: 5 * time.Second, Proxy: "http://user:secret@" + proxy.Listener.Addr().String()})

	body, err := get(t, c, "http://pkgs.example.invalid/versions")
	if err != nil || body != "via proxy" {
		t.Fatalf("through the proxy: %q %v", body, err)
	}

	if got := asked(); len(got) != 1 || got[0] != "http://pkgs.example.invalid/versions Basic dXNlcjpzZWNyZXQ=" {
		t.Errorf("the proxy was asked %v", got)
	}

	for _, target := range []string{"http://127.0.0.1:8080/", "http://10.1.2.3/", "http://localhost/",
		"http://169.254.169.254/latest/meta-data/", "http://metadata.google.internal/"} {
		if _, err := get(t, c, target); !errors.Is(err, ErrPrivate) {
			t.Errorf("%s through the proxy: %v", target, err)
		}
	}

	if n := len(asked()); n != 1 {
		t.Errorf("the proxy was asked for a private target, %d requests", n)
	}

	// Allowed, a private target goes through the proxy too.
	open := Client(Options{Timeout: 5 * time.Second, Proxy: "http://" + proxy.Listener.Addr().String(), AllowPrivate: true})
	if body, err := get(t, open, "http://10.1.2.3/"); err != nil || body != "via proxy" {
		t.Errorf("a private target allowed: %q %v", body, err)
	}
}

// A pool has a client for each proxy and one for none, and refuses a name it does not have rather than going direct.
func TestPool(t *testing.T) {
	proxy, asked := forward(t)
	p := NewPool(Options{Timeout: 5 * time.Second}, map[string]string{"corp": "http://" + proxy.Listener.Addr().String()})

	corp, err := p.Client("corp")
	if err != nil {
		t.Fatal(err)
	}

	if body, err := get(t, corp, "http://pkgs.example.invalid/"); err != nil || body != "via proxy" || len(asked()) != 1 {
		t.Errorf("through corp: %q %v", body, err)
	}

	for _, name := range []string{"", "direct"} {
		direct, err := p.Client(name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := get(t, direct, "http://pkgs.example.invalid/"); err == nil || len(asked()) != 1 {
			t.Errorf("%q went through the proxy: %v", name, err)
		}
	}

	if _, err := p.Client("gone"); !errors.Is(err, ErrUnknownProxy) {
		t.Errorf("a proxy the configuration lost: %v", err)
	}
}

// socks5h hands the name to the proxy, which resolves it.
func TestSOCKS5Proxy(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "via socks "+r.Host)
	}))
	defer backend.Close()

	addr, asked := socks5(t, backend.Listener.Addr().String())
	c := Client(Options{Timeout: 5 * time.Second, Proxy: "socks5h://" + addr})
	body, err := get(t, c, "http://pkgs.example.invalid/info/rack")
	if err != nil || body != "via socks pkgs.example.invalid" {
		t.Fatalf("through socks5h: %q %v", body, err)
	}

	if got := asked(); len(got) != 1 || got[0] != "pkgs.example.invalid:80" {
		t.Errorf("the socks proxy was asked %v", got)
	}

	if _, err := get(t, c, "http://192.168.1.1/"); !errors.Is(err, ErrPrivate) {
		t.Errorf("a private target through socks: %v", err)
	}
}

// socks5 is a SOCKS5 proxy without authentication that connects every CONNECT to backend, keeping what it was asked.
func socks5(t *testing.T, backend string) (string, func() []string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = l.Close() })

	var mu sync.Mutex
	var asked []string
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}

			go func() {
				defer func() { _ = conn.Close() }()

				buf := make([]byte, 262)
				if _, err := io.ReadFull(conn, buf[:2]); err != nil {
					return
				}

				_, _ = io.ReadFull(conn, buf[:buf[1]])
				_, _ = conn.Write([]byte{5, 0})
				if _, err := io.ReadFull(conn, buf[:4]); err != nil {
					return
				}

				var host string
				switch buf[3] {
				case 1:
					_, _ = io.ReadFull(conn, buf[:4])
					host = net.IP(buf[:4]).String()
				case 3:
					_, _ = io.ReadFull(conn, buf[:1])
					n := int(buf[0])
					_, _ = io.ReadFull(conn, buf[:n])
					host = string(buf[:n])
				default:
					return
				}

				_, _ = io.ReadFull(conn, buf[:2])
				port := binary.BigEndian.Uint16(buf[:2])
				mu.Lock()
				asked = append(asked, host+":"+strconv.Itoa(int(port)))
				mu.Unlock()

				up, err := net.Dial("tcp", backend)
				if err != nil {
					return
				}

				defer func() { _ = up.Close() }()

				_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go func() { _, _ = io.Copy(up, conn) }()
				_, _ = io.Copy(conn, up)
			}()
		}
	}()

	return l.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()

		return append([]string(nil), asked...)
	}
}

func TestAddresses(t *testing.T) {
	got := addresses("http://proxy.corp:3128", "socks5h://user:p@10.0.0.5", "https://Proxy.Example", "plain:8080", "")
	for _, want := range []string{"proxy.corp:3128", "10.0.0.5:1080", "proxy.example:443", "plain:8080"} {
		if !got[want] {
			t.Errorf("%s missing from %v", want, got)
		}
	}
}
