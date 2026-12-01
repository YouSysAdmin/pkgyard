package awsapi

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The GET Object example from the AWS SigV4 documentation, signed with its published keys at its published time,
// must give its published signature.
func TestSignMatchesTheAWSExample(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	at, _ := time.Parse("20060102T150405Z", "20130524T000000Z")
	Sign(req, Credentials{AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}, "us-east-1", "s3", EmptySHA256, at)

	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request," +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date," +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("authorization\n got %s\nwant %s", got, want)
	}
}

// clearEnv removes every variable the chain reads, so a developer's own AWS setup cannot leak into a test.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_WEB_IDENTITY_TOKEN_FILE",
		"AWS_ROLE_ARN", "AWS_ROLE_SESSION_NAME", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_AUTHORIZATION_TOKEN",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_SSM",
		"AWS_ENDPOINT_URL_STS", "AWS_ENDPOINT_URL_SECRETS_MANAGER", "AWS_REGION", "AWS_DEFAULT_REGION",
		"AWS_EC2_METADATA_SERVICE_ENDPOINT", "AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE", "AWS_EC2_METADATA_DISABLED",
	} {
		t.Setenv(k, "")
	}
}

func TestIMDSCredentialsAreCached(t *testing.T) {
	clearEnv(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			_, _ = io.WriteString(w, "tok")
		case r.Header.Get("X-aws-ec2-metadata-token") != "tok":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			_, _ = io.WriteString(w, "pkgyard-node\n")
		case r.URL.Path == "/latest/meta-data/iam/security-credentials/pkgyard-node":
			calls.Add(1)
			_, _ = io.WriteString(w, `{"AccessKeyId":"ASIA1","SecretAccessKey":"s","Token":"t","Expiration":"2099-01-01T00:00:00Z"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	old := IMDSBase
	IMDSBase = srv.URL
	defer func() { IMDSBase = old }()

	p := &Provider{Client: srv.Client()}
	for range 2 {
		got, err := p.Get(t.Context())
		if err != nil || got.AccessKeyID != "ASIA1" || got.Token != "t" {
			t.Fatalf("creds = %+v, %v", got, err)
		}
	}

	if calls.Load() != 1 {
		t.Errorf("metadata asked %d times, want 1", calls.Load())
	}
}

// The metadata service named by AWS_EC2_METADATA_SERVICE_ENDPOINT is the one asked, and none is asked when
// AWS_EC2_METADATA_DISABLED says so. Credentials whose refresh fails are used until they expire.
func TestIMDSEndpointDisabledAndStale(t *testing.T) {
	clearEnv(t)
	var failing atomic.Bool
	expires := time.Now().Add(2 * time.Minute).UTC().Format(time.RFC3339)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case failing.Load():
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			_, _ = io.WriteString(w, "tok")
		case r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			_, _ = io.WriteString(w, "node\n")
		case r.URL.Path == "/latest/meta-data/iam/security-credentials/node":
			_, _ = io.WriteString(w, `{"AccessKeyId":"ASIA6","SecretAccessKey":"s","Token":"t","Expiration":"`+expires+`"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	old := IMDSBase
	IMDSBase = "http://127.0.0.1:1"
	defer func() { IMDSBase = old }()

	t.Setenv("AWS_EC2_METADATA_SERVICE_ENDPOINT", srv.URL+"/")
	p := &Provider{Client: srv.Client()}
	if got, err := p.Get(t.Context()); err != nil || got.AccessKeyID != "ASIA6" {
		t.Fatalf("from the endpoint named: %+v, %v", got, err)
	}

	// Inside the five minutes a refresh is tried, and its failure keeps the credentials still valid.
	failing.Store(true)
	if got, err := p.Get(t.Context()); err != nil || got.AccessKeyID != "ASIA6" {
		t.Errorf("a failed refresh before the expiry: %+v, %v", got, err)
	}

	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	if _, err := (&Provider{Client: srv.Client()}).Get(t.Context()); !errors.Is(err, errIMDSDisabled) {
		t.Errorf("disabled: %v", err)
	}

	t.Setenv("AWS_EC2_METADATA_DISABLED", "")
	t.Setenv("AWS_EC2_METADATA_SERVICE_ENDPOINT", "")
	t.Setenv("AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE", "IPv6")
	if got := imdsBase(); got != "http://[fd00:ec2::254]" {
		t.Errorf("IPv6 mode: %s", got)
	}
}

func TestContainerCredentials(t *testing.T) {
	clearEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/credentials/abc" || r.Header.Get("Authorization") != "secret-token" {
			w.WriteHeader(http.StatusForbidden)

			return
		}

		_, _ = io.WriteString(w, `{"AccessKeyId":"ASIAECS","SecretAccessKey":"s","Token":"t","Expiration":"2099-01-01T00:00:00Z"}`)
	}))
	defer srv.Close()

	tokenFile := filepath.Join(t.TempDir(), "token")
	_ = os.WriteFile(tokenFile, []byte("secret-token\n"), 0o600)
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", srv.URL+"/v2/credentials/abc")
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", tokenFile)

	got, err := (&Provider{Client: srv.Client()}).Get(t.Context())
	if err != nil || got.AccessKeyID != "ASIAECS" {
		t.Fatalf("creds = %+v, %v", got, err)
	}
}

func TestWebIdentityCredentials(t *testing.T) {
	clearEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("Action") != "AssumeRoleWithWebIdentity" || r.Form.Get("WebIdentityToken") != "jwt" ||
			r.Form.Get("RoleArn") != "arn:aws:iam::1:role/pkgyard" || r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		_, _ = io.WriteString(w, `<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Credentials>
<AccessKeyId>ASIAWEB</AccessKeyId><SecretAccessKey>s</SecretAccessKey><SessionToken>t</SessionToken>
<Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`)
	}))
	defer srv.Close()

	tokenFile := filepath.Join(t.TempDir(), "token")
	_ = os.WriteFile(tokenFile, []byte("jwt"), 0o600)
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", tokenFile)
	t.Setenv("AWS_ROLE_ARN", "arn:aws:iam::1:role/pkgyard")
	t.Setenv("AWS_ENDPOINT_URL_STS", srv.URL)

	got, err := (&Provider{Client: srv.Client()}).Get(t.Context())
	if err != nil || got.AccessKeyID != "ASIAWEB" || got.Token != "t" {
		t.Fatalf("creds = %+v, %v", got, err)
	}
}

func TestCallSignsDecodesAndRetriesThrottling(t *testing.T) {
	clearEnv(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if r.Header.Get("X-Amz-Target") != "AmazonSSM.GetParameter" || !strings.Contains(auth, "/eu-central-1/ssm/aws4_request") {
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"__type":"com.amazonaws#ThrottlingException","message":"Rate exceeded"}`)

			return
		}

		var in map[string]any
		_ = json.UnmarshalRead(r.Body, &in)
		_ = json.MarshalWrite(w, map[string]any{"Parameter": map[string]any{"Name": in["Name"], "Value": "v"}})
	}))
	defer srv.Close()

	t.Setenv("AWS_ENDPOINT_URL_SSM", srv.URL)
	c := &Client{Creds: &Provider{Static: Credentials{AccessKeyID: "AKIA", SecretAccessKey: "s"}}, HTTP: srv.Client()}

	var out struct{ Parameter struct{ Name, Value string } }
	if err := c.Call(t.Context(), SSM, "eu-central-1", "GetParameter", map[string]any{"Name": "/a"}, &out); err != nil {
		t.Fatal(err)
	}

	if out.Parameter.Name != "/a" || out.Parameter.Value != "v" || calls.Load() != 2 {
		t.Errorf("out = %+v after %d calls", out, calls.Load())
	}
}

func TestCallReturnsTheAPIError(t *testing.T) {
	clearEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"__type":"com.amazonaws.ssm#ParameterNotFound","message":"nope"}`)
	}))
	defer srv.Close()

	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	c := &Client{Creds: &Provider{Static: Credentials{AccessKeyID: "AKIA", SecretAccessKey: "s"}}, HTTP: srv.Client()}
	err := c.Call(t.Context(), SSM, "us-east-1", "GetParameter", map[string]any{}, nil)
	if !IsCode(err, "ParameterNotFound") {
		t.Fatalf("err = %v", err)
	}
}

// Every byte outside the unreserved set is percent encoded in the canonical path, and the request is sent so.
func TestCanonicalPathEncodesReserved(t *testing.T) {
	u, err := url.Parse("https://bucket.s3.amazonaws.com/env=prod/a+b@c/x y")
	if err != nil {
		t.Fatal(err)
	}

	const want = "/env%3Dprod/a%2Bb%40c/x%20y"
	if got := canonicalPath(u); got != want {
		t.Fatalf("canonical path = %s, want %s", got, want)
	}

	if u.EscapedPath() != want {
		t.Fatalf("sent as %s, signed as %s", u.EscapedPath(), want)
	}

	plain, _ := url.Parse("https://bucket.s3.amazonaws.com/ab/abcdef-1_2.~")
	if got := canonicalPath(plain); got != "/ab/abcdef-1_2.~" || plain.RawPath != "" {
		t.Fatalf("plain path = %s, raw %q", got, plain.RawPath)
	}
}

func TestSTSHost(t *testing.T) {
	for host, want := range map[string]bool{
		"sts.amazonaws.com": true, "sts.us-east-1.amazonaws.com": true, "sts.us-gov-west-1.amazonaws.com": true,
		"sts.cn-north-1.amazonaws.com.cn": true, "sts.s3.amazonaws.com": false, "sts.evil.amazonaws.com": false,
		"sts.amazonaws.com.evil.example": false,
	} {
		if stsHost.MatchString(host) != want {
			t.Errorf("%s: want %v", host, want)
		}
	}
}
