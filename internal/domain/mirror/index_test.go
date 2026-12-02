package mirror

import "testing"

func TestReleaseHashes(t *testing.T) {
	release := []byte(`Origin: Debian
Acquire-By-Hash: yes
MD5Sum:
 0123456789abcdef0123456789abcdef 100 main/binary-amd64/Packages.xz
SHA256:
 e47400c6177546a20b9afaf3f86f1f105ea4d7bd9eee81d08b515a5fecde0013 100 main/binary-amd64/Packages.xz
 aa00000000000000000000000000000000000000000000000000000000000000 50 main/i18n/Translation-en.xz
-----BEGIN PGP SIGNATURE-----
`)
	sha := releaseHashes(release, "SHA256")
	if len(sha) != 2 || sha["main/binary-amd64/Packages.xz"][:8] != "e47400c6" {
		t.Errorf("SHA256 = %v", sha)
	}

	if md5 := releaseHashes(release, "MD5Sum"); md5["main/binary-amd64/Packages.xz"] != "0123456789abcdef0123456789abcdef" {
		t.Errorf("MD5Sum = %v", md5)
	}

	if none := releaseHashes(release, "SHA512"); len(none) != 0 {
		t.Errorf("SHA512 = %v", none)
	}
}

func TestKindOf(t *testing.T) {
	for _, tc := range []struct {
		format, path string
		immutable    bool
		want         string
	}{
		{"apt", "pool/main/h/hello/hello_2.10-3_amd64.deb", true, "package"},
		{"apt", "dists/trixie/main/binary-amd64/by-hash/SHA256/e474", true, "index"},
		{"apt", "dists/trixie/InRelease", false, "index"},
		{"rpm", "9/BaseOS/x86_64/os/repodata/abc-primary.xml.gz", true, "index"},
		{"rpm", "9/BaseOS/x86_64/os/Packages/b/bash-5.1.8-9.el9.x86_64.rpm", true, "package"},
		{"apk", "v3.20/main/x86_64/busybox-1.36.1-r29.apk", true, "package"},
	} {
		if got := KindOf(tc.format, tc.path, tc.immutable); got != tc.want {
			t.Errorf("KindOf(%s, %s) = %s, want %s", tc.format, tc.path, got, tc.want)
		}
	}
}

func TestByHashOf(t *testing.T) {
	for _, tc := range []struct {
		path, root, sub string
		ok              bool
	}{
		{"dists/trixie/main/binary-amd64/by-hash/SHA256/e474", "dists/trixie/", "main/binary-amd64", true},
		{"debian/dists/trixie/main/i18n/by-hash/SHA512/aa", "debian/dists/trixie/", "main/i18n", true},
		{"dists/by-hash/SHA256/e474", "", "", false},
		{"x/dists/by-hash/SHA256/e474", "", "", false},
		{"dists/trixie/by-hash/SHA256/e474", "", "", false},
		{"pool/by-hash/SHA256/e474", "", "", false},
		{"dists/trixie/main/by-hash/SHA256", "", "", false},
	} {
		root, sub, _, _, ok := byHashOf(tc.path)
		if ok != tc.ok || root != tc.root || sub != tc.sub {
			t.Errorf("byHashOf(%s) = %q %q %v, want %q %q %v", tc.path, root, sub, ok, tc.root, tc.sub, tc.ok)
		}
	}
}
