package awsapi

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/digest"
	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/core/netproxy"
	"github.com/yousysadmin/pkgyard/internal/core/retry"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// Service names one AWS API for signing and addressing.
type Service struct {
	// SigningName is the service in the credential scope.
	SigningName string

	// Host is the endpoint prefix, "ssm" in ssm.<region>.amazonaws.com.
	Host string

	// EnvName is the suffix of AWS_ENDPOINT_URL_<name>, the variable the SDKs read to point one service elsewhere.
	EnvName string

	// TargetPrefix starts the X-Amz-Target header of a JSON call.
	TargetPrefix string
}

// The services pkgyard calls.
var (
	SSM            = Service{SigningName: "ssm", Host: "ssm", EnvName: "SSM", TargetPrefix: "AmazonSSM"}
	SecretsManager = Service{SigningName: "secretsmanager", Host: "secretsmanager", EnvName: "SECRETS_MANAGER", TargetPrefix: "secretsmanager"}
	STS            = Service{SigningName: "sts", Host: "sts", EnvName: "STS"}
)

// Endpoint is the base URL of a service in a region: AWS_ENDPOINT_URL_<SERVICE>, then AWS_ENDPOINT_URL,
// then AWS itself. The two variables are the ones the SDKs honour, so a test store or a VPC endpoint
// is configured the same way for pkgyard as for them.
func Endpoint(s Service, region string) string {
	if v := os.Getenv("AWS_ENDPOINT_URL_" + s.EnvName); v != "" {
		return strings.TrimRight(v, "/") + "/"
	}

	if v := os.Getenv("AWS_ENDPOINT_URL"); v != "" {
		return strings.TrimRight(v, "/") + "/"
	}

	if region == "" {
		return "https://" + s.Host + ".amazonaws.com/"
	}

	return "https://" + s.Host + "." + region + ".amazonaws.com/"
}

func envRegion() string {
	if r := os.Getenv("AWS_REGION"); r != "" {
		return r
	}

	return os.Getenv("AWS_DEFAULT_REGION")
}

// Region is the region to call when a caller named none: the environment, then hint (a fact the caller knows),
// then the instance metadata service. Empty when none of them answers.
func Region(ctx context.Context, client *http.Client, hint string) string {
	if r := envRegion(); r != "" {
		return r
	}

	if hint != "" {
		return hint
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	r, err := IMDSGet(ctx, client, "", "/latest/meta-data/placement/region")
	if err != nil {
		return ""
	}

	return strings.TrimSpace(r)
}

// APIError is an error answer of a JSON API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s (%d)", e.Code, e.Status)
	}

	return e.Code + ": " + e.Message
}

// IsCode reports whether err is an API error with that code.
func IsCode(err error, code string) bool {
	ae, ok := errors.AsType[*APIError](err)

	return ok && ae.Code == code
}

// Client calls the JSON 1.1 APIs.
type Client struct {
	Creds *Provider
	HTTP  *http.Client
}

// NewClient builds a client with the default credential chain.
func NewClient() *Client {
	hc := netproxy.Client(30 * time.Second)

	return &Client{Creds: &Provider{Client: hc}, HTTP: hc}
}

// retries bounds the attempts on throttling and server errors, which an API answers under load
// and a retry with backoff gets through.
const retries = 4

// Call sends one JSON action, "GetParametersByPath" for SSM, and decodes the answer into out.
func (c *Client) Call(ctx context.Context, s Service, region, action string, in, out any) error {
	body, err := jsonnum.Marshal(in)
	if err != nil {
		return err
	}

	var lastErr error
	for attempt := range retries {
		if attempt > 0 {
			if !retry.Sleep(ctx, time.Duration(200<<attempt)*time.Millisecond) {
				return ctx.Err()
			}
		}

		lastErr = c.once(ctx, s, region, action, body, out)
		if !retryable(lastErr) {
			return lastErr
		}
	}

	return lastErr
}

func retryable(err error) bool {
	ae, ok := errors.AsType[*APIError](err)
	if !ok {
		return false
	}

	return ae.Status == http.StatusTooManyRequests || ae.Status >= 500 ||
		strings.Contains(ae.Code, "Throttl") || ae.Code == "TooManyUpdates"
}

func (c *Client) once(ctx context.Context, s Service, region, action string, body []byte, out any) error {
	creds, err := c.Creds.Get(ctx)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint(s, region), bytes.NewReader(body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", s.TargetPrefix+"."+action)
	Sign(req, creds, region, s.SigningName, digest.Hex(body), time.Now())

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	data, err := limitio.ReadAll(resp.Body, 32<<20)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		var e struct {
			Type     string `json:"__type"`
			Message  string `json:"message"`
			MessageU string `json:"Message"`
		}
		_ = jsonnum.Unmarshal(data, &e)
		code := e.Type
		if _, after, ok := strings.CutLast(code, "#"); ok {
			code = after
		}

		code = cmp.Or(code, resp.Status)

		msg := cmp.Or(e.Message, e.MessageU)

		return &APIError{Status: resp.StatusCode, Code: code, Message: msg}
	}

	if out == nil {
		return nil
	}

	return jsonnum.Unmarshal(data, out)
}

// Pages calls a paged action until the service hands out no further NextToken: in is sent each time with the token
// of the page before, and page gets every answer, with next the token it carries. An error from page ends the walk.
func Pages[T any](ctx context.Context, c *Client, s Service, region, action string, in map[string]any, page func(out *T) (next string, err error)) error {
	for {
		var out T
		if err := c.Call(ctx, s, region, action, in, &out); err != nil {
			return err
		}

		next, err := page(&out)
		if err != nil || next == "" {
			return err
		}

		in["NextToken"] = next
	}
}
