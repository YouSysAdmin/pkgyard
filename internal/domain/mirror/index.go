package mirror

import (
	"context"
	"net/http"
	"path"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// The kinds of cached files a page is filtered by: packages, or the indexes a client reads to find them.
const (
	KindPackages = "packages"
	KindIndexes  = "indexes"
)

// What KindOf says of one cached file.
const (
	KindPackage = "package"
	KindIndex   = "index"
)

// KindOf is the kind of one cached file, KindPackage or KindIndex: an index when it is asked for again, or named by
// its digest, a package otherwise.
func KindOf(format, p string, immutable bool) string {
	if !immutable || IndexPath(format, p) {
		return KindIndex
	}

	return KindPackage
}

// IndexPath is true for an index file that may be kept for good as a package is, so a path alone tells it from one:
// an apt index by hash, an rpm repodata file.
func IndexPath(format, p string) bool {
	switch format {
	case "apt":
		return strings.Contains(p, "/by-hash/")
	case "rpm":
		return (strings.HasPrefix(p, "repodata/") || strings.Contains(p, "/repodata/")) && !strings.HasSuffix(p, ".rpm")
	}

	return false
}

// cachedIndexPath is IndexPath over upstream_cache's format and path.
const cachedIndexPath = `((format = 'apt' AND path LIKE '%/by-hash/%')
	OR (format = 'rpm' AND (path LIKE 'repodata/%' OR path LIKE '%/repodata/%') AND path NOT LIKE '%.rpm'))`

// releaseHashes reads a section of an apt Release, MD5Sum, SHA1, SHA256 or SHA512: the path under the dist to its
// digest, the first one listed for a path.
func releaseHashes(release []byte, algo string) map[string]string {
	out := map[string]string{}
	_, section, ok := strings.Cut(string(release), "\n"+algo+":\n")
	if !ok {
		return out
	}

	for line := range strings.Lines(section) {
		if !strings.HasPrefix(line, " ") {
			break
		}

		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}

		if _, seen := out[f[2]]; !seen {
			out[f[2]] = f[0]
		}
	}

	return out
}

// releaseMax bounds a Release read to name the files by hash.
const releaseMax = 16 << 20

// ByHashNames names the apt files of paths kept by their digest after the index they are, Packages.xz for
// dists/trixie/main/binary-amd64/by-hash/SHA256/<digest>, read out of the dist's InRelease or Release the mirror
// keeps. A path whose dist has no Release kept, or that it does not list, is left out.
func ByHashNames(ctx context.Context, rt *env.Runtime, repoID string, paths []string) map[string]string {
	out := map[string]string{}
	releases := map[string][]byte{}
	for _, p := range paths {
		root, sub, algo, digest, ok := byHashOf(p)
		if !ok {
			continue
		}

		release, seen := releases[root]
		if !seen {
			release = readRelease(ctx, rt, repoID, root)
			releases[root] = release
		}

		for name, d := range releaseHashes(release, algo) {
			if d == digest && path.Dir(name) == sub {
				out[p] = path.Base(name)

				break
			}
		}
	}

	return out
}

// byHashOf takes apart an apt path kept by its digest, dists/trixie/main/binary-amd64/by-hash/SHA256/<digest>: the
// dist's root, dists/trixie/, the directory under it, main/binary-amd64, the algorithm and the digest.
func byHashOf(p string) (root, sub, algo, digest string, ok bool) {
	dir, file, ok := strings.Cut(p, "/by-hash/")
	if !ok {
		return "", "", "", "", false
	}

	algo, digest, ok = strings.Cut(file, "/")
	if !ok {
		return "", "", "", "", false
	}

	// Looked for in dir/ so a dir ending in dists is found, and cut past it, never past dir's end.
	i := strings.LastIndex(dir+"/", "dists/")
	if i < 0 || i+len("dists/") > len(dir) {
		return "", "", "", "", false
	}

	suite, sub, ok := strings.Cut(dir[i+len("dists/"):], "/")
	if !ok || suite == "" || sub == "" {
		return "", "", "", "", false
	}

	return dir[:i] + "dists/" + suite + "/", sub, algo, digest, true
}

// readRelease reads the InRelease or Release of a dist the mirror keeps, nil when it keeps neither.
func readRelease(ctx context.Context, rt *env.Runtime, repoID, root string) []byte {
	for _, name := range []string{"InRelease", "Release"} {
		e, err := rt.Store.Mirror.Entry(ctx, repoID, "apt", root+name)
		if err != nil || e == nil || e.Status != http.StatusOK {
			continue
		}

		if body, err := readEntry(ctx, rt, e, releaseMax); err == nil {
			return body
		}
	}

	return nil
}
