package tlsutils

import (
	"cmp"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/yousysadmin/pkgyard/internal/core/netaddr"
)

// Modes accepted by Options.Mode.
const (
	ModeNone   = "none"
	ModeManual = "manual"
	ModeSelf   = "self"
	ModeACME   = "acme"
)

// Modes lists every mode, for validation and messages.
var Modes = []string{ModeNone, ModeManual, ModeSelf, ModeACME}

// reloadEvery is how often a manual certificate is checked for a newer file on disk.
const reloadEvery = time.Minute

// Signer issues a server certificate for hosts, PEM encoded, with the chain it should be served with.
type Signer func(hosts []string) (certPEM, keyPEM []byte, err error)

// Options is what Build needs, taken from the server config.
type Options struct {
	Mode string

	// Cert and Key are PEM files for ModeManual.
	Cert string
	Key  string

	// Hosts are the names the certificate is for, in ModeSelf and ModeACME.
	Hosts []string

	// Sign issues the ModeSelf certificate.
	Sign Signer

	// ACMEEmail, ACMECacheDir, ACMEHTTPAddr and ACMEDirectory configure ModeACME. An empty directory is Let's Encrypt.
	ACMEEmail     string
	ACMECacheDir  string
	ACMEHTTPAddr  string
	ACMEDirectory string

	Log *slog.Logger
}

// Result is a built listener setup. Config is nil without TLS. HTTP is the plain listener ModeACME needs
// for its challenges, it redirects everything else to https. The caller starts and stops it.
type Result struct {
	Config *tls.Config
	HTTP   *http.Server
}

// Build turns the options into a TLS config. Validation of the options themselves happens in the config,
// Build only reports what fails to load.
func Build(o Options) (*Result, error) {
	switch o.Mode {
	case "", ModeNone:
		return &Result{}, nil
	case ModeManual:
		r, err := newReloader(o.Cert, o.Key, o.Log)
		if err != nil {
			return nil, err
		}

		return &Result{Config: &tls.Config{GetCertificate: r.get, MinVersion: tls.VersionTLS12}}, nil
	case ModeSelf:
		certPEM, keyPEM, err := o.Sign(o.Hosts)
		if err != nil {
			return nil, fmt.Errorf("signing the https certificate: %w", err)
		}

		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, err
		}

		return &Result{Config: &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}}, nil
	case ModeACME:
		return withACME(o), nil
	default:
		return nil, fmt.Errorf("unknown tls mode %q, want one of %v", o.Mode, Modes)
	}
}

func withACME(o Options) *Result {
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(cmp.Or(o.ACMECacheDir, "data/acme")),
		Email:      o.ACMEEmail,
		HostPolicy: autocert.HostWhitelist(o.Hosts...),
	}
	if o.ACMEDirectory != "" {
		m.Client = &acme.Client{DirectoryURL: o.ACMEDirectory}
	}

	cfg := m.TLSConfig()
	cfg.MinVersion = tls.VersionTLS12
	// fasthttp speaks HTTP/1.1 alone, a client that negotiates h2 sends a preface it answers with a 400.
	cfg.NextProtos = []string{"http/1.1", acme.ALPNProto}

	return &Result{
		Config: cfg,
		HTTP: &http.Server{
			Addr:              cmp.Or(o.ACMEHTTPAddr, ":80"),
			Handler:           m.HTTPHandler(redirectToHTTPS(o.Hosts)),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    8 << 10,
		},
	}
}

// redirectToHTTPS answers everything but the ACME challenges with a 308 to https, which keeps the method
// of a misdirected POST. The Host header is the client's, so a host outside the list goes to the first one rather
// than being echoed back as an open redirect.
func redirectToHTTPS(hosts []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := netaddr.Host(r.Host)

		if len(hosts) > 0 && !slices.Contains(hosts, host) {
			host = hosts[0]
		}

		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}

// reloader serves a certificate from disk and picks up a renewed one without a restart.
// A file that fails to load keeps the last good pair.
type reloader struct {
	cert, key string
	log       *slog.Logger

	mu      sync.Mutex
	pair    *tls.Certificate
	mod     time.Time
	checked time.Time
}

func newReloader(cert, key string, log *slog.Logger) (*reloader, error) {
	r := &reloader{cert: cert, key: key, log: cmp.Or(log, slog.Default())}
	if err := r.load(time.Now()); err != nil {
		return nil, err
	}

	return r, nil
}

func (r *reloader) load(now time.Time) error {
	mod, err := r.modTime()
	if err != nil {
		return err
	}

	pair, err := tls.LoadX509KeyPair(r.cert, r.key)
	if err != nil {
		return err
	}

	r.pair, r.mod, r.checked = &pair, mod, now

	return nil
}

// modTime is the later of the two files, a renewal may write either first.
func (r *reloader) modTime() (time.Time, error) {
	var latest time.Time
	for _, p := range []string{r.cert, r.key} {
		st, err := os.Stat(p)
		if err != nil {
			return time.Time{}, err
		}

		if st.ModTime().After(latest) {
			latest = st.ModTime()
		}
	}

	return latest, nil
}

func (r *reloader) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now()
	if now.Sub(r.checked) < reloadEvery {
		return r.pair, nil
	}

	r.checked = now

	mod, err := r.modTime()
	if err == nil && mod.After(r.mod) {
		err = r.load(now)
		if err == nil {
			r.log.Info("https certificate reloaded", "cert", r.cert)
		}
	}

	if err != nil {
		r.log.Warn("https certificate not reloaded, serving the previous one", "cert", r.cert, "err", err)
	}

	return r.pair, nil
}
