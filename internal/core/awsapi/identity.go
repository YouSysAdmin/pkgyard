package awsapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/digest"
	"github.com/yousysadmin/pkgyard/internal/core/limitio"
)

// CallerIdentityBody is the one request a node signs to prove who it is.
const CallerIdentityBody = "Action=GetCallerIdentity&Version=2011-06-15"

// ServerIDHeader names the pkgyard server a proof is meant for. It is signed, so a proof sent to one server is useless
// anywhere else, including any other service that accepts GetCallerIdentity proofs.
const ServerIDHeader = "X-Pkgyard-Server-Id"

// SignedRequest is a signed sts:GetCallerIdentity, not sent: the node hands it to the server,
// which sends it to STS and learns the node's identity from the answer. The node's keys never leave the node.
type SignedRequest struct {
	URL     string
	Body    []byte
	Headers map[string]string
}

// SignCallerIdentity signs the proof with the machine's credentials for serverID, the host the agent dials.
// region picks the regional STS endpoint, empty is the global one.
func SignCallerIdentity(ctx context.Context, p *Provider, region, serverID string) (*SignedRequest, error) {
	creds, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}

	signRegion := cmp.Or(region, "us-east-1")

	body := []byte(CallerIdentityBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint(STS, region), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	req.Header.Set(ServerIDHeader, serverID)
	Sign(req, creds, signRegion, STS.SigningName, digest.Hex(body), time.Now())

	out := &SignedRequest{URL: req.URL.String(), Body: body, Headers: map[string]string{}}
	for k := range req.Header {
		out.Headers[k] = req.Header.Get(k)
	}

	return out, nil
}

// CallerIdentity is who STS says signed a proof.
type CallerIdentity struct {
	Account string
	Arn     string
	UserID  string
}

// RoleName is the IAM role of an assumed role identity, arn:aws:sts::123456789012:assumed-role/web-asg/i-0abc gives
// web-asg. Other identities, users and root, have none.
func (c CallerIdentity) RoleName() (string, bool) {
	_, rest, ok := strings.Cut(c.Arn, ":assumed-role/")
	if !ok {
		return "", false
	}

	role, _, _ := strings.Cut(rest, "/")

	return role, role != ""
}

// InstanceID is the EC2 instance an assumed role identity is, from the session name EC2 gives an instance profile:
// arn:aws:sts::123456789012:assumed-role/web-asg/i-0abc12345 gives i-0abc12345. Any other session name has none.
func (c CallerIdentity) InstanceID() (string, bool) {
	_, rest, ok := strings.Cut(c.Arn, ":assumed-role/")
	if !ok {
		return "", false
	}

	_, session, _ := strings.Cut(rest, "/")

	return session, instanceID.MatchString(session)
}

var instanceID = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)

// stsHost is the endpoints a proof may be addressed to: the global and the regional STS endpoints of every partition.
// Anything else would let a node make the server call an address of its choosing.
// The middle label is a region (us-east-1, us-gov-west-1), never a service: sts.s3.amazonaws.com is a bucket.
var stsHost = regexp.MustCompile(`^sts(\.[a-z]{2}(-[a-z]+)+-[0-9]+)?\.amazonaws\.com(\.cn)?$`)

// signedHeaders are the headers of a proof forwarded to STS. The rest are dropped.
var signedHeaders = []string{"Authorization", "Content-Type", "X-Amz-Date", "X-Amz-Security-Token", "X-Amz-Content-Sha256", ServerIDHeader}

// VerifyCallerIdentity sends a node's proof to STS and returns whose it is.
// serverIDs are the names this server answers to, the proof must carry one of them, signed.
// endpoint, when set, replaces the STS address check, for a test STS.
func VerifyCallerIdentity(ctx context.Context, client *http.Client, p SignedRequest, serverIDs []string, endpoint string) (*CallerIdentity, error) {
	u, err := url.Parse(p.URL)
	if err != nil {
		return nil, fmt.Errorf("proof url: %w", err)
	}

	switch {
	case endpoint != "":
		if strings.TrimRight(p.URL, "/") != strings.TrimRight(endpoint, "/") {
			return nil, fmt.Errorf("the proof is addressed to %s, this server only checks with %s", p.URL, endpoint)
		}
	case u.Scheme != "https" || !stsHost.MatchString(u.Host) || (u.Path != "" && u.Path != "/") || u.RawQuery != "":
		return nil, fmt.Errorf("the proof is not addressed to AWS STS: %s", p.URL)
	}

	if string(p.Body) != CallerIdentityBody {
		return nil, errors.New("the proof is not a GetCallerIdentity request")
	}

	// One spelling per header. Two keys differing in case would let the value checked here and the value forwarded
	// to STS differ, map order deciding which, and a proof signed for another verifier pass.
	headers := make(map[string]string, len(p.Headers))
	for k, v := range p.Headers {
		ck := http.CanonicalHeaderKey(k)
		if _, dup := headers[ck]; dup {
			return nil, fmt.Errorf("the proof carries the header %s twice", ck)
		}

		headers[ck] = v
	}

	header := func(name string) string { return headers[http.CanonicalHeaderKey(name)] }

	id := header(ServerIDHeader)
	known := false
	for _, s := range serverIDs {
		known = known || strings.EqualFold(s, id)
	}

	if !known {
		return nil, fmt.Errorf("the proof names server %q, which is not one of this server's names", id)
	}

	if !signsHeader(header("Authorization"), ServerIDHeader) {
		return nil, errors.New("the proof does not sign the server name")
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(p.Body))
	if err != nil {
		return nil, err
	}

	for _, h := range signedHeaders {
		if v := header(h); v != "" {
			req.Header.Set(h, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("asking STS: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	data, err := limitio.ReadAll(resp.Body, 64<<10)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Code    string `xml:"Code"`
				Message string `xml:"Message"`
			} `xml:"Error"`
		}
		_ = xml.Unmarshal(data, &e)

		return nil, fmt.Errorf("STS refused the proof: %s %s", e.Error.Code, e.Error.Message)
	}

	var v struct {
		Result struct {
			Arn     string `xml:"Arn"`
			UserID  string `xml:"UserId"`
			Account string `xml:"Account"`
		} `xml:"GetCallerIdentityResult"`
	}
	if err := xml.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("STS answer: %w", err)
	}

	if v.Result.Account == "" || v.Result.Arn == "" {
		return nil, errors.New("STS answered without an identity")
	}

	return &CallerIdentity{Account: v.Result.Account, Arn: v.Result.Arn, UserID: v.Result.UserID}, nil
}

// signsHeader reports a SigV4 Authorization whose SignedHeaders list names header. A mention elsewhere,
// in the credential scope say, does not count: STS would accept the request with the header unsigned.
func signsHeader(authorization, header string) bool {
	scheme, params, ok := strings.Cut(authorization, " ")
	if !ok || scheme != "AWS4-HMAC-SHA256" {
		return false
	}

	for p := range strings.SplitSeq(params, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		if k != "SignedHeaders" {
			continue
		}

		for h := range strings.SplitSeq(v, ";") {
			if strings.EqualFold(h, header) {
				return true
			}
		}

		return false
	}

	return false
}
