package mirror

import (
	"testing"

	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

func TestResignOf(t *testing.T) {
	for _, tc := range []struct {
		format, url, path string
		kind              resignKind
		upstream          string
	}{
		{"apt", "https://up/r/a/kit/apt", "dists/trixie/InRelease", aptInRelease, "dists/trixie/InRelease"},
		{"apt", "https://up/r/a/kit/apt", "dists/trixie/Release.gpg", aptReleaseSig, "dists/trixie/Release.gpg"},
		{"apt", "https://up/r/a/kit/apt", "dists/trixie/Release", notResigned, ""},
		{"apt", "https://up/r/a/kit/apt", "pool/main/h/hello.deb", notResigned, ""},
		{"rpm", "https://up/r/a/kit/rpm", "el9/x86_64/repodata/repomd.xml.asc", rpmRepomdSig, "el9/x86_64/repodata/repomd.xml.asc"},
		{"rpm", "https://up/r/a/kit/rpm", "el9/x86_64/repodata/repomd.xml", notResigned, ""},
		{"arch", "https://up/r/a/kit/arch", "x86_64/mine.db", archDB, "x86_64/kit.db"},
		{"arch", "https://up/r/a/kit/arch", "x86_64/mine.files.tar.gz.sig", archDBSig, "x86_64/kit.files.tar.gz.sig"},
		{"arch", "https://up/r/a/kit/arch", "x86_64/kit.db", notResigned, ""},
		{"arch", "https://up/r/a/kit/arch", "x86_64/hello-1-1-any.pkg.tar.zst.sig", archPackageSig, "x86_64/hello-1-1-any.pkg.tar.zst.sig"},
		{"arch", "https://up/r/a/kit/arch", "x86_64/hello-1-1-any.pkg.tar.zst", notResigned, ""},
		{"arch", "https://repo.example.com/myrepo", "x86_64/mine.db", archDB, "x86_64/myrepo.db"},
		{"apk", "https://up/r/a/kit/apk", "v3.20/main/x86_64/APKINDEX.tar.gz", apkIndex, "v3.20/main/x86_64/APKINDEX.tar.gz"},
		{"apk", "https://up/r/a/kit/apk", "v3.20/main/x86_64/hello-1.0-r0.apk", notResigned, ""},
	} {
		up := &mirrormodel.Upstream{Format: tc.format, URL: tc.url, Resign: true}
		kind, upstream := resignOf(up, tc.path, "mine")
		if kind != tc.kind || upstream != tc.upstream {
			t.Errorf("resignOf(%s, %s) = %d %q, want %d %q", tc.format, tc.path, kind, upstream, tc.kind, tc.upstream)
		}
	}

	if Resigned(&mirrormodel.Upstream{Format: "apt", URL: "https://up/apt"}, "dists/trixie/InRelease", "mine") {
		t.Error("a mirror that does not sign again answers its InRelease itself")
	}
}
