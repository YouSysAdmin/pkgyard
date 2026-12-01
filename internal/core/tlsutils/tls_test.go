package tlsutils

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/yousysadmin/pkgyard/internal/core/ca"
)

func authority(t *testing.T) *ca.Authority {
	t.Helper()

	a, err := ca.New("test")
	if err != nil {
		t.Fatal(err)
	}

	return a
}

func leaf(t *testing.T, c *tls.Certificate) *x509.Certificate {
	t.Helper()

	cert, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}

	return cert
}

func TestNoneServesPlain(t *testing.T) {
	for _, mode := range []string{"", ModeNone} {
		r, err := Build(Options{Mode: mode})
		if err != nil || r.Config != nil || r.HTTP != nil {
			t.Errorf("%q: %+v, %v", mode, r, err)
		}
	}
}

func TestUnknownModeIsRefused(t *testing.T) {
	if _, err := Build(Options{Mode: "letsencrypt"}); err == nil {
		t.Error("an unknown mode was accepted")
	}
}

func TestSelfIsSignedByTheCA(t *testing.T) {
	a := authority(t)

	r, err := Build(Options{Mode: ModeSelf, Hosts: []string{"pkgyard.example.com"}, Sign: a.SignServer})
	if err != nil {
		t.Fatal(err)
	}

	cert := leaf(t, &r.Config.Certificates[0])
	if _, err := cert.Verify(x509.VerifyOptions{Roots: a.Pool(), DNSName: "pkgyard.example.com"}); err != nil {
		t.Errorf("the self certificate does not verify against the CA: %v", err)
	}
}

func TestManualReloadsARenewedCertificate(t *testing.T) {
	a := authority(t)
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")

	write := func(host string, mod time.Time) {
		certPEM, keyPEM, err := a.SignServer([]string{host})
		if err != nil {
			t.Fatal(err)
		}

		for path, data := range map[string][]byte{certPath: certPEM, keyPath: keyPEM} {
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}

			if err := os.Chtimes(path, mod, mod); err != nil {
				t.Fatal(err)
			}
		}
	}

	write("old.example.com", time.Now().Add(-time.Hour))

	r, err := newReloader(certPath, keyPath, nil)
	if err != nil {
		t.Fatal(err)
	}

	get := r.get

	c, _ := get(nil)
	if leaf(t, c).DNSNames[0] != "old.example.com" {
		t.Fatalf("served %v", leaf(t, c).DNSNames)
	}

	write("new.example.com", time.Now())

	// Within the check interval the served pair stays.
	if c, _ := get(nil); leaf(t, c).DNSNames[0] != "old.example.com" {
		t.Errorf("reloaded before the check interval: %v", leaf(t, c).DNSNames)
	}

	// Past it the renewed pair is picked up.
	r.checked = time.Now().Add(-2 * reloadEvery)
	if c, _ := get(nil); leaf(t, c).DNSNames[0] != "new.example.com" {
		t.Errorf("renewal not picked up: %v", leaf(t, c).DNSNames)
	}

	// A broken file keeps the last good pair.
	if err := os.WriteFile(certPath, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	r.checked = time.Now().Add(-2 * reloadEvery)
	if c, err := get(nil); err != nil || leaf(t, c).DNSNames[0] != "new.example.com" {
		t.Errorf("a broken renewal replaced the pair: %v", err)
	}
}

func TestManualServesTheFiles(t *testing.T) {
	a := authority(t)
	dir := t.TempDir()
	certPEM, keyPEM, err := a.SignServer([]string{"pkgyard.example.com"})
	if err != nil {
		t.Fatal(err)
	}

	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	_ = os.WriteFile(certPath, certPEM, 0o600)
	_ = os.WriteFile(keyPath, keyPEM, 0o600)

	r, err := Build(Options{Mode: ModeManual, Cert: certPath, Key: keyPath})
	if err != nil {
		t.Fatal(err)
	}

	if c, err := r.Config.GetCertificate(nil); err != nil || leaf(t, c).DNSNames[0] != "pkgyard.example.com" {
		t.Errorf("manual: %v", err)
	}
}

func TestManualNeedsReadableFiles(t *testing.T) {
	if _, err := Build(Options{Mode: ModeManual, Cert: "/nonexistent.crt", Key: "/nonexistent.key"}); err == nil {
		t.Error("missing files were accepted")
	}
}

func TestACMERedirectsToAListedHost(t *testing.T) {
	r, err := Build(Options{Mode: ModeACME, Hosts: []string{"pkgyard.example.com"}, ACMECacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	if r.HTTP.Addr != ":80" || r.Config.GetCertificate == nil {
		t.Fatalf("acme setup: %+v", r)
	}

	if slices.Contains(r.Config.NextProtos, "h2") || !slices.Contains(r.Config.NextProtos, acme.ALPNProto) {
		t.Errorf("acme protocols: want http/1.1 and acme-tls/1, got %v", r.Config.NextProtos)
	}

	for host, want := range map[string]string{
		"pkgyard.example.com":    "https://pkgyard.example.com/app/?x=1",
		"pkgyard.example.com:80": "https://pkgyard.example.com/app/?x=1",
		"attacker.example.com":   "https://pkgyard.example.com/app/?x=1",
	} {
		req := httptest.NewRequest(http.MethodPost, "http://"+host+"/app/?x=1", nil)
		rec := httptest.NewRecorder()
		r.HTTP.Handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != want {
			t.Errorf("%s: %d %s", host, rec.Code, rec.Header().Get("Location"))
		}
	}
}
