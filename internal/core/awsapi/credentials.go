package awsapi

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/netproxy"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// Endpoints of the metadata services, replaceable in tests.
var (
	IMDSBase = "http://169.254.169.254"
	ECSBase  = "http://169.254.170.2"
)

// imdsIPv6 is the instance metadata service of an instance reached over IPv6.
const imdsIPv6 = "http://[fd00:ec2::254]"

// imdsBase is the instance metadata service to ask, as the SDKs pick it: AWS_EC2_METADATA_SERVICE_ENDPOINT, then
// the IPv6 address with AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE=IPv6, then the IPv4 one.
func imdsBase() string {
	if e := os.Getenv("AWS_EC2_METADATA_SERVICE_ENDPOINT"); e != "" {
		return strings.TrimSuffix(e, "/")
	}

	if strings.EqualFold(os.Getenv("AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE"), "ipv6") {
		return imdsIPv6
	}

	return IMDSBase
}

// imdsDisabled reports AWS_EC2_METADATA_DISABLED, which keeps the instance metadata service from being asked.
func imdsDisabled() bool {
	return strings.EqualFold(os.Getenv("AWS_EC2_METADATA_DISABLED"), "true")
}

// errIMDSDisabled is the instance metadata service turned off by AWS_EC2_METADATA_DISABLED.
var errIMDSDisabled = errors.New("the instance metadata service is disabled by AWS_EC2_METADATA_DISABLED")

// Provider resolves credentials the way the AWS SDKs do, in this order: keys given in config, the AWS_ACCESS_KEY_ID
// environment, a web identity token (EKS service accounts), the ECS container endpoint, and the EC2 instance metadata
// service (IMDSv2 alone, never the tokenless v1). Temporary credentials are cached until five minutes before they
// expire, and kept until they do expire when a refresh fails.
type Provider struct {
	Static Credentials
	Client *http.Client

	mu     sync.Mutex
	cached Credentials
}

// Get returns credentials to sign with.
func (p *Provider) Get(ctx context.Context) (Credentials, error) {
	if p.Static.AccessKeyID != "" {
		return p.Static, nil
	}

	if id := os.Getenv("AWS_ACCESS_KEY_ID"); id != "" {
		return Credentials{AccessKeyID: id, SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"), Token: os.Getenv("AWS_SESSION_TOKEN")}, nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cached.AccessKeyID != "" && time.Until(p.cached.Expires) > 5*time.Minute {
		return p.cached, nil
	}

	client := p.Client
	if client == nil {
		client = netproxy.Client(30 * time.Second)
	}

	var creds Credentials
	var err error
	switch {
	case os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE") != "" && os.Getenv("AWS_ROLE_ARN") != "":
		creds, err = fromWebIdentity(ctx, client)
	case os.Getenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI") != "" || os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI") != "":
		creds, err = fromContainer(ctx, client)
	default:
		creds, err = fromIMDS(ctx, client)
	}

	if err != nil {
		// A refresh that fails ahead of the expiry keeps signing with what still works.
		if p.cached.AccessKeyID != "" && time.Now().Before(p.cached.Expires) {
			return p.cached, nil
		}

		return Credentials{}, fmt.Errorf("no AWS credentials: none configured, none in the environment, and %w", err)
	}

	p.cached = creds

	return creds, nil
}

// metadataCredentials is the JSON the instance and container endpoints answer with.
type metadataCredentials struct {
	AccessKeyID     string    `json:"AccessKeyId"`
	SecretAccessKey string    `json:"SecretAccessKey"`
	Token           string    `json:"Token"`
	Expiration      time.Time `json:"Expiration"`
}

func (m metadataCredentials) creds() Credentials {
	return Credentials{AccessKeyID: m.AccessKeyID, SecretAccessKey: m.SecretAccessKey, Token: m.Token, Expires: m.Expiration}
}

func fromIMDS(ctx context.Context, client *http.Client) (Credentials, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	token, err := imdsToken(ctx, client)
	if err != nil {
		return Credentials{}, fmt.Errorf("the instance metadata service: %w", err)
	}

	role, err := IMDSGet(ctx, client, token, "/latest/meta-data/iam/security-credentials/")
	if err != nil {
		return Credentials{}, fmt.Errorf("the instance metadata service: %w", err)
	}

	name, _, _ := strings.Cut(strings.TrimSpace(role), "\n")
	data, err := IMDSGet(ctx, client, token, "/latest/meta-data/iam/security-credentials/"+name)
	if err != nil {
		return Credentials{}, fmt.Errorf("the instance metadata service: %w", err)
	}

	var v metadataCredentials
	if err := jsonnum.Unmarshal([]byte(data), &v); err != nil {
		return Credentials{}, err
	}

	return v.creds(), nil
}

func imdsToken(ctx context.Context, client *http.Client) (string, error) {
	if imdsDisabled() {
		return "", errIMDSDisabled
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, imdsBase()+"/latest/api/token", nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "21600")

	return readOK(client, req)
}

// IMDSGet reads one metadata path with an IMDSv2 token, or fetches a token first when token is empty.
func IMDSGet(ctx context.Context, client *http.Client, token, path string) (string, error) {
	if token == "" {
		var err error
		if token, err = imdsToken(ctx, client); err != nil {
			return "", err
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imdsBase()+path, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("X-aws-ec2-metadata-token", token)

	return readOK(client, req)
}

// fromContainer reads the ECS task role, or anything that speaks the same endpoint
// (EKS Pod Identity uses the full URI form).
func fromContainer(ctx context.Context, client *http.Client) (Credentials, error) {
	target := os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI")
	if rel := os.Getenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI"); rel != "" {
		target = ECSBase + rel
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Credentials{}, err
	}

	token := os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN")
	if file := os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return Credentials{}, fmt.Errorf("the container credentials token: %w", err)
		}

		token = strings.TrimSpace(string(data))
	}

	if token != "" {
		req.Header.Set("Authorization", token)
	}

	data, err := readOK(client, req)
	if err != nil {
		return Credentials{}, fmt.Errorf("the container credentials endpoint: %w", err)
	}

	var v metadataCredentials
	if err := jsonnum.Unmarshal([]byte(data), &v); err != nil {
		return Credentials{}, err
	}

	return v.creds(), nil
}

// fromWebIdentity trades the projected service account token for role credentials.
// AssumeRoleWithWebIdentity is not signed, the token is the proof.
func fromWebIdentity(ctx context.Context, client *http.Client) (Credentials, error) {
	token, err := os.ReadFile(os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE"))
	if err != nil {
		return Credentials{}, fmt.Errorf("the web identity token: %w", err)
	}

	session := cmp.Or(os.Getenv("AWS_ROLE_SESSION_NAME"), "pkgyard")

	q := url.Values{
		"Action":           {"AssumeRoleWithWebIdentity"},
		"Version":          {"2011-06-15"},
		"RoleArn":          {os.Getenv("AWS_ROLE_ARN")},
		"RoleSessionName":  {session},
		"WebIdentityToken": {strings.TrimSpace(string(token))},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint(STS, envRegion()), strings.NewReader(q.Encode()))
	if err != nil {
		return Credentials{}, err
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	data, err := readOK(client, req)
	if err != nil {
		return Credentials{}, fmt.Errorf("AssumeRoleWithWebIdentity: %w", err)
	}

	var v struct {
		Result struct {
			Credentials struct {
				AccessKeyID     string    `xml:"AccessKeyId"`
				SecretAccessKey string    `xml:"SecretAccessKey"`
				SessionToken    string    `xml:"SessionToken"`
				Expiration      time.Time `xml:"Expiration"`
			} `xml:"Credentials"`
		} `xml:"AssumeRoleWithWebIdentityResult"`
	}
	if err := xml.Unmarshal([]byte(data), &v); err != nil {
		return Credentials{}, fmt.Errorf("AssumeRoleWithWebIdentity: %w", err)
	}

	c := v.Result.Credentials
	if c.AccessKeyID == "" {
		return Credentials{}, errors.New("AssumeRoleWithWebIdentity answered without credentials")
	}

	return Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, Token: c.SessionToken, Expires: c.Expiration}, nil
}

func readOK(client *http.Client, req *http.Request) (string, error) {
	data, err := netproxy.ReadOK(client, req, 1<<20)

	return string(data), err
}
