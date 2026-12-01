package mirror

import "testing"

func TestPackageOf(t *testing.T) {
	for _, tc := range []struct {
		format, path, name, version string
		ok                          bool
	}{
		{"gem", "gems/sidekiq-pro-7.3.0.gem", "sidekiq-pro", "7.3.0", true},
		{"gem", "gems/nokogiri-1.16.0-x86_64-linux.gem", "nokogiri", "1.16.0-x86_64-linux", true},
		{"gem", "gems/net-http2-0.18.5.gem", "net-http2", "0.18.5", true},
		{"gem", "quick/Marshal.4.8/rack-3.0.8.gemspec.rz", "rack", "3.0.8", true},
		{"gem", "info/sidekiq-pro", "", "", false},
		{"gem", "versions", "", "", false},
		{"npm", "tarball/lodash/-/lodash-4.17.21.tgz", "lodash", "4.17.21", true},
		{"npm", "tarball/@types/node/-/node-20.1.0.tgz", "@types/node", "20.1.0", true},
		{"npm", "corgi/lodash", "", "", false},
		{"pypi", "files/requests/requests-2.31.0-py3-none-any.whl", "requests", "2.31.0", true},
		{"pypi", "files/requests/requests-2.31.0-py3-none-any.whl.metadata", "requests", "2.31.0", true},
		{"pypi", "files/python-dateutil/python-dateutil-2.8.2.tar.gz", "python-dateutil", "2.8.2", true},
		{"pypi", "files/python-dateutil/python_dateutil-2.9.0.tar.gz", "python-dateutil", "2.9.0", true},
		{"pypi", "simple/requests/", "", "", false},
		{"apt", "pool/main/h/hello/hello_2.10-3_amd64.deb", "hello", "2.10-3", true},
		{"apt", "pool/main/s/systemd/systemd_1%3a252.22-1_amd64.deb", "systemd", "1:252.22-1", true},
		{"apt", "pool/main/h/hello/hello_2.10-3.dsc", "hello", "2.10-3", true},
		{"apt", "dists/bookworm/InRelease", "", "", false},
		{"rpm", "BaseOS/x86_64/os/Packages/b/bash-5.1.8-9.el9.x86_64.rpm", "bash", "5.1.8-9.el9", true},
		{"rpm", "repodata/repomd.xml", "", "", false},
		{"arch", "core/os/x86_64/linux-api-headers-6.4-1-any.pkg.tar.zst", "linux-api-headers", "6.4-1", true},
		{"arch", "core/os/x86_64/glibc-2.39-1-x86_64.pkg.tar.zst.sig", "glibc", "2.39-1", true},
		{"apk", "v3.20/main/x86_64/busybox-1.36.1-r29.apk", "busybox", "1.36.1-r29", true},
		{"apk", "v3.20/main/x86_64/APKINDEX.tar.gz", "", "", false},
		{"oci", "manifests/library/hello-world/latest", "", "", false},
	} {
		name, version, ok := PackageOf(tc.format, tc.path)
		if name != tc.name || version != tc.version || ok != tc.ok {
			t.Errorf("PackageOf(%s, %s) = %q %q %v, want %q %q %v", tc.format, tc.path, name, version, ok,
				tc.name, tc.version, tc.ok)
		}
	}
}
