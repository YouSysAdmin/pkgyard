package blob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/awsapi"
)

// Against a real S3 compatible store when one is configured: task test-s3 runs it on rustfs from compose.yaml,
// by hand it is PKGYARD_TEST_S3=http://pkgyardkey:pkgyardsecret@127.0.0.1:9000/pkgyard-test
func TestS3RoundTrip(t *testing.T) {
	raw := os.Getenv("PKGYARD_TEST_S3")
	if raw == "" {
		t.Skip("PKGYARD_TEST_S3 not set")
	}

	endpoint, bucket, _ := strings.Cut(strings.SplitN(raw, "@", 2)[1], "/")
	userinfo := strings.TrimPrefix(strings.SplitN(raw, "@", 2)[0], "http://")
	key, secret, _ := strings.Cut(userinfo, ":")

	s, err := NewS3(t.Context(), S3Config{Bucket: bucket, Endpoint: "http://" + endpoint, AccessKeyID: key, SecretAccessKey: secret, Prefix: "test/"})
	if err != nil {
		t.Fatal(err)
	}

	// A call ends with its context, the store is not asked.
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := s.Stat(ended, Hash([]byte("x"))); !errors.Is(err, context.Canceled) {
		t.Fatalf("stat with an ended context: %v", err)
	}

	data := bytes.Repeat([]byte("pkgyard bundle "), 10000)
	hash, n, err := s.Put(t.Context(), bytes.NewReader(data))
	if err != nil || n != int64(len(data)) || hash != Hash(data) {
		t.Fatalf("put = %s %d %v", hash, n, err)
	}

	// A second put of the same bytes uploads them again and answers the same hash.
	if h2, _, err := s.Put(t.Context(), bytes.NewReader(data)); err != nil || h2 != hash {
		t.Fatalf("second put = %s %v", h2, err)
	}

	rc, size, err := s.Open(t.Context(), hash)
	if err != nil || size != int64(len(data)) {
		t.Fatalf("open = %d %v", size, err)
	}

	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, data) {
		t.Fatal("content differs")
	}

	// A range is asked of the store, the part alone comes back.
	part, err := s.OpenRange(t.Context(), hash, 100, 50)
	if err != nil {
		t.Fatal(err)
	}

	got, _ = io.ReadAll(part)
	_ = part.Close()
	if !bytes.Equal(got, data[100:150]) {
		t.Fatalf("range = %q", got)
	}

	// A presigned URL reads the blob with no credentials, and with its signature changed it does not.
	signed, err := s.PresignGet(t.Context(), hash, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get(signed) //nolint:noctx // a test against the local store.
	if err != nil {
		t.Fatal(err)
	}

	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, data) {
		t.Fatalf("presigned GET: %d, %d bytes", resp.StatusCode, len(body))
	}

	forged := signed[:len(signed)-1] + map[bool]string{true: "0", false: "1"}[signed[len(signed)-1] != '0']
	if resp, err := http.Get(forged); err != nil || resp.StatusCode == http.StatusOK { //nolint:noctx // as above.
		t.Fatalf("a forged signature was taken: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	if info, err := s.Stat(t.Context(), hash); err != nil || info.Size != int64(len(data)) || time.Since(info.ModTime) > time.Hour {
		t.Fatalf("stat = %+v %v", info, err)
	}

	if want := "s3://" + bucket + "/test/" + hash[:2] + "/" + hash; s.Locate(hash) != want {
		t.Fatalf("locate = %s, want %s", s.Locate(hash), want)
	}

	listed := false
	if err := s.List(t.Context(), func(b Info) error {
		listed = listed || b.Hash == hash

		return nil
	}); err != nil || !listed {
		t.Fatalf("list found the blob %v, err %v", listed, err)
	}

	if err := s.Delete(t.Context(), hash); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.Open(t.Context(), hash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open after delete = %v", err)
	}

	if _, err := s.Stat(t.Context(), hash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stat after delete = %v", err)
	}

	// A prefix of its own, so the listing holds the blobs this test stored alone.
	ordered, err := NewS3(t.Context(), S3Config{Bucket: bucket, Endpoint: "http://" + endpoint, AccessKeyID: key, SecretAccessKey: secret,
		Prefix: "order-" + Hash([]byte(time.Now().String()))[:8] + "/"})
	if err != nil {
		t.Fatal(err)
	}

	checkListOrder(t, ordered)
	_ = ordered.List(t.Context(), func(b Info) error { return ordered.Delete(t.Context(), b.Hash) })

	if _, err := NewS3(t.Context(), S3Config{Bucket: "no-such-bucket-pkgyard", Endpoint: "http://" + endpoint, AccessKeyID: key, SecretAccessKey: secret}); err == nil {
		t.Fatal("a missing bucket was accepted at boot")
	}
}

// Every PUT carries its Content-Length, an empty blob too, which S3 refuses with 411 without one.
func TestS3PutSendsTheLength(t *testing.T) {
	var lengths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The bucket check on open.
		if r.Method != http.MethodPut {
			return
		}

		lengths = append(lengths, strings.Join(r.Header.Values("Content-Length"), ","))
		if len(r.TransferEncoding) > 0 || r.Header.Get("Content-Length") == "" {
			w.WriteHeader(http.StatusLengthRequired)

			return
		}

		_, _ = io.Copy(io.Discard, r.Body)
	}))
	defer srv.Close()

	s, err := NewS3(t.Context(), S3Config{Bucket: "b", Endpoint: srv.URL, AccessKeyID: "k", SecretAccessKey: "s"})
	if err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{"", "hello"} {
		if _, n, err := s.Put(t.Context(), strings.NewReader(body)); err != nil || n != int64(len(body)) {
			t.Errorf("put %q: %d %v", body, n, err)
		}
	}

	if strings.Join(lengths, " ") != "0 5" {
		t.Errorf("Content-Length sent = %q", lengths)
	}
}

// An endpoint with a path keeps it, and a 503 SlowDown is tried again with the whole body.
func TestS3EndpointPathAndRetry(t *testing.T) {
	var paths []string
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Method != http.MethodPut {
			return
		}

		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if len(bodies) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "<Error><Code>SlowDown</Code></Error>")
		}
	}))
	defer srv.Close()

	s, err := NewS3(t.Context(), S3Config{Bucket: "b", Endpoint: srv.URL + "/storage/", AccessKeyID: "k", SecretAccessKey: "s"})
	if err != nil {
		t.Fatal(err)
	}

	hash, _, err := s.Put(t.Context(), strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Join(bodies, " ") != "hello hello" {
		t.Errorf("bodies sent = %q", bodies)
	}

	want := "/storage/b/" + shard(hash)
	if paths[0] != "/storage/b" || paths[len(paths)-1] != want {
		t.Errorf("paths = %q, want /storage/b then %s", paths, want)
	}

	presigned, err := s.PresignGet(t.Context(), hash, time.Minute)
	if err != nil || !strings.Contains(presigned, want+"?") {
		t.Errorf("presigned = %s %v", presigned, err)
	}
}

// pipeListener serves the connections a transport opens in memory, so a test runs on synctest's clock.
type pipeListener struct{ conns chan net.Conn }

func (l pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l pipeListener) Accept() (net.Conn, error) {
	c, ok := <-l.conns
	if !ok {
		return nil, net.ErrClosed
	}

	return c, nil
}

func (pipeListener) Close() error   { return nil }
func (pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

// A blob that takes longer than any call may is read to its end, while a store that never answers is given up on.
func TestS3SlowTransfer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := pipeListener{conns: make(chan net.Conn)}
		silent := Hash([]byte("silent"))
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, silent) {
				<-r.Context().Done()

				return
			}

			w.Header().Set("Content-Length", "10")
			_, _ = io.WriteString(w, "first")
			_ = http.NewResponseController(w).Flush()
			time.Sleep(time.Hour)
			_, _ = io.WriteString(w, "later")
		})}
		go func() { _ = srv.Serve(l) }()

		base, _ := url.Parse("http://s3.test")
		client := s3Client()
		transport := client.Transport.(*http.Transport)
		transport.Proxy, transport.DialContext = nil, l.dial
		s := &S3{cfg: S3Config{Bucket: "b", Region: "us-east-1", PathStyle: true}, base: base, client: client,
			creds: &awsapi.Provider{Static: awsapi.Credentials{AccessKeyID: "k", SecretAccessKey: "s"}}}

		rc, _, err := s.Open(t.Context(), Hash([]byte("slow")))
		if err != nil {
			t.Fatal(err)
		}

		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || string(got) != "firstlater" {
			t.Errorf("a slow blob = %q, %v", got, err)
		}

		if rc, _, err := s.Open(t.Context(), silent); err == nil {
			_ = rc.Close()
			t.Error("a store that never answers opened a blob")
		}

		transport.CloseIdleConnections()
		close(l.conns)
		_ = srv.Close()
	})
}
