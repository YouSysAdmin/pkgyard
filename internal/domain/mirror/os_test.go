package mirror

import "testing"

func TestOSPolicy(t *testing.T) {
	for _, tc := range []struct {
		format, path string
		allowed      bool
		immutable    bool
	}{
		{"apt", "dists/bookworm/InRelease", true, false},
		{"apt", "dists/bookworm/main/binary-amd64/Packages.xz", true, false},
		{"apt", "dists/bookworm/main/binary-amd64/by-hash/SHA256/ab12", true, true},
		{"apt", "pool/main/h/hello/hello_2.10-3_amd64.deb", true, true},
		{"apt", "pool/main/libx/libxml2/libxml2_2.9.14+dfsg-1.3~deb12u1_amd64.deb", true, true},
		{"apt", "dists/bookworm/main/installer-amd64/current/images/netboot/netboot.tar.gz", true, false},
		{"apt", "../etc/passwd", false, false},
		{"apt", "dists/../../x", false, false},
		{"apt", "dists/%2e%2e/%2E%2E/x", false, false},
		{"apt", "pool/a%2fb.deb", false, false},
		{"apt", "pool/main/s/systemd/systemd_252%3a1_amd64.deb", true, true},
		{"rpm", "9/BaseOS/x86_64/os/repodata/repomd.xml", true, false},
		{"rpm", "9/BaseOS/x86_64/os/repodata/repomd.xml.asc", true, false},
		{"rpm", "9/BaseOS/x86_64/os/repodata/0123456789abcdef0123456789abcdef-primary.xml.gz", true, true},
		{"rpm", "9/BaseOS/x86_64/os/repodata/primary.xml.gz", true, false},
		{"rpm", "repodata/filelists.xml.gz", true, false},
		{"rpm", "9/BaseOS/x86_64/os/Packages/b/bash-5.1.8-9.el9.x86_64.rpm", true, true},
		{"arch", "core/os/x86_64/core.db", true, false},
		{"arch", "core/os/x86_64/core.db.sig", true, false},
		{"arch", "core/os/x86_64/bash-5.2.026-2-x86_64.pkg.tar.zst", true, true},
		{"arch", "core/os/x86_64/bash-5.2.026-2-x86_64.pkg.tar.zst.sig", true, true},
		{"apk", "v3.20/main/x86_64/APKINDEX.tar.gz", true, false},
		{"apk", "v3.20/main/x86_64/tini-0.19.0-r3.apk", true, true},
		{"apk", "v3.20/main/x86_64/a b.apk", false, false},
	} {
		p := osPolicy{tc.format}
		if got := p.Allowed(tc.path); got != tc.allowed {
			t.Errorf("%s %s: allowed %v", tc.format, tc.path, got)
		}

		if got := p.Immutable(tc.path); tc.allowed && got != tc.immutable {
			t.Errorf("%s %s: immutable %v", tc.format, tc.path, got)
		}
	}
}
