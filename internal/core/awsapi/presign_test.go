package awsapi

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// The example of the S3 documentation, "Authenticating Requests: Using Query Parameters", its signature as AWS gives
// it.
func TestPresignMatchesTheAWSExample(t *testing.T) {
	u, _ := url.Parse("https://examplebucket.s3.amazonaws.com/test.txt")
	c := Credentials{AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	got := Presign("GET", u, c, "us-east-1", "s3", 86400*time.Second, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))

	const want = "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if !strings.HasSuffix(got, "&X-Amz-Signature="+want) {
		t.Fatalf("presigned:\n%s\nwant signature %s", got, want)
	}

	if !strings.Contains(got, "X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request") {
		t.Errorf("credential: %s", got)
	}
}
