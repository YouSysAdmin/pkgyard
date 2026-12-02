package apiclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/certpool"
	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
	"github.com/yousysadmin/pkgyard/pkg"
)

// Client talks to one server.
type Client struct {
	Server string
	Token  string
	HTTP   *http.Client

	// Project is sent with every request, by id or name. Empty lets the server decide:
	// every project for an administrator, or a member's one project.
	Project string

	// saved marks a token read from the credentials file, whose refusal means a new login.
	saved bool

	// accepted is the body of the last answer when it was 202, a change left waiting.
	accepted []byte
}

// Accepted is the body of the last answer when the server took the change to make later, 202, nil otherwise.
func (c *Client) Accepted() []byte { return c.accepted }

// ProjectHeader names the project a request acts in.
const ProjectHeader = "X-Pkgyard-Project"

// ServiceTokenPrefix starts the token of a project's service account.
const ServiceTokenPrefix = "pkgyard_sa_"

// serviceProject is the one project a service account works in, so CI needs no PKGYARD_PROJECT.
func (c *Client) serviceProject() (string, error) {
	var out struct {
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
	}
	if err := c.Do(context.Background(), http.MethodGet, "/api/v1/projects", nil, &out); err != nil {
		return "", fmt.Errorf("finding the service account's project: %w", err)
	}

	if len(out.Projects) != 1 {
		return "", fmt.Errorf("a service account works in one project, the server lists %d", len(out.Projects))
	}

	return out.Projects[0].ID, nil
}

// userAgent names the CLI and the machine it runs on, which is what the console's session list shows for it.
var userAgent = func() string {
	host, _ := os.Hostname()

	return "pkgyard-cli/" + pkg.Version + " (" + host + ")"
}()

// New builds a client with a token. PKGYARD_CA_FILE adds a CA to the system roots, the PkgYard CA from /pki/ca.pem
// for a server in server.tls.mode self.
func New(server, token string) *Client {
	hc := &http.Client{}
	if t := caTransport(); t != nil {
		hc.Transport = t
	}

	return &Client{Server: strings.TrimRight(server, "/"), Token: token, HTTP: hc}
}

// caTransport trusts PKGYARD_CA_FILE beside the system roots. A file that cannot be read is reported once and left out,
// the request then fails on the certificate and says so.
func caTransport() http.RoundTripper {
	path := os.Getenv("PKGYARD_CA_FILE")
	if path == "" {
		return nil
	}

	pool, err := certpool.FromFile(path, true)
	if err != nil {
		fmt.Fprintf(os.Stderr, "PKGYARD_CA_FILE: %v\n", err)

		return nil
	}

	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}

	return t
}

// Do sends a request with a JSON body and decodes a JSON answer into out.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	contentType := ""
	switch v := in.(type) {
	case nil:
	case []byte:
		body = bytes.NewReader(v)
		contentType = "application/octet-stream"
	default:
		// Numbers go out as written, a float 20.0 stays one, see jsonnum.
		data, err := jsonnum.Marshal(v)
		if err != nil {
			return err
		}

		body = bytes.NewReader(data)
		contentType = "application/json"
	}

	return c.do(ctx, method, path, body, contentType, out)
}

// DoRaw sends an arbitrary body with a content type: an upload, which may take UploadTimeout over a slow link.
func (c *Client) DoRaw(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, UploadTimeout)
		defer cancel()
	}

	return c.do(ctx, method, path, body, contentType, out)
}

// RequestTimeout bounds a request whose context sets no deadline, UploadTimeout an upload.
const (
	RequestTimeout = 2 * time.Minute
	UploadTimeout  = 15 * time.Minute
)

// Text fetches a path and returns the body as is, for endpoints that answer plain text or an archive rather than JSON.
func (c *Client) Text(ctx context.Context, path string) ([]byte, error) {
	var raw rawBody
	if err := c.do(ctx, http.MethodGet, path, nil, "", &raw); err != nil {
		return nil, err
	}

	return raw.data, nil
}

// rawBody is the out value that makes do keep the bytes.
type rawBody struct{ data []byte }

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	c.accepted = nil
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, RequestTimeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, body)
	if err != nil {
		return err
	}

	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if c.Project != "" {
		req.Header.Set(ProjectHeader, c.Project)
	}

	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	data, err := limitio.ReadAll(resp.Body, 64<<20)
	if err != nil {
		return err
	}

	if resp.StatusCode == http.StatusAccepted {
		c.accepted = data
	}

	if resp.StatusCode == http.StatusUnauthorized && c.saved {
		msg := fmt.Sprintf("the token for %s was refused, it expired or was revoked, run pkgyard login again", c.Server)

		return &APIError{Status: resp.StatusCode, Method: method, Path: path, Message: msg, Body: data}
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{Status: resp.StatusCode, Method: method, Path: path, Message: strings.TrimSpace(string(data)), Body: data}
		var env struct {
			Error  string           `json:"error"`
			Code   string           `json:"code"`
			Fields []map[string]any `json:"fields"`
		}
		if jsonnum.Unmarshal(data, &env) == nil && env.Error != "" {
			apiErr.Message, apiErr.Fields, apiErr.Code = env.Error, env.Fields, env.Code
		}

		return apiErr
	}

	if out == nil || len(data) == 0 {
		return nil
	}

	if raw, ok := out.(*rawBody); ok {
		raw.data = data

		return nil
	}

	return jsonnum.Unmarshal(data, out)
}

// Query builds a path with query parameters, skipping empty values.
func Query(path string, kv ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			q.Set(kv[i], kv[i+1])
		}
	}

	if len(q) == 0 {
		return path
	}

	return path + "?" + q.Encode()
}
