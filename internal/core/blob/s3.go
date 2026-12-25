package blob

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/awsapi"
	"github.com/yousysadmin/pkgyard/internal/core/netproxy"
	"github.com/yousysadmin/pkgyard/internal/core/retry"
)

// S3Config is where blobs live in S3 or an S3 compatible store. With no keys the store looks
// in the environment (AWS_ACCESS_KEY_ID and friends) and then asks the EC2 instance metadata service,
// so a server on an instance with a role needs no secret at all.
type S3Config struct {
	Bucket string
	Prefix string
	Region string

	// Endpoint is set for MinIO, R2 and the like, e.g. http://minio:9000. Empty means AWS.
	Endpoint string

	// PathStyle puts the bucket in the path instead of the host name, which most compatible stores need.
	// Forced on with an Endpoint.
	PathStyle bool

	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// S3 stores blobs as <prefix><first two of the hash>/<hash>, as FS does. Signed with SigV4 over net/http, so the server carries no AWS SDK.
type S3 struct {
	cfg    S3Config
	base   *url.URL
	client *http.Client
	creds  *awsapi.Provider
}

const (
	// s3HeaderTimeout is how long S3 may take to start answering once it has the whole request.
	s3HeaderTimeout = 2 * time.Minute

	// s3CallTimeout bounds a call that moves no blob, its retries included.
	s3CallTimeout = 10 * time.Minute
)

// s3Client has no timeout of its own: it would cut a large blob off in the middle of its body. A transfer lasts as
// long as its context, only the wait for an answer is bounded.
func s3Client() *http.Client {
	t := netproxy.Transport().Clone()
	t.ResponseHeaderTimeout = s3HeaderTimeout

	return &http.Client{Transport: t}
}

// NewS3 validates the config and checks the bucket answers.
func NewS3(ctx context.Context, cfg S3Config) (*S3, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("s3: bucket is required")
	}

	cfg.Region = cmp.Or(cfg.Region, "us-east-1")

	var base *url.URL
	var err error
	switch {
	case cfg.Endpoint != "":
		cfg.PathStyle = true
		base, err = url.Parse(strings.TrimRight(cfg.Endpoint, "/"))
	case cfg.PathStyle:
		base, err = url.Parse("https://s3." + cfg.Region + ".amazonaws.com")
	default:
		base, err = url.Parse("https://" + cfg.Bucket + ".s3." + cfg.Region + ".amazonaws.com")
	}

	if err != nil {
		return nil, fmt.Errorf("s3: endpoint: %w", err)
	}

	s := &S3{
		cfg:    cfg,
		base:   base,
		client: s3Client(),
		creds:  &awsapi.Provider{Static: awsapi.Credentials{AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey, Token: cfg.SessionToken}},
	}

	// A HEAD on the bucket fails fast on a typo, bad keys or no network, at boot rather than at the first upload.
	ctx, cancel := context.WithTimeout(ctx, s3CallTimeout)
	defer cancel()

	resp, err := s.do(ctx, http.MethodHead, "", nil, awsapi.EmptySHA256, 0)
	if err != nil {
		return nil, fmt.Errorf("s3: bucket %s: %w", cfg.Bucket, err)
	}

	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("s3: bucket %s answered %s", cfg.Bucket, resp.Status)
	}

	return s, nil
}

// objectURL is the object's address under the endpoint's own path, the bucket's for an empty key.
func (s *S3) objectURL(key string) *url.URL {
	u := *s.base
	u.RawPath = ""
	u.Path = strings.TrimRight(u.Path, "/")
	if s.cfg.PathStyle {
		u.Path += "/" + s.cfg.Bucket
	}

	if key != "" {
		u.Path += "/" + key
	} else if !s.cfg.PathStyle {
		u.Path += "/"
	}

	return &u
}

func (s *S3) key(hash string) string { return s.cfg.Prefix + shard(hash) }

// Locate is the blob's object as an s3:// URL.
func (s *S3) Locate(hash string) string { return "s3://" + s.cfg.Bucket + "/" + s.key(hash) }

// do sends one signed request about an object, the bucket for an empty key.
func (s *S3) do(ctx context.Context, method, key string, body io.Reader, payloadHash string, size int64) (*http.Response, error) {
	return s.send(ctx, method, s.objectURL(key), body, payloadHash, size)
}

func (s *S3) send(ctx context.Context, method string, u *url.URL, body io.Reader, payloadHash string, size int64) (*http.Response, error) {
	return s.sendWith(ctx, method, u, body, payloadHash, size, nil)
}

// s3Attempts bounds the tries of a request S3 answered with a server error, a 503 SlowDown under load included.
const s3Attempts = 4

// sendWith is send with headers of the request's own, set before it is signed. A server error is tried again when
// the body can be sent again: none, or one that seeks back to where it started.
func (s *S3) sendWith(ctx context.Context, method string, u *url.URL, body io.Reader, payloadHash string, size int64,
	headers map[string]string,
) (*http.Response, error) {
	// An empty body goes as NoBody: a reader with a zero length is sent chunked, without the Content-Length S3 needs.
	if body != nil && size == 0 {
		body = http.NoBody
	}

	attempts, start := s3Attempts, int64(0)
	seeker, seekable := body.(io.Seeker)
	switch {
	case seekable:
		var err error
		if start, err = seeker.Seek(0, io.SeekCurrent); err != nil {
			return nil, err
		}
	case body != nil && body != http.NoBody:
		attempts = 1
	}

	var resp *http.Response
	err := retry.Do(ctx, attempts, 200*time.Millisecond, func() (bool, error) {
		if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
		}

		if seekable {
			if _, err := seeker.Seek(start, io.SeekStart); err != nil {
				return false, err
			}
		}

		var err error
		resp, err = s.sendOnce(ctx, method, u, body, payloadHash, size, headers) //nolint:bodyclose // the caller closes it
		if err != nil {
			return false, err
		}

		return resp.StatusCode >= 500, nil
	})
	if err != nil {
		if resp != nil {
			_ = resp.Body.Close()
		}

		return nil, err
	}

	return resp, nil
}

func (s *S3) sendOnce(ctx context.Context, method string, u *url.URL, body io.Reader, payloadHash string, size int64,
	headers map[string]string,
) (*http.Response, error) {
	creds, err := s.creds.Get(ctx)
	if err != nil {
		return nil, err
	}

	// The transport closes a body it is given, the caller's file stays open for another attempt.
	if body != nil && body != http.NoBody {
		body = io.NopCloser(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}

	if body != nil {
		req.ContentLength = size
	}

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	awsapi.Sign(req, creds, s.cfg.Region, "s3", payloadHash, time.Now())

	return s.client.Do(req)
}

// Put spools the body to a temp file while hashing it, because the key is the hash and S3 wants the length up front.
// An object that already exists is uploaded again, which refreshes its Last-Modified for the sweep.
func (s *S3) Put(ctx context.Context, r io.Reader) (string, int64, error) {
	tmp, hash, n, err := spool(ctx, "", "pkgyard-blob-*", r)
	if err != nil {
		return "", 0, err
	}

	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return "", 0, err
	}

	resp, err := s.do(ctx, http.MethodPut, s.key(hash), tmp, hash, n)
	if err != nil {
		return "", 0, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", 0, s3Error("put", hash, resp)
	}

	return hash, n, nil
}

// Open streams a blob, the body until ctx ends.
func (s *S3) Open(ctx context.Context, hash string) (io.ReadCloser, int64, error) {
	if !ValidHash(hash) {
		return nil, 0, fmt.Errorf("%w: bad hash %q", ErrNotFound, hash)
	}

	resp, err := s.do(ctx, http.MethodGet, s.key(hash), nil, awsapi.EmptySHA256, 0)
	if err != nil {
		return nil, 0, err
	}

	switch resp.StatusCode {
	case http.StatusOK:
		return resp.Body, resp.ContentLength, nil
	case http.StatusNotFound:
		_ = resp.Body.Close()

		return nil, 0, ErrNotFound
	default:
		defer func() { _ = resp.Body.Close() }()

		return nil, 0, s3Error("get", hash, resp)
	}
}

// OpenRange asks the object for length bytes from offset.
func (s *S3) OpenRange(ctx context.Context, hash string, offset, length int64) (io.ReadCloser, error) {
	if !ValidHash(hash) {
		return nil, fmt.Errorf("%w: bad hash %q", ErrNotFound, hash)
	}

	resp, err := s.sendWith(ctx, http.MethodGet, s.objectURL(s.key(hash)), nil, awsapi.EmptySHA256, 0,
		map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", offset, offset+length-1)})
	if err != nil {
		return nil, err
	}

	switch resp.StatusCode {
	case http.StatusPartialContent, http.StatusOK:
		if resp.StatusCode == http.StatusOK {
			// A store that ignored the range sends the whole object, the part is read out of it.
			if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
				_ = resp.Body.Close()

				return nil, err
			}
		}

		return limitedCloser{io.LimitReader(resp.Body, length), resp.Body}, nil
	case http.StatusNotFound:
		_ = resp.Body.Close()

		return nil, ErrNotFound
	default:
		defer func() { _ = resp.Body.Close() }()

		return nil, s3Error("get", hash, resp)
	}
}

// Stat asks with a HEAD.
func (s *S3) Stat(ctx context.Context, hash string) (Info, error) {
	if !ValidHash(hash) {
		return Info{}, ErrNotFound
	}

	ctx, cancel := context.WithTimeout(ctx, s3CallTimeout)
	defer cancel()

	resp, err := s.do(ctx, http.MethodHead, s.key(hash), nil, awsapi.EmptySHA256, 0)
	if err != nil {
		return Info{}, err
	}

	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		modified, err := http.ParseTime(resp.Header.Get("Last-Modified"))
		if err != nil {
			return Info{}, fmt.Errorf("s3: head %s: last modified: %w", hash, err)
		}

		return Info{Hash: hash, Size: resp.ContentLength, ModTime: modified}, nil
	case http.StatusNotFound:
		return Info{}, ErrNotFound
	default:
		return Info{}, fmt.Errorf("s3: head %s: %s", hash, resp.Status)
	}
}

// listPage is one answer of ListObjectsV2.
type listPage struct {
	Contents []struct {
		Key          string
		Size         int64
		LastModified time.Time
	}
	IsTruncated           bool
	NextContinuationToken string
}

// List pages through the objects under the prefix, a key of another shape is another tenant's of the bucket. S3
// lists keys in byte order, which the shard directory keeps the hash order.
func (s *S3) List(ctx context.Context, fn func(Info) error) error {
	token := ""
	for {
		q := url.Values{"list-type": {"2"}}
		if s.cfg.Prefix != "" {
			q.Set("prefix", s.cfg.Prefix)
		}

		if token != "" {
			q.Set("continuation-token", token)
		}

		u := s.objectURL("")
		u.RawQuery = q.Encode()

		page, err := s.listPage(ctx, u)
		if err != nil {
			return err
		}

		for _, o := range page.Contents {
			rest, ok := strings.CutPrefix(o.Key, s.cfg.Prefix)
			dir, hash, _ := strings.Cut(rest, "/")
			if !ok || !ValidHash(hash) || dir != hash[:2] {
				continue
			}

			if err := fn(Info{Hash: hash, Size: o.Size, ModTime: o.LastModified}); err != nil {
				return err
			}
		}

		if !page.IsTruncated || page.NextContinuationToken == "" {
			return nil
		}

		token = page.NextContinuationToken
	}
}

func (s *S3) listPage(ctx context.Context, u *url.URL) (*listPage, error) {
	ctx, cancel := context.WithTimeout(ctx, s3CallTimeout)
	defer cancel()

	resp, err := s.send(ctx, http.MethodGet, u, nil, awsapi.EmptySHA256, 0)
	if err != nil {
		return nil, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, s3Error("list", s.cfg.Prefix, resp)
	}

	var page listPage
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&page); err != nil {
		return nil, fmt.Errorf("s3: list: %w", err)
	}

	return &page, nil
}

// Delete removes a blob, a missing one included.
func (s *S3) Delete(ctx context.Context, hash string) error {
	if !ValidHash(hash) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, s3CallTimeout)
	defer cancel()

	resp, err := s.do(ctx, http.MethodDelete, s.key(hash), nil, awsapi.EmptySHA256, 0)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return s3Error("delete", hash, resp)
	}

	return nil
}

func s3Error(op, hash string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))

	return fmt.Errorf("s3: %s %s: %s: %s", op, hash, resp.Status, strings.TrimSpace(string(body)))
}

// PresignGet is a URL that reads the blob straight from the bucket, without credentials, until ttl passes.
func (s *S3) PresignGet(ctx context.Context, hash string, ttl time.Duration) (string, error) {
	creds, err := s.creds.Get(ctx)
	if err != nil {
		return "", err
	}

	return awsapi.Presign(http.MethodGet, s.objectURL(s.key(hash)), creds, s.cfg.Region, "s3", ttl, time.Now()), nil
}
