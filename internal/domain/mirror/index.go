package mirror

import (
	"context"
	"io"
	"path"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// The kinds of cached files a page is filtered by: packages, or the indexes a client reads to find them.
const (
	KindPackages = "packages"
	KindIndexes  = "indexes"
)

// KindOf is the kind of one cached file, package or index: an index when it is asked for again, or named by its
// digest, a package otherwise.
func KindOf(format, p string, immutable bool) string {
	if !immutable || IndexPath(format, p) {
		return "index"
	}

	return "package"
}

// IndexPath is true for an index file named by its digest, kept for good as a package is: an apt index by hash, an
// rpm repodata file.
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
		dir, file, ok := strings.Cut(p, "/by-hash/")
		if !ok {
			continue
		}

		algo, digest, ok := strings.Cut(file, "/")
		if !ok {
			continue
		}

		i := strings.LastIndex(dir+"/", "dists/")
		if i < 0 {
			continue
		}

		suite, sub, ok := strings.Cut(dir[i+len("dists/"):], "/")
		if !ok {
			continue
		}

		root := dir[:i] + "dists/" + suite + "/"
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

// readRelease reads the InRelease or Release of a dist the mirror keeps, nil when it keeps neither.
func readRelease(ctx context.Context, rt *env.Runtime, repoID, root string) []byte {
	for _, name := range []string{"InRelease", "Release"} {
		e, err := rt.Store.Mirror.Entry(ctx, repoID, "apt", root+name)
		if err != nil || e == nil || e.Status != 200 {
			continue
		}

		rc, _, err := rt.Blob.Open(ctx, e.BlobHash)
		if err != nil {
			continue
		}

		body, err := io.ReadAll(io.LimitReader(rc, releaseMax))
		_ = rc.Close()
		if err == nil {
			return body
		}
	}

	return nil
}
