package awsapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/digest"
)

// EmptySHA256 is the payload hash of a request without a body.
const EmptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// Credentials sign a request. Token is the session token of temporary credentials, empty for long lived keys.
type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	Token           string
	Expires         time.Time
}

// Sign adds the SigV4 headers for one service. payloadHash is the hex sha256 of the body, which for a content addressed
// S3 blob is the blob's own key, so a PUT never hashes twice.
func Sign(req *http.Request, c Credentials, region, service, payloadHash string, now time.Time) {
	t := now.UTC()
	amzDate := t.Format("20060102T150405Z")
	day := t.Format("20060102")

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if c.Token != "" {
		req.Header.Set("X-Amz-Security-Token", c.Token)
	}

	host := req.URL.Host
	if req.Host != "" {
		host = req.Host
	}

	// Canonical headers: host plus every x-amz-* and the ones a caller set that the services sign
	// (range, content-type, content-md5), and x-pkgyard-*, which binds a signed STS request to a pkgyard server.
	headers := map[string]string{"host": host}
	for k, v := range req.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-amz-") || strings.HasPrefix(lk, "x-pkgyard-") || lk == "range" || lk == "content-type" || lk == "content-md5" {
			headers[lk] = strings.TrimSpace(strings.Join(v, ","))
		}
	}

	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}

	slices.Sort(names)

	var canonHeaders strings.Builder
	for _, k := range names {
		canonHeaders.WriteString(k + ":" + headers[k] + "\n")
	}

	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{
		req.Method,
		canonicalPath(req.URL),
		canonicalQuery(req.URL.Query()),
		canonHeaders.String(),
		signed,
		payloadHash,
	}, "\n")

	scope := day + "/" + region + "/" + service + "/aws4_request"
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, digest.Hex([]byte(canonical))}, "\n")

	key := hmacSHA256([]byte("AWS4"+c.SecretAccessKey), day)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, service)
	key = hmacSHA256(key, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(key, toSign))

	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKeyID+"/"+scope+
		",SignedHeaders="+signed+",Signature="+sig)
}

// canonicalPath is the URI encoded path, each segment encoded once (slashes kept), every byte but the unreserved
// ones as SigV4 wants it. The request is sent with that same encoding, which net/url alone leaves looser (= + @ and
// the like stay as they are), so what is signed is what the service reads.
func canonicalPath(u *url.URL) string {
	if u.Path == "" {
		return "/"
	}

	p := escape(u.Path, true)
	if p != u.EscapedPath() {
		u.RawPath = p
	}

	return p
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	var parts []string
	for _, k := range keys {
		vals := q[k]
		slices.Sort(vals)
		for _, v := range vals {
			parts = append(parts, Escape(k)+"="+Escape(v))
		}
	}

	return strings.Join(parts, "&")
}

// Escape is RFC 3986 escaping: everything but unreserved characters.
func Escape(s string) string { return escape(s, false) }

// escape percent-encodes every byte of s but the unreserved ones, and but the slashes of a path with keepSlash.
func escape(s string, keepSlash bool) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' ||
			keepSlash && c == '/' {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
		}
	}

	return b.String()
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))

	return m.Sum(nil)
}

// Presign is a URL for method on u that works without credentials until expires passes, SigV4 in the query string
// with an unsigned payload, as S3 takes a presigned GET.
func Presign(method string, u *url.URL, c Credentials, region, service string, expires time.Duration, now time.Time) string {
	t := now.UTC()
	amzDate := t.Format("20060102T150405Z")
	day := t.Format("20060102")
	scope := day + "/" + region + "/" + service + "/aws4_request"

	q := u.Query()
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", c.AccessKeyID+"/"+scope)
	q.Set("X-Amz-Date", amzDate)
	q.Set("X-Amz-Expires", strconv.Itoa(int(expires.Seconds())))
	q.Set("X-Amz-SignedHeaders", "host")
	if c.Token != "" {
		q.Set("X-Amz-Security-Token", c.Token)
	}

	canonical := strings.Join([]string{
		method,
		canonicalPath(u),
		canonicalQuery(q),
		"host:" + u.Host + "\n",
		"host",
		"UNSIGNED-PAYLOAD",
	}, "\n")
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, digest.Hex([]byte(canonical))}, "\n")

	key := hmacSHA256([]byte("AWS4"+c.SecretAccessKey), day)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, service)
	key = hmacSHA256(key, "aws4_request")

	signed := *u
	signed.RawQuery = canonicalQuery(q) + "&X-Amz-Signature=" + hex.EncodeToString(hmacSHA256(key, toSign))

	return signed.String()
}
