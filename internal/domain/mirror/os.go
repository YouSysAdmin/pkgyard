package mirror

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

// osPolicy mirrors an OS distribution's repository by its own layout, the upstream's address the root clients would
// name in their sources: deb.debian.org/debian for apt, a tree of repodata for dnf, an Arch mirror, an Alpine one.
// Packages and files named by their digest never change and are kept for good. The indexes that name them (Release,
// InRelease, repomd.xml, a pacman database, APKINDEX) are asked for again after the TTL. The indexes are served as
// the upstream signed them, the machines trust the distribution's keys as they would without the mirror.
type osPolicy struct {
	format string
}

// osPath is a path a distribution's repository has: segments of letters, digits and what package names use.
var osPath = regexp.MustCompile(`^[A-Za-z0-9._+~%@:=-]+(/[A-Za-z0-9._+~%@:=-]+)*$`)

// osPackages are the files of a format that never change once published.
var osPackages = map[string][]string{
	"apt":  {".deb", ".udeb", ".dsc", ".tar.gz", ".tar.xz", ".tar.bz2", ".diff.gz"},
	"rpm":  {".rpm"},
	"arch": {".pkg.tar.zst", ".pkg.tar.xz", ".pkg.tar.zst.sig", ".pkg.tar.xz.sig"},
	"apk":  {".apk"},
}

// Allowed takes any path of the repository's layout, never one that climbs out of it.
func (p osPolicy) Allowed(path string) bool {
	if !osPath.MatchString(path) {
		return false
	}

	// A segment is judged decoded too, %2e%2e climbs as .. does upstream.
	for seg := range strings.SplitSeq(path, "/") {
		plain, err := url.PathUnescape(seg)
		if err != nil || plain == "." || plain == ".." || strings.ContainsAny(plain, "/\\") {
			return false
		}
	}

	return true
}

// rpmDigestName is an rpm metadata file named by its checksum, as createrepo_c names them. A repository made with
// simple names, Google's for one, has a plain primary.xml.gz that changes under the same name.
var rpmDigestName = regexp.MustCompile(`^[0-9a-f]{32,128}-`)

// Immutable is a package in the pool, an apt index by its hash, or an rpm metadata file named by its checksum.
func (p osPolicy) Immutable(path string) bool {
	file := path[strings.LastIndex(path, "/")+1:]
	switch p.format {
	case "apt":
		if strings.Contains(path, "/by-hash/") {
			return true
		}

		if !strings.HasPrefix(path, "pool/") && !strings.Contains(path, "/pool/") {
			return false
		}
	case "rpm":
		if strings.HasPrefix(path, "repodata/") || strings.Contains(path, "/repodata/") {
			return rpmDigestName.MatchString(file)
		}
	}

	for _, suffix := range osPackages[p.format] {
		if strings.HasSuffix(file, suffix) {
			return true
		}
	}

	return false
}

// Digest is what an apt index by its hash is named by. The packages are checked by the machines, against the signed
// indexes.
func (p osPolicy) Digest(path string) Digest {
	if p.format != "apt" {
		return Digest{}
	}

	_, file, _ := strings.Cut(path, "/by-hash/")
	algo, sum, _ := strings.Cut(file, "/")

	return NewDigest(strings.TrimSuffix(algo, "Sum"), sum)
}

// DefaultTTL is five minutes: an index updated upstream reaches the machines within it.
func (osPolicy) DefaultTTL() time.Duration { return 5 * time.Minute }

// Headers are the body's type and the validators an index is asked for again with.
func (osPolicy) Headers() []string { return []string{"Content-Type", "ETag", "Last-Modified"} }

// Request asks for the path as it is, under the upstream's root.
func (osPolicy) Request(path string) (string, map[string]string) { return path, nil }

// Fetch follows the redirects a distribution's mirror answers with, to https or to a CDN.
func (osPolicy) Fetch(ctx context.Context, client *http.Client, _ *mirrormodel.Upstream, req *http.Request,
	_ string,
) (*http.Response, error) {
	return followRedirects(ctx, client, req)
}
