package npm

import (
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
)

func split(t *testing.T, body string, limit int64, metaLimit int) (string, string, error) {
	t.Helper()
	s := newSplitSource(strings.NewReader(body), limit, metaLimit)
	data, err := io.ReadAll(s)

	return string(data), s.Meta.String(), err
}

// The tarball's base64 streams out of the body, the rest of the body stays as it was with the data emptied,
// and a "data" anywhere else is left where it is.
func TestSplitSource(t *testing.T) {
	tarball := base64.StdEncoding.EncodeToString([]byte("the tarball, \xff\xfe binary"))
	escaped := strings.ReplaceAll(tarball, "/", `\/`)
	body := `{"name":"x","versions":{"1.0.0":{"data":"kept","dist":{"data":["a"]}}},` +
		`"_attachments":{"x-1.0.0.tgz":{"content_type":"application/octet-stream","data":"` + escaped + `","length":24}}}`

	data, meta, err := split(t, body, 1<<20, 1<<20)
	if err != nil || data != tarball {
		t.Fatalf("data %q, %v", data, err)
	}

	want := strings.Replace(body, escaped, "", 1)
	if meta != want {
		t.Errorf("meta\n%s\nwant\n%s", meta, want)
	}

	two := `{"_attachments":{"a":{"data":"QQ=="},"b":{"data":"QQ=="}}}`
	if _, _, err := split(t, two, 1<<20, 1<<20); !errors.Is(err, errTwoAttachments) {
		t.Errorf("two tarballs: %v", err)
	}

	if _, _, err := split(t, `{"_attachments":{"a":{"data":"Q\nQ=="}}}`, 1<<20, 1<<20); !errors.Is(err, errBadData) {
		t.Errorf("an escape base64 never has: %v", err)
	}

	big := `{"readme":"` + strings.Repeat("r", 100) + `","_attachments":{"a":{"data":"QQ=="}}}`
	if _, _, err := split(t, big, 1<<20, 64); !errors.Is(err, errMetaTooLarge) {
		t.Errorf("a manifest past its limit: %v", err)
	}

	if _, _, err := split(t, `{"_attachments":{"a":{"data":"QQ`, 1<<20, 1<<20); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("a body cut short: %v", err)
	}

	if _, _, err := split(t, strings.Repeat("[", maxDepth+1), 1<<20, 1<<20); !errors.Is(err, errTooDeep) {
		t.Errorf("a body nested past maxDepth: %v", err)
	}

	if _, _, err := split(t, body, 50, 1<<20); !errors.Is(err, errBodyTooLarge) {
		t.Errorf("a body past its limit: %v", err)
	}
}
