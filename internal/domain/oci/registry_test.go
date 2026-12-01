package oci

import "testing"

func TestParsePath(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Path
		ok   bool
	}{
		{"acme/images/team/app/manifests/1.0", Path{Name: "acme/images/team/app", Project: "acme", Repo: "images",
			Image: "team/app", Kind: KindManifest, Ref: "1.0"}, true},
		{"acme/images/manifests/latest", Path{Name: "acme/images", Project: "acme", Repo: "images", Kind: KindManifest,
			Ref: "latest"}, true},
		{"acme/images/app/blobs/uploads", Path{Name: "acme/images/app", Project: "acme", Repo: "images", Image: "app",
			Kind: KindUpload}, true},
		{"acme/images/app/blobs/uploads/0193", Path{Name: "acme/images/app", Project: "acme", Repo: "images",
			Image: "app", Kind: KindUpload, Ref: "0193"}, true},
		{"acme/images/app/blobs/sha256:ab", Path{Name: "acme/images/app", Project: "acme", Repo: "images", Image: "app",
			Kind: KindBlob, Ref: "sha256:ab"}, true},
		{"acme/images/app/tags/list", Path{Name: "acme/images/app", Project: "acme", Repo: "images", Image: "app",
			Kind: KindTags}, true},
		{"acme/images/blobs/x/manifests/1", Path{Name: "acme/images/blobs/x", Project: "acme", Repo: "images",
			Image: "blobs/x", Kind: KindManifest, Ref: "1"}, true},
		{"acme/manifests/1", Path{}, false},
		{"acme/Images/app/manifests/1", Path{}, false},
		{"acme/images/../app/manifests/1", Path{}, false},
		{"acme/images/app/manifests/a/b", Path{}, false},
		{"_catalog", Path{}, false},
	} {
		got, ok := ParsePath(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("%s: %+v %v, want %+v %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
