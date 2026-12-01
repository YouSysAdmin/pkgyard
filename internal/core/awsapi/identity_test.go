package awsapi

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeSTS answers GetCallerIdentity for a proof that signs the server id header, as STS checks the signature.
func fakeSTS(t *testing.T) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		auth := r.Header.Get("Authorization")
		if string(body) != CallerIdentityBody || !strings.Contains(auth, "x-pkgyard-server-id") || !strings.Contains(auth, "/sts/aws4_request") {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `<ErrorResponse><Error><Code>SignatureDoesNotMatch</Code><Message>bad</Message></Error></ErrorResponse>`)

			return
		}

		_, _ = io.WriteString(w, `<GetCallerIdentityResponse><GetCallerIdentityResult>
<Arn>arn:aws:sts::123456789012:assumed-role/web-asg/i-0abc</Arn><UserId>AROA:i-0abc</UserId><Account>123456789012</Account>
</GetCallerIdentityResult></GetCallerIdentityResponse>`)
	}))
}

func TestCallerIdentityRoundTrip(t *testing.T) {
	clearEnv(t)
	sts := fakeSTS(t)
	defer sts.Close()

	t.Setenv("AWS_ENDPOINT_URL_STS", sts.URL)
	p := &Provider{Static: Credentials{AccessKeyID: "ASIA", SecretAccessKey: "s", Token: "t"}}
	proof, err := SignCallerIdentity(t.Context(), p, "eu-central-1", "pkgyard.example.com")
	if err != nil {
		t.Fatal(err)
	}

	if proof.Headers[ServerIDHeader] != "pkgyard.example.com" || proof.Headers["X-Amz-Security-Token"] != "t" {
		t.Fatalf("headers = %v", proof.Headers)
	}

	id, err := VerifyCallerIdentity(t.Context(), sts.Client(), *proof, []string{"pkgyard.example.com"}, sts.URL)
	if err != nil {
		t.Fatal(err)
	}

	role, ok := id.RoleName()
	if id.Account != "123456789012" || !ok || role != "web-asg" {
		t.Fatalf("identity %+v role %q", id, role)
	}
}

func TestCallerIdentityRefusals(t *testing.T) {
	clearEnv(t)
	sts := fakeSTS(t)
	defer sts.Close()

	t.Setenv("AWS_ENDPOINT_URL_STS", sts.URL)
	p := &Provider{Static: Credentials{AccessKeyID: "ASIA", SecretAccessKey: "s"}}
	good, _ := SignCallerIdentity(t.Context(), p, "", "pkgyard.example.com")

	for name, c := range map[string]struct {
		mutate   func(r *SignedRequest)
		ids      []string
		endpoint string
		want     string
	}{
		"another server's proof": {func(*SignedRequest) {}, []string{"other.example.com"}, sts.URL, "not one of this server's names"},
		"not GetCallerIdentity":  {func(r *SignedRequest) { r.Body = []byte("Action=AssumeRole") }, []string{"pkgyard.example.com"}, sts.URL, "not a GetCallerIdentity"},
		"a host of its choosing": {func(r *SignedRequest) { r.URL = "https://evil.example.com/" }, []string{"pkgyard.example.com"}, "", "not addressed to AWS STS"},
		"plain http to sts":      {func(r *SignedRequest) { r.URL = "http://sts.amazonaws.com/" }, []string{"pkgyard.example.com"}, "", "not addressed to AWS STS"},
		"server id not signed": {func(r *SignedRequest) {
			r.Headers["Authorization"] = strings.ReplaceAll(r.Headers["Authorization"], "x-pkgyard-server-id", "x-other")
		}, []string{"pkgyard.example.com"}, sts.URL, "does not sign the server name"},
		"server id named outside SignedHeaders": {func(r *SignedRequest) {
			a := strings.ReplaceAll(r.Headers["Authorization"], "x-pkgyard-server-id", "x-other")
			r.Headers["Authorization"] = strings.Replace(a, "Credential=", "Credential=x-pkgyard-server-id/", 1)
		}, []string{"pkgyard.example.com"}, sts.URL, "does not sign the server name"},
		"a header twice in two spellings": {func(r *SignedRequest) {
			r.Headers["x-pkgyard-server-id"] = "pkgyard.example.com"
		}, []string{"pkgyard.example.com"}, sts.URL, "twice"},
	} {
		proof := *good
		proof.Headers = map[string]string{}
		maps.Copy(proof.Headers, good.Headers)

		c.mutate(&proof)
		_, err := VerifyCallerIdentity(t.Context(), sts.Client(), proof, c.ids, c.endpoint)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}

	for _, host := range []string{"sts.amazonaws.com", "sts.eu-central-1.amazonaws.com", "sts.cn-north-1.amazonaws.com.cn"} {
		if !stsHost.MatchString(host) {
			t.Errorf("%s should be accepted", host)
		}
	}

	for _, host := range []string{"sts.amazonaws.com.evil.com", "evilsts.amazonaws.com", "sts.amazonaws.com:8443"} {
		if stsHost.MatchString(host) {
			t.Errorf("%s should be refused", host)
		}
	}
}

func TestRoleName(t *testing.T) {
	for arn, want := range map[string]string{
		"arn:aws:sts::123456789012:assumed-role/web-asg/i-0abc": "web-asg",
		"arn:aws:iam::123456789012:user/alice":                  "",
		"arn:aws:iam::123456789012:root":                        "",
	} {
		got, _ := CallerIdentity{Arn: arn}.RoleName()
		if got != want {
			t.Errorf("%s = %q, want %q", arn, got, want)
		}
	}
}
